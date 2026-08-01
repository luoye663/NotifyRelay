// Package builtin contains the built-in provider definitions.
package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/providers/dingtalk"
	"github.com/yourname/notifyrelay/internal/providers/fake"
	"github.com/yourname/notifyrelay/internal/providers/feishu"
	"github.com/yourname/notifyrelay/internal/providers/genericwebhook"
	"github.com/yourname/notifyrelay/internal/providers/outbound"
	"github.com/yourname/notifyrelay/internal/providers/smtp"
	"github.com/yourname/notifyrelay/internal/providers/telegram"
	"github.com/yourname/notifyrelay/internal/providers/wecom"
)

var errSendUnavailable = errors.New("provider network sending is not implemented until stage 9")
var errRenderUnavailable = errors.New("provider rendering is not available for this provider in stage 6")

type definitionProvider struct{ definition providers.ProviderDefinition }

func (p definitionProvider) Type() string                             { return p.definition.Type }
func (p definitionProvider) Definition() providers.ProviderDefinition { return p.definition }
func (p definitionProvider) DecodeConfig(publicJSON []byte, secrets map[string]string) (any, error) {
	config := map[string]any{}
	if err := json.Unmarshal(publicJSON, &config); err != nil {
		return nil, fmt.Errorf("decode public config: %w", err)
	}
	fields := fieldsByKey(p.definition.Form)
	for key, value := range secrets {
		field, exists := fields[key]
		if !exists || !field.Secret {
			return nil, fmt.Errorf("unknown secret field %q", key)
		}
		if field.Type == "key_value" {
			var decoded map[string]any
			if err := json.Unmarshal([]byte(value), &decoded); err != nil {
				return nil, fmt.Errorf("decode secret field %q: %w", key, err)
			}
			config[key] = decoded
		} else {
			config[key] = value
		}
	}
	return config, nil
}
func (p definitionProvider) ValidateConfig(_ context.Context, config any) error {
	values, ok := config.(map[string]any)
	if !ok {
		return errors.New("provider config must be an object")
	}
	return providers.ValidateConfig(p.definition.Form, values)
}
func (p definitionProvider) MigrateConfig(_ context.Context, fromVersion int, publicJSON []byte) ([]byte, int, error) {
	if fromVersion != p.definition.SchemaVersion {
		return nil, fromVersion, fmt.Errorf("unsupported schema version %d", fromVersion)
	}
	return publicJSON, fromVersion, nil
}
func (p definitionProvider) Render(_ context.Context, _ providers.RenderInput, _ providers.CompiledTemplate) (providers.RenderedPayload, error) {
	return providers.RenderedPayload{}, errRenderUnavailable
}
func (p definitionProvider) Send(context.Context, any, providers.RenderedPayload) providers.SendResult {
	return providers.SendResult{ProviderCode: "PROVIDER_NOT_IMPLEMENTED", Err: errSendUnavailable}
}

type RegistryOptions struct {
	AllowPrivateWebhookTargets  bool
	GenericProxyURL             string
	AllowGenericWebhookViaProxy bool
}

func NewRegistry() (*providers.Registry, error) { return NewRegistryWithOptions(RegistryOptions{}) }

func NewRegistryWithOptions(options RegistryOptions) (*providers.Registry, error) {
	registry := providers.NewRegistry()
	genericPolicy := outbound.Policy{AllowPrivate: options.AllowPrivateWebhookTargets}
	if options.AllowGenericWebhookViaProxy && options.GenericProxyURL != "" {
		parsed, err := url.Parse(options.GenericProxyURL)
		if err != nil || parsed.User != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil, errors.New("configured outbound proxy URL is invalid")
		}
		genericPolicy.ProxyURL = parsed
	}
	items := []providers.Provider{
		telegram.New(telegramDefinition(), telegram.Options{}), smtp.New(smtpDefinition(), smtp.Options{}),
		dingtalk.New(dingtalkDefinition(), dingtalk.Options{Policy: outbound.Policy{AllowPrivate: options.AllowPrivateWebhookTargets}}),
		feishu.New(feishuDefinition(), feishu.Options{Policy: outbound.Policy{AllowPrivate: options.AllowPrivateWebhookTargets}}),
		wecom.New(wecomDefinition(), wecom.Options{Policy: outbound.Policy{AllowPrivate: options.AllowPrivateWebhookTargets}}),
		genericwebhook.New(webhookDefinition(), genericwebhook.Options{Policy: genericPolicy}), fake.New(),
	}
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

func fieldsByKey(schema providers.FormSchema) map[string]providers.FormField {
	result := map[string]providers.FormField{}
	for _, section := range schema.Sections {
		for _, field := range section.Fields {
			result[field.Key] = field
		}
	}
	return result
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
func definition(providerType, name, description string, capabilities providers.Capabilities, rate providers.RateLimitConfig, timeout int, formats []string, sections ...providers.FormSection) providers.ProviderDefinition {
	return providers.ProviderDefinition{Type: providerType, DisplayName: name, Description: description, SchemaVersion: providers.SchemaVersion, Capabilities: capabilities, Form: providers.FormSchema{Version: providers.SchemaVersion, Sections: sections}, DefaultRateLimit: rate, DefaultTimeoutMS: timeout, DefaultMaxAttempts: 8, SupportedFormats: formats}
}

func telegramDefinition() providers.ProviderDefinition {
	token := field("bot_token", "Bot Token", "secret", true, true)
	chat := field("chat_id", "Chat ID", "text", true, false)
	thread := field("message_thread_id", "话题 ID", "number", false, false)
	thread.Advanced = true
	min := float64(1)
	thread.Validation.Min = &min
	api := field("api_base_url", "API Base URL", "url", true, false)
	api.Default = "https://api.telegram.org"
	api.Advanced = true
	api.Validation.AllowedSchemes = []string{"https"}
	return definition("telegram", "Telegram Bot", "通过 Telegram Bot API 投递消息", providers.Capabilities{SupportsTitle: true, SupportsHTML: true, SupportsMarkdown: true}, limits(.9, 1, 1), 15000, []string{"text", "html", "markdown"},
		providers.FormSection{Key: "connection", Title: "连接", Fields: []providers.FormField{token, chat, thread, api}},
		providers.FormSection{Key: "message", Title: "消息", Fields: []providers.FormField{selectField("parse_mode", "解析模式", false, "HTML", option("HTML", "HTML"), option("MarkdownV2", "MarkdownV2"), option("纯文本", "")), switchField("disable_notification", "静默通知", false), switchField("protect_content", "保护内容", false), selectField("oversize_policy", "超长内容处理", true, "truncate", option("截断", "truncate"), option("拒绝", "reject"))}},
	)
}

func smtpDefinition() providers.ProviderDefinition {
	host := field("host", "SMTP Host", "text", true, false)
	hostMax := 253
	host.Validation.MaxLength = &hostMax
	port := field("port", "端口", "number", true, false)
	port.Default = 587
	min, max := float64(1), float64(65535)
	port.Validation.Min, port.Validation.Max = &min, &max
	password := field("password", "密码", "secret", false, true)
	to := field("to", "收件人", "email_list", true, false)
	one, recipientsMax := 1, 100
	to.Validation.ItemsMin = &one
	to.Validation.ItemsMax = &recipientsMax
	security := selectField("security", "连接安全", true, "starttls", option("TLS", "tls"), option("STARTTLS", "starttls"), option("明文", "plain"))
	security.Help = "明文模式不加密邮件内容，且禁止发送登录凭证。"
	fromName := field("from_name", "发件人名称", "text", false, false)
	fromNameMax := 256
	fromName.Validation.MaxLength = &fromNameMax
	cc := field("cc", "抄送", "email_list", false, false)
	bcc := field("bcc", "密送", "email_list", false, false)
	cc.Validation.ItemsMax, bcc.Validation.ItemsMax = &recipientsMax, &recipientsMax
	subjectPrefix := field("subject_prefix", "主题前缀", "text", false, false)
	subjectPrefixMax := 128
	subjectPrefix.Validation.MaxLength = &subjectPrefixMax
	return definition("smtp", "SMTP 邮件", "通过 SMTP 服务器投递邮件", providers.Capabilities{SupportsTitle: true, SupportsHTML: true}, limits(5, 5, 2), 30000, []string{"text", "html"},
		providers.FormSection{Key: "connection", Title: "服务器", Fields: []providers.FormField{host, port, security, field("username", "用户名", "text", false, false), password}},
		providers.FormSection{Key: "addresses", Title: "邮件地址", Fields: []providers.FormField{field("from_address", "发件地址", "email", true, false), fromName, to, cc, bcc, field("reply_to", "回复地址", "email", false, false)}},
		providers.FormSection{Key: "message", Title: "消息", Fields: []providers.FormField{subjectPrefix, switchField("send_html", "发送 HTML", true)}},
	)
}

func dingtalkDefinition() providers.ProviderDefinition {
	return robotDefinition("dingtalk_robot", "钉钉群机器人", "通过钉钉群自定义机器人投递消息", []providers.FormField{
		secretURLField("webhook_url", "Webhook URL"), field("sign_secret", "签名密钥", "secret", false, true),
		selectField("message_type", "消息类型", true, "markdown", option("文本", "text"), option("Markdown", "markdown")), field("at_mobiles", "@ 手机号", "tags", false, false), field("at_user_ids", "@ 用户 ID", "tags", false, false), switchField("at_all", "@ 所有人", false), oversizeField(),
	})
}

func feishuDefinition() providers.ProviderDefinition {
	locale := selectField("locale", "语言", true, "zh_cn", option("简体中文", "zh_cn"), option("English", "en_us"))
	return robotDefinition("feishu_robot", "飞书群机器人", "通过飞书群自定义机器人投递消息", []providers.FormField{
		secretURLField("webhook_url", "Webhook URL"), field("sign_secret", "签名密钥", "secret", false, true), selectField("message_type", "消息类型", true, "text", option("文本", "text"), option("富文本", "post"), option("卡片", "interactive")), locale, oversizeField(),
	})
}

func wecomDefinition() providers.ProviderDefinition {
	return robotDefinition("wecom_robot", "企业微信群机器人", "通过企业微信群机器人投递消息", []providers.FormField{
		secretURLField("webhook_url", "Webhook URL"), selectField("message_type", "消息类型", true, "markdown", option("文本", "text"), option("Markdown", "markdown"), option("Markdown V2", "markdown_v2")), field("mentioned_list", "@ 用户", "tags", false, false), field("mentioned_mobile_list", "@ 手机号", "tags", false, false), oversizeField(),
	})
}

func robotDefinition(providerType, name, description string, fields []providers.FormField) providers.ProviderDefinition {
	formats := []string{"text", "markdown"}
	if providerType == "feishu_robot" {
		formats = []string{"text", "post", "card"}
	} else if providerType == "wecom_robot" {
		formats = []string{"text", "markdown", "markdown_v2"}
	}
	return definition(providerType, name, description, providers.Capabilities{SupportsTitle: true, SupportsMarkdown: true}, limits(.25, 1, 1), 15000, formats, providers.FormSection{Key: "message", Title: "机器人配置", Fields: fields})
}
func oversizeField() providers.FormField {
	return selectField("oversize_policy", "超长内容处理", true, "truncate", option("截断", "truncate"), option("拒绝", "reject"))
}

func webhookDefinition() providers.ProviderDefinition {
	urlField := secretURLField("url", "Webhook URL")
	headers := field("headers", "请求 Headers", "key_value", false, true)
	authType := selectField("auth_type", "认证方式", true, "none", option("无", "none"), option("Bearer", "bearer"), option("Basic", "basic"), option("自定义 Header", "header"))
	bearer := field("bearer_token", "Bearer Token", "secret", true, true)
	bearer.VisibleWhen = &providers.VisibilityRule{Field: "auth_type", Op: "equals", Value: "bearer"}
	username := field("basic_username", "Basic 用户名", "text", true, false)
	username.VisibleWhen = &providers.VisibilityRule{Field: "auth_type", Op: "equals", Value: "basic"}
	password := field("basic_password", "Basic 密码", "secret", true, true)
	password.VisibleWhen = &providers.VisibilityRule{Field: "auth_type", Op: "equals", Value: "basic"}
	headerName := field("auth_header_name", "认证 Header 名", "text", true, false)
	headerName.VisibleWhen = &providers.VisibilityRule{Field: "auth_type", Op: "equals", Value: "header"}
	headerValue := field("auth_header_value", "认证 Header 值", "secret", true, true)
	headerValue.VisibleWhen = &providers.VisibilityRule{Field: "auth_type", Op: "equals", Value: "header"}
	signatureSecret := field("signature_secret", "签名密钥", "secret", true, true)
	signatureSecret.VisibleWhen = &providers.VisibilityRule{Field: "signature_type", Op: "equals", Value: "hmac_sha256"}
	signatureHeader := field("signature_header", "签名 Header", "text", true, false)
	signatureHeader.Default = "X-Signature"
	signatureHeader.VisibleWhen = signatureSecret.VisibleWhen
	timestampHeader := field("timestamp_header", "时间戳 Header", "text", true, false)
	timestampHeader.Default = "X-Timestamp"
	timestampHeader.VisibleWhen = signatureSecret.VisibleWhen
	timeout := field("timeout_ms", "请求超时（毫秒）", "number", true, false)
	timeout.Default = 15000
	min, max := float64(1000), float64(120000)
	timeout.Validation.Min, timeout.Validation.Max = &min, &max
	statuses := field("success_statuses", "成功状态码", "text", true, false)
	statuses.Default = "200-299"
	statuses.Validation.Pattern = `^[1-5][0-9]{2}(-[1-5][0-9]{2})?(,[1-5][0-9]{2}(-[1-5][0-9]{2})?)*$`
	contentType := field("content_type", "Content-Type", "text", true, false)
	contentType.Default = "application/json"
	bodyTemplate := field("body_template", "Body 模板", "template", true, false)
	bodyTemplate.Default = "{{ .Body }}"
	return definition("generic_webhook", "通用 HTTP Webhook", "向可配置 HTTP 端点投递消息", providers.Capabilities{SupportsTitle: true, SupportsMarkdown: true}, limits(10, 20, 8), 15000, []string{"text", "markdown", "json"},
		providers.FormSection{Key: "request", Title: "请求", Fields: []providers.FormField{urlField, selectField("method", "HTTP 方法", true, "POST", option("POST", "POST"), option("PUT", "PUT"), option("PATCH", "PATCH")), contentType, headers, switchField("follow_redirects", "跟随重定向", false), timeout}},
		providers.FormSection{Key: "authentication", Title: "认证", Fields: []providers.FormField{authType, bearer, username, password, headerName, headerValue}},
		providers.FormSection{Key: "payload", Title: "Payload", Fields: []providers.FormField{bodyTemplate, selectField("signature_type", "签名方式", true, "none", option("无", "none"), option("HMAC-SHA256", "hmac_sha256")), signatureSecret, signatureHeader, timestampHeader}},
		providers.FormSection{Key: "success", Title: "成功判断", Fields: []providers.FormField{statuses, field("success_json_path", "成功 JSON 路径", "text", false, false), field("success_expected_value", "期望值", "text", false, false)}},
	)
}
