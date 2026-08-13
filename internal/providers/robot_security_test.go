package providers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/providers/dingtalk"
	"github.com/luoye663/NotifyRelay/internal/providers/feishu"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
	"github.com/luoye663/NotifyRelay/internal/providers/wecom"
)

func TestRobotProvidersTimeoutAndRedactCredentials(t *testing.T) {
	secret := "stage9b-robot-secret"
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/timeout" {
			time.Sleep(100 * time.Millisecond)
		}
		response, _ := json.Marshal(map[string]any{"errcode": 93000, "errmsg": server.URL + " " + secret, "code": 19021, "msg": server.URL + " " + secret})
		_, _ = writer.Write(response)
	}))
	defer server.Close()

	registry := builtin.MustRegistry()
	dingDefinition, _ := registry.Provider("dingtalk_robot")
	feishuDefinition, _ := registry.Provider("feishu_robot")
	wecomDefinition, _ := registry.Provider("wecom_robot")
	policy := outbound.Policy{AllowPrivate: true}
	tests := []struct {
		name     string
		provider providers.Provider
		config   map[string]any
		payload  providers.RenderedPayload
	}{
		{"DingTalk", dingtalk.New(dingDefinition.Definition(), dingtalk.Options{Policy: policy}), map[string]any{"webhook_url": server.URL + "?credential=" + secret, "sign_secret": secret}, providers.RenderedPayload{Value: map[string]any{"msgtype": "text", "text": map[string]any{"content": "ready"}, "at": map[string]any{}}}},
		{"Feishu", feishu.New(feishuDefinition.Definition(), feishu.Options{Policy: policy}), map[string]any{"webhook_url": server.URL + "?credential=" + secret, "sign_secret": secret}, providers.RenderedPayload{Value: map[string]any{"msg_type": "text", "content": map[string]any{"text": "ready"}}}},
		{"WeCom", wecom.New(wecomDefinition.Definition(), wecom.Options{Policy: policy}), map[string]any{"webhook_url": server.URL + "?credential=" + secret}, providers.RenderedPayload{Value: map[string]any{"msgtype": "text", "text": map[string]any{"content": "ready"}}}},
	}
	for _, test := range tests {
		t.Run(test.name+" redaction", func(t *testing.T) {
			result := test.provider.Send(context.Background(), test.config, test.payload)
			encoded, _ := json.Marshal(result)
			if result.Success || strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), server.URL) || result.Err != nil && (strings.Contains(result.Err.Error(), secret) || strings.Contains(result.Err.Error(), server.URL)) {
				t.Fatalf("unsafe result=%+v", result)
			}
		})
		t.Run(test.name+" timeout", func(t *testing.T) {
			config := make(map[string]any, len(test.config))
			for key, value := range test.config {
				config[key] = value
			}
			config["webhook_url"] = server.URL + "/timeout?credential=" + secret
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
			defer cancel()
			result := test.provider.Send(ctx, config, test.payload)
			if result.ProviderCode != "TIMEOUT" || !result.Retryable {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}
