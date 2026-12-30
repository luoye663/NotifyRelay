package genericwebhook_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/providers/genericwebhook"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
)

func TestRequestBodyHeadersAuthHMACAndSuccessCondition(t *testing.T) {
	fixed := time.Unix(1_800_000_000, 0)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body := readBody(t, request)
		if request.Method != http.MethodPatch || body != `{"event":"ready"}` || request.Header.Get("X-Custom") != "custom-secret" || request.Header.Get("Authorization") != "Bearer bearer-secret" {
			t.Errorf("request method=%s body=%s headers=%v", request.Method, body, request.Header)
		}
		mac := hmac.New(sha256.New, []byte("sign-secret"))
		_, _ = mac.Write([]byte("1800000000\n" + body))
		if request.Header.Get("X-Time") != "1800000000" || request.Header.Get("X-Signature") != hex.EncodeToString(mac.Sum(nil)) {
			t.Errorf("invalid HMAC headers: %v", request.Header)
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte(`{"result":{"accepted":"yes"}}`))
	}))
	defer server.Close()

	provider := testProvider(fixed)
	config := webhookConfig(server.URL)
	config["method"] = "PATCH"
	config["headers"] = map[string]any{"X-Custom": "custom-secret"}
	config["auth_type"], config["bearer_token"] = "bearer", "bearer-secret"
	config["signature_type"], config["signature_secret"] = "hmac_sha256", "sign-secret"
	config["signature_header"], config["timestamp_header"] = "X-Signature", "X-Time"
	config["success_statuses"], config["success_json_path"], config["success_expected_value"] = "201", "result.accepted", "yes"
	if err := provider.ValidateConfig(context.Background(), config); err != nil {
		t.Fatal(err)
	}
	rendered, err := provider.Render(context.Background(), providers.RenderInput{Config: map[string]any{"body_template": `{{ .Body }}`}}, providers.CompiledTemplate{Value: providers.TemplateOutput{Format: "json", Body: `{"event":"ready"}`}})
	if err != nil {
		t.Fatal(err)
	}
	result := provider.Send(context.Background(), config, rendered)
	if !result.Success || result.HTTPStatus != 201 || result.ProviderCode != "OK" {
		t.Fatalf("result=%+v", result)
	}
}

func TestConcurrentBodyTemplateIsolationAndLimit(t *testing.T) {
	p := testProvider(time.Now())
	render := func(source, body string) (string, error) {
		in := providers.RenderInput{Config: map[string]any{"body_template": source}}
		out := providers.TemplateOutput{Format: "json", Body: body}
		payload, err := p.Render(t.Context(), in, providers.CompiledTemplate{Value: out})
		if err != nil {
			return "", err
		}
		return payload.Value.(map[string]any)["body"].(string), nil
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			body := `"` + strings.Repeat("x", i+1) + `"`
			for _, key := range []string{"data", "payload", "data"} {
				got, err := render(`{"`+key+`":{{ .Body }}}`, body)
				if err != nil || got != `{"`+key+`":`+body+`}` {
					t.Errorf("incorrect webhook body: %q %v", got, err)
				}
			}
		})
	}
	wg.Wait()
	body := `"` + strings.Repeat("x", genericwebhook.MaxBodyBytes/2-2) + `"`
	if _, err := render(`[{{ .Body }},{{ .Body }}]`, body); err == nil || !strings.Contains(err.Error(), "256 KiB") {
		t.Fatalf("expanded body limit: %v", err)
	}
}

func TestStatusRetryAfterAndBusinessClassification(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tests := []struct {
		name               string
		status             int
		retryAfter         string
		body               string
		path               string
		expected           string
		retryable, success bool
		wantRetry          time.Duration
		code               string
	}{
		{"success", 204, "", "", "", "", false, true, 0, "OK"},
		{"429 seconds", 429, "17", "limited", "", "", true, false, 17 * time.Second, "RATE_LIMITED"},
		{"429 date capped", 429, now.Add(48 * time.Hour).UTC().Format(http.TimeFormat), "limited", "", "", true, false, 24 * time.Hour, "RATE_LIMITED"},
		{"408", 408, "", "timeout", "", "", true, false, 0, "HTTP_CLIENT_ERROR"},
		{"425", 425, "", "early", "", "", true, false, 0, "HTTP_CLIENT_ERROR"},
		{"400", 400, "", "bad", "", "", false, false, 0, "HTTP_CLIENT_ERROR"},
		{"500", 500, "", "bad", "", "", true, false, 0, "HTTP_SERVER_ERROR"},
		{"business false", 200, "", `{"ok":false}`, "ok", "true", false, false, 0, "BUSINESS_CONDITION_FAILED"},
		{"malformed business", 200, "", `{`, "ok", "true", false, false, 0, "BUSINESS_CONDITION_FAILED"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Retry-After", test.retryAfter)
				writer.WriteHeader(test.status)
				_, _ = writer.Write([]byte(test.body))
			}))
			defer server.Close()
			provider := testProvider(now)
			config := webhookConfig(server.URL)
			config["success_json_path"], config["success_expected_value"] = test.path, test.expected
			result := provider.Send(context.Background(), config, bodyPayload(`{}`))
			if result.Success != test.success || result.Retryable != test.retryable || result.RetryAfter != test.wantRetry || result.ProviderCode != test.code {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}

func TestRedirectPolicyStripsSecretsAndLimitsLoops(t *testing.T) {
	secretSeen := make(chan bool, 1)
	target := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		secretSeen <- request.Header.Get("Authorization") != "" || request.Header.Get("X-API-Key") != ""
		_, _ = writer.Write([]byte(`{"ok":true}`))
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		http.Redirect(writer, &http.Request{}, target.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	provider := testProvider(time.Now())
	config := webhookConfig(source.URL)
	config["follow_redirects"] = true
	config["auth_type"], config["bearer_token"] = "bearer", "redirect-secret"
	config["headers"] = map[string]any{"X-API-Key": "header-secret"}
	result := provider.Send(context.Background(), config, bodyPayload(`{}`))
	leaked := <-secretSeen
	if !result.Success || leaked {
		t.Fatalf("cross-origin redirect result=%+v leaked=%v", result, leaked)
	}

	var loop *httptest.Server
	loop = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, loop.URL, http.StatusTemporaryRedirect)
	}))
	defer loop.Close()
	config = webhookConfig(loop.URL)
	config["follow_redirects"] = true
	result = provider.Send(context.Background(), config, bodyPayload(`{}`))
	if result.Retryable || result.ProviderCode != "REDIRECT_REJECTED" || result.Err == nil || strings.Contains(result.Err.Error(), loop.URL) {
		t.Fatalf("loop result=%+v", result)
	}
}

func TestSSRFTimeoutResponseLimitAndSecretRedaction(t *testing.T) {
	strict := genericwebhook.New(webhookDefinition(t), genericwebhook.Options{})
	config := webhookConfig("http://127.0.0.1:1/private")
	result := strict.Send(context.Background(), config, bodyPayload(`{}`))
	if result.ProviderCode != "TARGET_NOT_ALLOWED" || result.Retryable || strings.Contains(result.Err.Error(), "127.0.0.1") {
		t.Fatalf("SSRF result=%+v", result)
	}

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/slow":
			time.Sleep(100 * time.Millisecond)
			_, _ = writer.Write([]byte(`ok`))
		case "/large":
			_, _ = writer.Write([]byte(strings.Repeat("x", outbound.MaxResponseBytes+1)))
		default:
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = writer.Write([]byte("bearer-secret header-secret sign-secret"))
		}
	}))
	defer server.Close()
	provider := testProvider(time.Now())
	config = webhookConfig(server.URL + "/slow")
	config["timeout_ms"] = float64(10)
	result = provider.Send(context.Background(), config, bodyPayload(`{}`))
	if !result.Retryable || result.ProviderCode != "TIMEOUT" {
		t.Fatalf("timeout result=%+v", result)
	}
	config = webhookConfig(server.URL + "/large")
	result = provider.Send(context.Background(), config, bodyPayload(`{}`))
	if result.ProviderCode != "RESPONSE_TOO_LARGE" || len(result.ResponseExcerpt) > outbound.MaxExcerptBytes {
		t.Fatalf("large result=%+v excerpt=%d", result, len(result.ResponseExcerpt))
	}
	config = webhookConfig(server.URL)
	config["auth_type"], config["bearer_token"] = "bearer", "bearer-secret"
	config["headers"] = map[string]any{"X-Key": "header-secret"}
	config["signature_type"], config["signature_secret"] = "hmac_sha256", "sign-secret"
	config["signature_header"], config["timestamp_header"] = "X-Signature", "X-Time"
	result = provider.Send(context.Background(), config, bodyPayload(`{}`))
	encoded, _ := json.Marshal(result)
	for _, secret := range []string{"bearer-secret", "header-secret", "sign-secret", server.URL} {
		if strings.Contains(string(encoded), secret) || result.Err != nil && strings.Contains(result.Err.Error(), secret) {
			t.Fatalf("result leaked %q: %s err=%v", secret, encoded, result.Err)
		}
	}
}

func TestRejectsProtectedAndInjectedHeaders(t *testing.T) {
	provider := testProvider(time.Now())
	for _, headers := range []map[string]any{{"Host": "evil"}, {"Connection": "close"}, {"X-Test\r\nInjected": "yes"}, {"X-Test": "yes\r\nInjected"}, {"X-Test": "yes\x00Injected"}} {
		config := webhookConfig("https://example.com")
		config["headers"] = headers
		if err := provider.ValidateConfig(context.Background(), config); err == nil {
			t.Fatalf("headers accepted: %#v", headers)
		}
	}
	config := webhookConfig("https://example.com")
	config["auth_type"], config["auth_header_name"], config["auth_header_value"] = "header", "X-Auth", "secret\x00Injected"
	if err := provider.ValidateConfig(context.Background(), config); err == nil {
		t.Fatal("controlled header NUL was accepted")
	}
}

func testProvider(now time.Time) genericwebhook.Provider {
	return genericwebhook.New(webhookDefinition(nil), genericwebhook.Options{Policy: outbound.Policy{AllowPrivate: true}, Now: func() time.Time { return now }})
}
func webhookDefinition(t *testing.T) providers.ProviderDefinition {
	provider, err := builtin.MustRegistry().Provider("generic_webhook")
	if err != nil {
		if t != nil {
			t.Fatal(err)
		}
		panic(err)
	}
	return provider.Definition()
}
func webhookConfig(target string) map[string]any {
	return map[string]any{"url": target, "method": "POST", "content_type": "application/json", "headers": map[string]any{}, "auth_type": "none", "body_template": "{{ .Body }}", "signature_type": "none", "signature_header": "X-Signature", "timestamp_header": "X-Timestamp", "success_statuses": "200-299", "success_json_path": "", "success_expected_value": "", "follow_redirects": false, "timeout_ms": float64(1000)}
}
func bodyPayload(body string) providers.RenderedPayload {
	return providers.RenderedPayload{Value: map[string]any{"body": body}}
}
func readBody(t *testing.T, request *http.Request) string {
	t.Helper()
	value, err := io.ReadAll(request.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(value)
}
