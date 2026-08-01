package feishu_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/providers/builtin"
	"github.com/yourname/notifyrelay/internal/providers/feishu"
	"github.com/yourname/notifyrelay/internal/providers/outbound"
)

func TestRenderTextPostCardAndSigning(t *testing.T) {
	p := feishuProvider(time.Unix(1_596_470_473, 0))
	for _, test := range []struct{ messageType, format, body string }{
		{"text", "text", "ready"},
		{"post", "post", `{"title":"Alert","content":[[{"tag":"text","text":"ready"}]]}`},
		{"interactive", "card", `{"elements":[{"tag":"markdown","content":"ready"}]}`},
	} {
		t.Run(test.messageType, func(t *testing.T) {
			payload, err := p.Render(context.Background(), providers.RenderInput{Config: map[string]any{"message_type": test.messageType, "locale": "en_us"}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Format: test.format, Body: test.body}})
			if err != nil {
				t.Fatal(err)
			}
			if payload.Value.(map[string]any)["msg_type"] != test.messageType {
				t.Fatalf("payload=%#v", payload.Value)
			}
		})
	}
	for _, body := range []string{`[]`, `{}`, `{} {}`} {
		if _, err := p.Render(context.Background(), providers.RenderInput{Config: map[string]any{"message_type": "interactive"}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Body: body}}); err == nil {
			t.Fatalf("invalid card accepted: %q", body)
		}
	}
	if _, err := p.Render(context.Background(), providers.RenderInput{Config: map[string]any{"message_type": "post"}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Body: `{"title":"missing content"}`}}); err == nil {
		t.Fatal("invalid post accepted")
	}

	secret := "feishu-sign-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Fatal("invalid JSON")
		}
		if body["timestamp"] != "1596470473" {
			t.Errorf("timestamp=%v", body["timestamp"])
		}
		mac := hmac.New(sha256.New, []byte("1596470473\n"+secret))
		_, _ = mac.Write(nil)
		if body["sign"] != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
			t.Errorf("sign=%v", body["sign"])
		}
		_, _ = w.Write([]byte(`{"StatusCode":0,"code":0,"msg":"success"}`))
	}))
	defer server.Close()
	result := p.Send(context.Background(), map[string]any{"webhook_url": server.URL, "sign_secret": secret}, providers.RenderedPayload{Value: map[string]any{"msg_type": "text", "content": map[string]any{"text": "ready"}}})
	if !result.Success {
		t.Fatalf("result=%+v", result)
	}
}

func TestLimitsAndStatusCodeClassification(t *testing.T) {
	p := feishuProvider(time.Now())
	long := strings.Repeat("界", feishu.MaxRequestBytes) + " https://example.com/incident/1"
	payload, err := p.Render(context.Background(), providers.RenderInput{Config: map[string]any{"message_type": "text", "oversize_policy": "truncate"}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Body: long}})
	if err != nil {
		t.Fatal(err)
	}
	text := payload.Value.(map[string]any)["content"].(map[string]any)["text"].(string)
	raw, _ := json.Marshal(payload.Value)
	if len(raw) > feishu.MaxRequestBytes || !utf8.ValidString(text) || !strings.Contains(text, "https://example.com/incident/1") {
		t.Fatalf("request=%d", len(raw))
	}
	if len(raw) > feishu.MaxUnsignedRequestBytes {
		t.Fatalf("unsigned request=%d exceeds signed-safe limit", len(raw))
	}
	var sentBytes int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		sent, readErr := io.ReadAll(request.Body)
		if readErr != nil {
			t.Error(readErr)
		}
		sentBytes = len(sent)
		_, _ = writer.Write([]byte(`{"code":0,"msg":"success"}`))
	}))
	result := p.Send(context.Background(), map[string]any{"webhook_url": server.URL, "sign_secret": "critical-sign-secret"}, payload)
	server.Close()
	if !result.Success || sentBytes <= feishu.MaxUnsignedRequestBytes || sentBytes > feishu.MaxRequestBytes {
		t.Fatalf("signed result=%+v request=%d", result, sentBytes)
	}

	criticalPost := ""
	for size := feishu.MaxUnsignedRequestBytes; size > 0; size-- {
		candidate := `{"content":[[{"tag":"text","text":"` + strings.Repeat("x", size) + `"}]]}`
		var object map[string]any
		if json.Unmarshal([]byte(candidate), &object) != nil {
			t.Fatal("critical post fixture is invalid")
		}
		encoded, _ := json.Marshal(map[string]any{"msg_type": "post", "content": map[string]any{"post": map[string]any{"zh_cn": object}}})
		if len(encoded) > feishu.MaxUnsignedRequestBytes && len(encoded) <= feishu.MaxRequestBytes {
			criticalPost = candidate
			break
		}
	}
	if criticalPost == "" {
		t.Fatal("could not construct critical structured payload")
	}
	if _, err := p.Render(context.Background(), providers.RenderInput{Config: map[string]any{"message_type": "post", "locale": "zh_cn"}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Body: criticalPost}}); err == nil {
		t.Fatal("structured payload without signature reserve was accepted")
	}

	tests := []struct {
		name               string
		status             int
		header, body, code string
		retry              bool
		wait               time.Duration
	}{
		{"legacy success", 200, "", `{"StatusCode":0,"StatusMessage":"success"}`, "OK", false, 0},
		{"bad request", 200, "", `{"code":9499,"msg":"bad"}`, "FEISHU_API_ERROR", false, 0},
		{"signature", 200, "", `{"code":19021,"msg":"sign fail"}`, "FEISHU_API_ERROR", false, 0},
		{"business limited", 200, "7", `{"code":11232,"msg":"limited"}`, "RATE_LIMITED", true, 7 * time.Second},
		{"legacy HTTP 400 limited", 400, "9", `{"code":11232,"msg":"limited"}`, "RATE_LIMITED", true, 9 * time.Second},
		{"HTTP 429 malformed", 429, "11", `<html>limited</html>`, "RATE_LIMITED", true, 11 * time.Second},
		{"HTTP 401 malformed", 401, "", `{`, "UNAUTHORIZED", false, 0},
		{"HTTP 503 malformed", 503, "", ``, "HTTP_SERVER_ERROR", true, 0},
		{"missing code", 200, "", `{}`, "MALFORMED_RESPONSE", true, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("x-ogw-ratelimit-reset", test.header)
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			result := p.Send(context.Background(), map[string]any{"webhook_url": server.URL}, providers.RenderedPayload{Value: map[string]any{"msg_type": "text", "content": map[string]any{"text": "ready"}}})
			if result.ProviderCode != test.code || result.Retryable != test.retry || result.RetryAfter != test.wait || result.Success != (test.code == "OK") {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}

func feishuProvider(now time.Time) feishu.Provider {
	registered, _ := builtin.MustRegistry().Provider("feishu_robot")
	return feishu.New(registered.Definition(), feishu.Options{Policy: outbound.Policy{AllowPrivate: true}, Now: func() time.Time { return now }})
}
