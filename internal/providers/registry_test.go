package providers_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/providers/fake"
)

func TestBuiltinsHaveCompleteDefinitions(t *testing.T) {
	registry, err := builtin.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	definitions := registry.Definitions()
	expected := map[string]string{}
	for category, types := range map[string][]string{
		"push":    {"notifyrelay", "serverchan", "pushplus", "wxpusher", "bark", "pushdeer", "ntfy", "gotify", "pushover"},
		"chat":    {"dingtalk_robot", "wecom_robot", "feishu_robot", "telegram", "slack_webhook", "discord_webhook", "teams_workflow", "google_chat_webhook"},
		"general": {"smtp", "generic_webhook", "fake"},
	} {
		for _, key := range types {
			expected[key] = category
		}
	}
	for _, definition := range definitions {
		if _, ok := expected[definition.Type]; !ok {
			t.Fatalf("unexpected provider %q", definition.Type)
		}
		if definition.Category != expected[definition.Type] {
			t.Errorf("unexpected category for %q: %q", definition.Type, definition.Category)
		}
		delete(expected, definition.Type)
		if definition.SchemaVersion != 1 || definition.Form.Version != 1 || len(definition.Form.Sections) == 0 || len(definition.SupportedFormats) == 0 {
			t.Fatalf("incomplete definition: %+v", definition)
		}
	}
	for providerType := range expected {
		t.Errorf("provider %q was not registered", providerType)
	}
}

func TestRealProviderDefinitionsExposeSpecifiedFieldsAndDefaults(t *testing.T) {
	registry, err := builtin.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		providerType string
		fields       []string
		secrets      []string
		rate         float64
		burst        int
		concurrency  int
		timeout      int
	}{
		{"wxpusher", []string{"spt", "open_url", "oversize_policy"}, []string{"spt"}, 1, 1, 1, 15000},
		{"telegram", []string{"bot_token", "chat_id", "message_thread_id", "parse_mode", "disable_notification", "protect_content", "api_base_url", "oversize_policy"}, []string{"bot_token"}, .9, 1, 1, 15000},
		{"smtp", []string{"host", "port", "security", "username", "password", "from_address", "from_name", "to", "cc", "bcc", "reply_to", "subject_prefix", "send_html"}, []string{"password"}, 5, 5, 2, 30000},
		{"dingtalk_robot", []string{"webhook_url", "sign_secret", "message_type", "at_mobiles", "at_user_ids", "at_all", "oversize_policy"}, []string{"webhook_url", "sign_secret"}, .25, 1, 1, 15000},
		{"feishu_robot", []string{"webhook_url", "sign_secret", "message_type", "locale", "oversize_policy"}, []string{"webhook_url", "sign_secret"}, .25, 1, 1, 15000},
		{"wecom_robot", []string{"webhook_url", "message_type", "mentioned_list", "mentioned_mobile_list", "oversize_policy"}, []string{"webhook_url"}, .25, 1, 1, 15000},
		{"generic_webhook", []string{"url", "method", "content_type", "headers", "auth_type", "bearer_token", "basic_username", "basic_password", "auth_header_name", "auth_header_value", "body_template", "signature_type", "signature_secret", "signature_header", "timestamp_header", "success_statuses", "success_json_path", "success_expected_value", "follow_redirects", "timeout_ms"}, []string{"url", "headers", "bearer_token", "basic_password", "auth_header_value", "signature_secret"}, 10, 20, 8, 15000},
	}
	for _, test := range tests {
		t.Run(test.providerType, func(t *testing.T) {
			provider, err := registry.Provider(test.providerType)
			if err != nil {
				t.Fatal(err)
			}
			definition := provider.Definition()
			actualFields := map[string]providers.FormField{}
			for _, section := range definition.Form.Sections {
				for _, item := range section.Fields {
					actualFields[item.Key] = item
				}
			}
			if len(actualFields) != len(test.fields) {
				t.Fatalf("field count = %d, want %d", len(actualFields), len(test.fields))
			}
			for _, key := range test.fields {
				if _, exists := actualFields[key]; !exists {
					t.Errorf("missing field %q", key)
				}
			}
			for _, key := range test.secrets {
				if item := actualFields[key]; !item.Secret || !item.WriteOnly {
					t.Errorf("field %q is not secret/write-only", key)
				}
			}
			limits := definition.DefaultRateLimit
			if limits.RatePerSecond != test.rate || limits.Burst != test.burst || limits.MaxConcurrency != test.concurrency || definition.DefaultTimeoutMS != test.timeout || definition.DefaultMaxAttempts != 8 {
				t.Errorf("delivery defaults = %+v timeout=%d attempts=%d", limits, definition.DefaultTimeoutMS, definition.DefaultMaxAttempts)
			}
		})
	}
}

func TestRegistryRejectsDuplicateProviderType(t *testing.T) {
	registry := providers.NewRegistry()
	provider := fake.New()
	if err := registry.Register(provider); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(provider); err == nil {
		t.Fatal("duplicate registration succeeded")
	}
}

func TestDefinitionRejectsDuplicateFieldKey(t *testing.T) {
	definition := fake.New().Definition()
	definition.Form.Sections[0].Fields = append(definition.Form.Sections[0].Fields, definition.Form.Sections[0].Fields[0])
	if err := providers.ValidateDefinition(definition); err == nil {
		t.Fatal("duplicate field key was accepted")
	}
}

func TestFakeProviderOutcomes(t *testing.T) {
	provider := fake.New()
	tests := []struct {
		mode               string
		success, retryable bool
		status             int
	}{
		{"success", true, false, 200}, {"rate_limited", false, true, 429}, {"server_error", false, true, 503}, {"permanent_failure", false, false, 400},
	}
	for _, test := range tests {
		t.Run(test.mode, func(t *testing.T) {
			result := provider.Send(context.Background(), map[string]any{"mode": test.mode}, providers.RenderedPayload{})
			if result.Success != test.success || result.Retryable != test.retryable || result.HTTPStatus != test.status {
				t.Fatalf("result = %+v", result)
			}
			if test.mode == "rate_limited" && result.RetryAfter != 30*time.Second {
				t.Fatalf("retry after = %s", result.RetryAfter)
			}
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	result := provider.Send(ctx, map[string]any{"mode": "timeout"}, providers.RenderedPayload{})
	if !result.Retryable || !errors.Is(result.Err, context.DeadlineExceeded) {
		t.Fatalf("timeout result = %+v", result)
	}
}
