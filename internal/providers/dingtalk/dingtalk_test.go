package dingtalk_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/providers/dingtalk"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
)

func TestSignedMarkdownPayloadAndQueryPreservation(t *testing.T) {
	now := time.UnixMilli(1_596_470_473_123)
	secret := "SEC-sign-secret"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Query().Get("access_token") != "webhook-token" || request.URL.Query().Get("timestamp") != "1596470473123" {
			t.Errorf("query=%q", request.URL.RawQuery)
		}
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte("1596470473123\n" + secret))
		if request.URL.Query().Get("sign") != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
			t.Errorf("sign=%q", request.URL.Query().Get("sign"))
		}
		var body map[string]any
		if json.NewDecoder(request.Body).Decode(&body) != nil {
			t.Fatal("invalid JSON")
		}
		markdown := body["markdown"].(map[string]any)
		at := body["at"].(map[string]any)
		if body["msgtype"] != "markdown" || markdown["title"] != "Alert" || markdown["text"] != "## ready" || at["isAtAll"] != true || len(at["atMobiles"].([]any)) != 1 || len(at["atUserIds"].([]any)) != 1 {
			t.Errorf("body=%#v", body)
		}
		_, _ = writer.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer server.Close()
	p := dingProvider(now)
	payload, err := p.Render(context.Background(), providers.RenderInput{Config: map[string]any{"message_type": "markdown", "at_mobiles": []any{"13800000000"}, "at_user_ids": []any{"user-1"}, "at_all": true}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Format: "markdown", Title: "Alert", Body: "## ready"}})
	if err != nil {
		t.Fatal(err)
	}
	result := p.Send(context.Background(), map[string]any{"webhook_url": server.URL + "?access_token=webhook-token", "sign_secret": secret}, payload)
	if !result.Success || result.ProviderCode != "OK" {
		t.Fatalf("result=%+v", result)
	}
}

func TestRenderUTF8LimitAndBusinessClassification(t *testing.T) {
	p := dingProvider(time.Now())
	long := strings.Repeat("界", dingtalk.MaxContentBytes) + " https://example.com/incident/1"
	payload, err := p.Render(context.Background(), providers.RenderInput{Config: map[string]any{"message_type": "text", "oversize_policy": "truncate"}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Body: long}})
	if err != nil {
		t.Fatal(err)
	}
	content := payload.Value.(map[string]any)["text"].(map[string]any)["content"].(string)
	if len(content) > dingtalk.MaxContentBytes || !utf8.ValidString(content) || !strings.Contains(content, "https://example.com/incident/1") {
		t.Fatalf("content bytes=%d", len(content))
	}
	if _, err := p.Render(context.Background(), providers.RenderInput{Config: map[string]any{"message_type": "text", "oversize_policy": "reject"}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Body: long}}); err == nil {
		t.Fatal("oversize accepted")
	}

	tests := []struct {
		name               string
		status             int
		header, body, code string
		retry              bool
		wait               time.Duration
	}{
		{"business failure", 200, "", `{"errcode":310000,"errmsg":"sign not match"}`, "DINGTALK_API_ERROR", false, 0},
		{"business limited", 200, "", `{"errcode":410100,"errmsg":"limited"}`, "RATE_LIMITED", true, 10 * time.Minute},
		{"system busy", 200, "", `{"errcode":-1,"errmsg":"busy"}`, "DINGTALK_API_ERROR", true, 0},
		{"HTTP 429 malformed", 429, "13", `<html>limited</html>`, "RATE_LIMITED", true, 13 * time.Second},
		{"HTTP 401 malformed", 401, "", `{`, "UNAUTHORIZED", false, 0},
		{"HTTP 503 malformed", 503, "", ``, "HTTP_SERVER_ERROR", true, 0},
		{"missing code", 200, "", `{}`, "MALFORMED_RESPONSE", true, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Retry-After", test.header)
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			result := p.Send(context.Background(), map[string]any{"webhook_url": server.URL}, dingPayload())
			if result.ProviderCode != test.code || result.Retryable != test.retry || result.RetryAfter != test.wait || result.Success {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}

func dingProvider(now time.Time) dingtalk.Provider {
	registered, _ := builtin.MustRegistry().Provider("dingtalk_robot")
	return dingtalk.New(registered.Definition(), dingtalk.Options{Policy: outbound.Policy{AllowPrivate: true}, Now: func() time.Time { return now }})
}
func dingPayload() providers.RenderedPayload {
	return providers.RenderedPayload{Value: map[string]any{"msgtype": "text", "text": map[string]any{"content": "ready"}, "at": map[string]any{"atMobiles": []string{}, "atUserIds": []string{}, "isAtAll": false}}}
}
