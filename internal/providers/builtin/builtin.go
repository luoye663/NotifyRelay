// Package builtin contains the built-in provider definitions.
package builtin

import (
	"errors"
	"net/url"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/dingtalk"
	"github.com/luoye663/NotifyRelay/internal/providers/fake"
	"github.com/luoye663/NotifyRelay/internal/providers/feishu"
	"github.com/luoye663/NotifyRelay/internal/providers/genericwebhook"
	"github.com/luoye663/NotifyRelay/internal/providers/native"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
	"github.com/luoye663/NotifyRelay/internal/providers/smtp"
	"github.com/luoye663/NotifyRelay/internal/providers/telegram"
	"github.com/luoye663/NotifyRelay/internal/providers/wecom"
)

type RegistryOptions struct {
	AllowPrivateWebhookTargets bool
	OutboundProxyURL           string
	UseOutboundProxy           bool
}

func NewRegistry() (*providers.Registry, error) { return NewRegistryWithOptions(RegistryOptions{}) }

func NewRegistryWithOptions(options RegistryOptions) (*providers.Registry, error) {
	registry := providers.NewRegistry()
	webhookPolicy := outbound.Policy{AllowPrivate: options.AllowPrivateWebhookTargets}
	publicPolicy := outbound.Policy{}
	if options.UseOutboundProxy && options.OutboundProxyURL != "" {
		parsed, err := url.Parse(options.OutboundProxyURL)
		if err != nil || parsed.User != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil, errors.New("configured outbound proxy URL is invalid")
		}
		webhookPolicy.ProxyURL = parsed
		publicPolicy.ProxyURL = parsed
	}
	items := []providers.Provider{
		native.Provider{},
		telegram.New(telegramDefinition(), telegram.Options{Policy: publicPolicy}), smtp.New(smtpDefinition(), smtp.Options{}),
		dingtalk.New(dingtalkDefinition(), dingtalk.Options{Policy: webhookPolicy}),
		feishu.New(feishuDefinition(), feishu.Options{Policy: webhookPolicy}),
		wecom.New(wecomDefinition(), wecom.Options{Policy: webhookPolicy}),
		genericwebhook.New(webhookDefinition(), genericwebhook.Options{Policy: webhookPolicy}), fake.New(),
	}
	items = append(items, notificationProviders(publicPolicy, webhookPolicy)...)
	for _, item := range items {
		if err := registry.Register(item); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

func MustRegistry() *providers.Registry {
	return MustRegistryWithOptions(RegistryOptions{})
}

func MustRegistryWithOptions(options RegistryOptions) *providers.Registry {
	registry, err := NewRegistryWithOptions(options)
	if err != nil {
		panic(err)
	}
	return registry
}

func option(label string, value any) providers.FormOption {
	return providers.FormOption{Label: label, Value: value}
}
func field(key, label, fieldType string, required, secret bool) providers.FormField {
	return providers.FormField{Key: key, Label: label, Type: fieldType, Required: required, Secret: secret, WriteOnly: secret}
}
func secretURLField(key, label string) providers.FormField {
	item := field(key, label, "url", true, true)
	item.Validation.AllowedSchemes = []string{"http", "https"}
	return item
}
func selectField(key, label string, required bool, defaultValue any, options ...providers.FormOption) providers.FormField {
	item := field(key, label, "select", required, false)
	item.Default = defaultValue
	item.Options = options
	return item
}
func switchField(key, label string, defaultValue bool) providers.FormField {
	item := field(key, label, "switch", false, false)
	item.Default = defaultValue
	return item
}
func limits(rate float64, burst, concurrency int) providers.RateLimitConfig {
	return providers.RateLimitConfig{RatePerSecond: rate, Burst: burst, MaxConcurrency: concurrency}
}
func definition(category, providerType, name, description string, capabilities providers.Capabilities, rate providers.RateLimitConfig, timeout int, formats []string, sections ...providers.FormSection) providers.ProviderDefinition {
	return providers.ProviderDefinition{Category: category, Type: providerType, DisplayName: name, Description: description, SchemaVersion: providers.SchemaVersion, Capabilities: capabilities, Form: providers.FormSchema{Version: providers.SchemaVersion, Sections: sections}, DefaultRateLimit: rate, DefaultTimeoutMS: timeout, DefaultMaxAttempts: 8, SupportedFormats: formats}
}

func telegramDefinition() providers.ProviderDefinition {
	token := field("bot_token", "Bot Token", "secret", true, true)
	chat := field("chat_id", "Chat ID", "text", true, false)
	thread := field("message_thread_id", "Topic ID", "number", false, false)
	thread.Advanced = true
	min := float64(1)
	thread.Validation.Min = &min
	api := field("api_base_url", "API Base URL", "url", true, false)
	api.Default = "https://api.telegram.org"
	api.Advanced = true
	api.Validation.AllowedSchemes = []string{"https"}
	return definition(providers.CategoryChat, "telegram", "Telegram Bot", "Send messages via the Telegram Bot API", providers.Capabilities{SupportsTitle: true, SupportsHTML: true, SupportsMarkdown: true}, limits(.9, 1, 1), 15000, []string{"text", "html", "markdown"},
		providers.FormSection{Key: "connection", Title: "Connection", Fields: []providers.FormField{token, chat, thread, api}},
		providers.FormSection{Key: "message", Title: "Message", Fields: []providers.FormField{selectField("parse_mode", "Parse mode", false, "HTML", option("HTML", "HTML"), option("MarkdownV2", "MarkdownV2"), option("Plain text", "")), switchField("disable_notification", "Silent notification", false), switchField("protect_content", "Protect content", false), selectField("oversize_policy", "Oversize handling", true, "truncate", option("Truncate", "truncate"), option("Reject", "reject"))}},
	)
}

func smtpDefinition() providers.ProviderDefinition {
	host := field("host", "SMTP Host", "text", true, false)
	hostMax := 253
	host.Validation.MaxLength = &hostMax
	port := field("port", "Port", "number", true, false)
	port.Default = 587
	min, max := float64(1), float64(65535)
	port.Validation.Min, port.Validation.Max = &min, &max
	password := field("password", "Password", "secret", false, true)
	to := field("to", "Recipients", "email_list", true, false)
	one, recipientsMax := 1, 100
	to.Validation.ItemsMin = &one
	to.Validation.ItemsMax = &recipientsMax
	security := selectField("security", "Connection security", true, "starttls", option("TLS", "tls"), option("STARTTLS", "starttls"), option("Plaintext", "plain"))
	security.Help = "Plaintext mode sends unencrypted email and forbids login credentials."
	fromName := field("from_name", "Sender name", "text", false, false)
	fromNameMax := 256
	fromName.Validation.MaxLength = &fromNameMax
	cc := field("cc", "Cc", "email_list", false, false)
	bcc := field("bcc", "Bcc", "email_list", false, false)
	cc.Validation.ItemsMax, bcc.Validation.ItemsMax = &recipientsMax, &recipientsMax
	subjectPrefix := field("subject_prefix", "Subject prefix", "text", false, false)
	subjectPrefixMax := 128
	subjectPrefix.Validation.MaxLength = &subjectPrefixMax
	return definition(providers.CategoryGeneral, "smtp", "SMTP email", "Send email through an SMTP server", providers.Capabilities{SupportsTitle: true, SupportsHTML: true}, limits(5, 5, 2), 30000, []string{"text", "html"},
		providers.FormSection{Key: "connection", Title: "Server", Fields: []providers.FormField{host, port, security, field("username", "Username", "text", false, false), password}},
		providers.FormSection{Key: "addresses", Title: "Email addresses", Fields: []providers.FormField{field("from_address", "From address", "email", true, false), fromName, to, cc, bcc, field("reply_to", "Reply-to address", "email", false, false)}},
		providers.FormSection{Key: "message", Title: "Message", Fields: []providers.FormField{subjectPrefix, switchField("send_html", "Send HTML", true)}},
	)
}

func dingtalkDefinition() providers.ProviderDefinition {
	return robotDefinition("dingtalk_robot", "DingTalk bot", "Send messages via a custom DingTalk group bot", []providers.FormField{
		secretURLField("webhook_url", "Webhook URL"), field("sign_secret", "Signing secret", "secret", false, true),
		selectField("message_type", "Message type", true, "markdown", option("Text", "text"), option("Markdown", "markdown")), field("at_mobiles", "Mention phone numbers", "tags", false, false), field("at_user_ids", "Mention user IDs", "tags", false, false), switchField("at_all", "Mention everyone", false), oversizeField(),
	})
}

func feishuDefinition() providers.ProviderDefinition {
	locale := selectField("locale", "Language", true, "zh_cn", option("Simplified Chinese", "zh_cn"), option("English", "en_us"))
	return robotDefinition("feishu_robot", "Feishu bot", "Send messages via a custom Feishu group bot", []providers.FormField{
		secretURLField("webhook_url", "Webhook URL"), field("sign_secret", "Signing secret", "secret", false, true), selectField("message_type", "Message type", true, "text", option("Text", "text"), option("Rich text", "post"), option("Card", "interactive")), locale, oversizeField(),
	})
}

func wecomDefinition() providers.ProviderDefinition {
	return robotDefinition("wecom_robot", "WeCom bot", "Send messages via a WeCom group bot", []providers.FormField{
		secretURLField("webhook_url", "Webhook URL"), selectField("message_type", "Message type", true, "markdown", option("Text", "text"), option("Markdown", "markdown"), option("Markdown V2", "markdown_v2")), field("mentioned_list", "Mention users", "tags", false, false), field("mentioned_mobile_list", "Mention phone numbers", "tags", false, false), oversizeField(),
	})
}

func robotDefinition(providerType, name, description string, fields []providers.FormField) providers.ProviderDefinition {
	formats := []string{"text", "markdown"}
	if providerType == "feishu_robot" {
		formats = []string{"text", "post", "card"}
	} else if providerType == "wecom_robot" {
		formats = []string{"text", "markdown", "markdown_v2"}
	}
	return definition(providers.CategoryChat, providerType, name, description, providers.Capabilities{SupportsTitle: true, SupportsMarkdown: true}, limits(.25, 1, 1), 15000, formats, providers.FormSection{Key: "message", Title: "Bot settings", Fields: fields})
}
func oversizeField() providers.FormField {
	return selectField("oversize_policy", "Oversize handling", true, "truncate", option("Truncate", "truncate"), option("Reject", "reject"))
}

func webhookDefinition() providers.ProviderDefinition {
	urlField := secretURLField("url", "Webhook URL")
	headers := field("headers", "Request headers", "key_value", false, true)
	authType := selectField("auth_type", "Authentication method", true, "none", option("None", "none"), option("Bearer", "bearer"), option("Basic", "basic"), option("Custom header", "header"))
	bearer := field("bearer_token", "Bearer Token", "secret", true, true)
	bearer.VisibleWhen = &providers.VisibilityRule{Field: "auth_type", Op: "equals", Value: "bearer"}
	username := field("basic_username", "Basic username", "text", true, false)
	username.VisibleWhen = &providers.VisibilityRule{Field: "auth_type", Op: "equals", Value: "basic"}
	password := field("basic_password", "Basic password", "secret", true, true)
	password.VisibleWhen = &providers.VisibilityRule{Field: "auth_type", Op: "equals", Value: "basic"}
	headerName := field("auth_header_name", "Auth header name", "text", true, false)
	headerName.VisibleWhen = &providers.VisibilityRule{Field: "auth_type", Op: "equals", Value: "header"}
	headerValue := field("auth_header_value", "Auth header value", "secret", true, true)
	headerValue.VisibleWhen = &providers.VisibilityRule{Field: "auth_type", Op: "equals", Value: "header"}
	signatureSecret := field("signature_secret", "Signing secret", "secret", true, true)
	signatureSecret.VisibleWhen = &providers.VisibilityRule{Field: "signature_type", Op: "equals", Value: "hmac_sha256"}
	signatureHeader := field("signature_header", "Signature header", "text", true, false)
	signatureHeader.Default = "X-Signature"
	signatureHeader.VisibleWhen = signatureSecret.VisibleWhen
	timestampHeader := field("timestamp_header", "Timestamp header", "text", true, false)
	timestampHeader.Default = "X-Timestamp"
	timestampHeader.VisibleWhen = signatureSecret.VisibleWhen
	timeout := field("timeout_ms", "Request timeout (ms)", "number", true, false)
	timeout.Default = 15000
	min, max := float64(1000), float64(120000)
	timeout.Validation.Min, timeout.Validation.Max = &min, &max
	statuses := field("success_statuses", "Success status codes", "text", true, false)
	statuses.Default = "200-299"
	statuses.Validation.Pattern = `^[1-5][0-9]{2}(-[1-5][0-9]{2})?(,[1-5][0-9]{2}(-[1-5][0-9]{2})?)*$`
	contentType := field("content_type", "Content-Type", "text", true, false)
	contentType.Default = "application/json"
	bodyTemplate := field("body_template", "Body template", "template", true, false)
	bodyTemplate.Default = "{{ .Body }}"
	return definition(providers.CategoryGeneral, "generic_webhook", "Generic HTTP webhook", "Send messages to a configurable HTTP endpoint", providers.Capabilities{SupportsTitle: true, SupportsMarkdown: true}, limits(10, 20, 8), 15000, []string{"text", "markdown", "json"},
		providers.FormSection{Key: "request", Title: "Request", Fields: []providers.FormField{urlField, selectField("method", "HTTP method", true, "POST", option("POST", "POST"), option("PUT", "PUT"), option("PATCH", "PATCH")), contentType, headers, switchField("follow_redirects", "Follow redirects", false), timeout}},
		providers.FormSection{Key: "authentication", Title: "Authentication", Fields: []providers.FormField{authType, bearer, username, password, headerName, headerValue}},
		providers.FormSection{Key: "payload", Title: "Payload", Fields: []providers.FormField{bodyTemplate, selectField("signature_type", "Signing method", true, "none", option("None", "none"), option("HMAC-SHA256", "hmac_sha256")), signatureSecret, signatureHeader, timestampHeader}},
		providers.FormSection{Key: "success", Title: "Success criteria", Fields: []providers.FormField{statuses, field("success_json_path", "Success JSON path", "text", false, false), field("success_expected_value", "Expected value", "text", false, false)}},
	)
}
