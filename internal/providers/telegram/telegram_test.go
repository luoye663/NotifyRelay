package telegram_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/providers/builtin"
	"github.com/yourname/notifyrelay/internal/providers/outbound"
	"github.com/yourname/notifyrelay/internal/providers/telegram"
)

func TestRenderModesAndOversizePolicy(t *testing.T) {
	provider := testProvider("")
	for _, test := range []struct{ format, mode string }{{"html", "HTML"}, {"markdown_v2", "MarkdownV2"}, {"text", ""}} {
		payload, err := provider.Render(context.Background(), providers.RenderInput{}, providers.CompiledTemplate{Value: providers.TemplateOutput{Format: test.format, Body: "message"}})
		if err != nil {
			t.Fatal(err)
		}
		value := payload.Value.(map[string]any)
		if value["parse_mode"] != test.mode || value["text"] != "message" {
			t.Fatalf("format=%s payload=%#v", test.format, value)
		}
	}
	long := strings.Repeat("界", telegram.MaxMessageRunes+100) + " https://example.com/incidents/1"
	payload, err := provider.Render(context.Background(), providers.RenderInput{Config: map[string]any{"parse_mode": "HTML", "oversize_policy": "truncate"}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Format: "html", Body: long}})
	if err != nil {
		t.Fatal(err)
	}
	text := payload.Value.(map[string]any)["text"].(string)
	if utf8.RuneCountInString(text) != telegram.MaxMessageRunes || !strings.Contains(text, "content truncated") || !strings.Contains(text, "https://example.com/incidents/1") {
		t.Fatalf("truncated length=%d suffix=%q", utf8.RuneCountInString(text), text[len(text)-80:])
	}
	_, err = provider.Render(context.Background(), providers.RenderInput{Config: map[string]any{"oversize_policy": "reject"}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Format: "text", Body: long}})
	if err == nil || !strings.Contains(err.Error(), "PAYLOAD_TOO_LARGE") {
		t.Fatalf("reject error=%v", err)
	}
}

func TestSendMessageFieldsTokenEncodingAndMessageID(t *testing.T) {
	token := "123:abc/secret"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.EscapedPath() != "/bot123:abc%2Fsecret/sendMessage" {
			t.Errorf("escaped path=%q", request.URL.EscapedPath())
		}
		var body map[string]any
		if json.NewDecoder(request.Body).Decode(&body) != nil {
			t.Fatal("request body was not JSON")
		}
		if body["chat_id"] != "-1001" || body["text"] != "<b>ready</b>" || body["parse_mode"] != "HTML" || body["message_thread_id"] != float64(42) || body["disable_notification"] != true || body["protect_content"] != true {
			t.Errorf("body=%#v", body)
		}
		_, _ = writer.Write([]byte(`{"ok":true,"result":{"message_id":987}}`))
	}))
	defer server.Close()
	provider := testProvider(server.URL)
	result := provider.Send(context.Background(), telegramConfig(token), telegramPayload("<b>ready</b>", "HTML"))
	if !result.Success || result.ProviderMessageID != "987" || result.ProviderCode != "OK" {
		t.Fatalf("result=%+v", result)
	}
}

func TestBusinessErrorsRetryAfterMalformedAndBodyLimit(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		header     string
		body       string
		code       string
		retryable  bool
		retryAfter time.Duration
	}{
		{"ok false", 200, "", `{"ok":false,"error_code":400,"description":"bad request"}`, "TELEGRAM_API_ERROR", false, 0},
		{"unauthorized", 401, "", `{"ok":false,"error_code":401,"description":"unauthorized"}`, "UNAUTHORIZED", false, 0},
		{"forbidden", 403, "", `{"ok":false,"error_code":403,"description":"forbidden"}`, "FORBIDDEN", false, 0},
		{"429 JSON wins", 429, "99", `{"ok":false,"error_code":429,"description":"limited","parameters":{"retry_after":7}}`, "RATE_LIMITED", true, 7 * time.Second},
		{"200 business 429", 200, "99", `{"ok":false,"error_code":429,"description":"limited","parameters":{"retry_after":7}}`, "RATE_LIMITED", true, 7 * time.Second},
		{"429 header", 429, "11", `{"ok":false,"error_code":429,"description":"limited"}`, "RATE_LIMITED", true, 11 * time.Second},
		{"server", 503, "", `{"ok":false,"error_code":503,"description":"down"}`, "TELEGRAM_SERVER_ERROR", true, 0},
		{"malformed 200", 200, "", `{`, "MALFORMED_RESPONSE", true, 0},
		{"malformed 400", 400, "", `{`, "MALFORMED_RESPONSE", false, 0},
		{"too large", 200, "", strings.Repeat("x", outbound.MaxResponseBytes+1), "RESPONSE_TOO_LARGE", false, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Retry-After", test.header)
				writer.WriteHeader(test.status)
				_, _ = writer.Write([]byte(test.body))
			}))
			defer server.Close()
			provider := testProvider(server.URL)
			result := provider.Send(context.Background(), telegramConfig("token-secret"), telegramPayload("ready", ""))
			if result.ProviderCode != test.code || result.Retryable != test.retryable || result.RetryAfter != test.retryAfter {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}

func TestTimeoutAndTokenNeverEnterResult(t *testing.T) {
	token := "token-secret-value"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		time.Sleep(100 * time.Millisecond)
		_, _ = writer.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	provider := testProvider(server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	result := provider.Send(ctx, telegramConfig(token), telegramPayload("ready", ""))
	encoded, _ := json.Marshal(result)
	if !result.Retryable || result.ProviderCode != "TIMEOUT" || strings.Contains(string(encoded), token) || result.Err != nil && strings.Contains(result.Err.Error(), token) {
		t.Fatalf("result=%+v encoded=%s", result, encoded)
	}

	closedURL := server.URL
	server.Close()
	provider = testProvider(closedURL)
	result = provider.Send(context.Background(), telegramConfig(token), telegramPayload("ready", ""))
	if !result.Retryable || result.ProviderCode != "NETWORK_ERROR" || strings.Contains(result.Err.Error(), token) || strings.Contains(result.Err.Error(), closedURL) {
		t.Fatalf("network result=%+v", result)
	}
}

func testProvider(baseURL string) telegram.Provider {
	registered, _ := builtin.MustRegistry().Provider("telegram")
	return telegram.New(registered.Definition(), telegram.Options{Policy: outbound.Policy{AllowPrivate: true}, BaseURL: baseURL})
}
func telegramConfig(token string) map[string]any {
	return map[string]any{"bot_token": token, "chat_id": "-1001", "message_thread_id": float64(42), "parse_mode": "HTML", "disable_notification": true, "protect_content": true, "api_base_url": "https://api.telegram.org", "oversize_policy": "truncate"}
}
func telegramPayload(text, mode string) providers.RenderedPayload {
	return providers.RenderedPayload{Value: map[string]any{"text": text, "parse_mode": mode}}
}
