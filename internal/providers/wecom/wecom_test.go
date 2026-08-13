package wecom_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
	"github.com/luoye663/NotifyRelay/internal/providers/wecom"
)

func TestOfficialPayloadShapesAndUTF8Limits(t *testing.T) {
	p := wecomProvider(time.Now())
	textPayload, err := p.Render(context.Background(), providers.RenderInput{Config: map[string]any{"message_type": "text", "mentioned_list": []any{"user1", "@all"}, "mentioned_mobile_list": []any{"13800000000"}}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Body: "ready"}})
	if err != nil {
		t.Fatal(err)
	}
	text := textPayload.Value.(map[string]any)["text"].(map[string]any)
	if len(text["mentioned_list"].([]string)) != 2 || len(text["mentioned_mobile_list"].([]string)) != 1 {
		t.Fatalf("payload=%#v", textPayload.Value)
	}
	for _, messageType := range []string{"markdown", "markdown_v2"} {
		payload, err := p.Render(context.Background(), providers.RenderInput{Config: map[string]any{"message_type": messageType, "mentioned_list": []any{"@all"}}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Body: "# ready"}})
		if err != nil {
			t.Fatal(err)
		}
		message := payload.Value.(map[string]any)[messageType].(map[string]any)
		if _, exists := message["mentioned_list"]; exists {
			t.Fatalf("%s sent unsupported mentions", messageType)
		}
	}
	long := strings.Repeat("界", wecom.TextMaxBytes) + " https://example.com/incident/1"
	payload, err := p.Render(context.Background(), providers.RenderInput{Config: map[string]any{"message_type": "text", "oversize_policy": "truncate"}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Body: long}})
	if err != nil {
		t.Fatal(err)
	}
	content := payload.Value.(map[string]any)["text"].(map[string]any)["content"].(string)
	if len(content) > wecom.TextMaxBytes || !utf8.ValidString(content) || !strings.Contains(content, "https://example.com/incident/1") {
		t.Fatalf("content bytes=%d", len(content))
	}
}

func TestHTTPAndErrcodeClassification(t *testing.T) {
	p := wecomProvider(time.Now())
	tests := []struct {
		name               string
		status             int
		header, body, code string
		retry              bool
		wait               time.Duration
	}{
		{"success", 200, "", `{"errcode":0,"errmsg":"ok"}`, "OK", false, 0},
		{"bad key", 200, "", `{"errcode":93000,"errmsg":"invalid webhook key"}`, "WECOM_API_ERROR", false, 0},
		{"business limited", 200, "", `{"errcode":45009,"errmsg":"limited"}`, "RATE_LIMITED", true, 0},
		{"HTTP 429 malformed", 429, "5", `<html>limited</html>`, "RATE_LIMITED", true, 5 * time.Second},
		{"HTTP 401 malformed", 401, "", `{`, "UNAUTHORIZED", false, 0},
		{"HTTP 503 malformed", 503, "", ``, "HTTP_SERVER_ERROR", true, 0},
		{"missing code", 200, "", `{}`, "MALFORMED_RESPONSE", true, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request map[string]any
				if json.NewDecoder(r.Body).Decode(&request) != nil {
					t.Fatal("invalid JSON")
				}
				w.Header().Set("Retry-After", test.header)
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			result := p.Send(context.Background(), map[string]any{"webhook_url": server.URL}, providers.RenderedPayload{Value: map[string]any{"msgtype": "text", "text": map[string]any{"content": "ready"}}})
			if result.ProviderCode != test.code || result.Retryable != test.retry || result.RetryAfter != test.wait || result.Success != (test.code == "OK") {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}

func wecomProvider(now time.Time) wecom.Provider {
	registered, _ := builtin.MustRegistry().Provider("wecom_robot")
	return wecom.New(registered.Definition(), wecom.Options{Policy: outbound.Policy{AllowPrivate: true}, Now: func() time.Time { return now }})
}
