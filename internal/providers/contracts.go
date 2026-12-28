// Package providers defines the boundary between delivery orchestration and providers.
package providers

import (
	"context"
	"time"
)

const SchemaVersion = 1

type Provider interface {
	Type() string
	Definition() ProviderDefinition
	// DecodeConfig 返回的配置由同一通道并发只读使用。ValidateConfig 仅做静态校验，动态目的地址校验在每次 Send 时执行。
	DecodeConfig(publicJSON []byte, secrets map[string]string) (any, error)
	ValidateConfig(context.Context, any) error
	MigrateConfig(context.Context, int, []byte) ([]byte, int, error)
	Render(context.Context, RenderInput, CompiledTemplate) (RenderedPayload, error)
	Send(context.Context, any, RenderedPayload) SendResult
}

type SendResult struct {
	Success           bool
	Retryable         bool
	RetryAfter        time.Duration
	HTTPStatus        int
	ProviderCode      string
	ProviderMessageID string
	ResponseExcerpt   string
	Err               error
}

const (
	CategoryPush    = "push"
	CategoryChat    = "chat"
	CategoryGeneral = "general"
)

type ProviderDefinition struct {
	Category           string          `json:"category,omitempty"`
	Type               string          `json:"type"`
	DisplayName        string          `json:"display_name"`
	Description        string          `json:"description"`
	SchemaVersion      int             `json:"schema_version"`
	Capabilities       Capabilities    `json:"capabilities"`
	Form               FormSchema      `json:"form"`
	DefaultRateLimit   RateLimitConfig `json:"default_rate_limit"`
	DefaultTimeoutMS   int             `json:"default_timeout_ms"`
	DefaultMaxAttempts int             `json:"default_max_attempts"`
	SupportedFormats   []string        `json:"supported_formats"`
}

type Capabilities struct {
	SupportsTitle    bool `json:"supports_title"`
	SupportsHTML     bool `json:"supports_html"`
	SupportsMarkdown bool `json:"supports_markdown"`
}

type RateLimitConfig struct {
	RatePerSecond  float64 `json:"rate_per_second"`
	Burst          int     `json:"burst"`
	MaxConcurrency int     `json:"max_concurrency"`
}

type FormSchema struct {
	Version  int           `json:"version"`
	Sections []FormSection `json:"sections"`
}

type FormSection struct {
	Key         string      `json:"key"`
	Title       string      `json:"title"`
	Description string      `json:"description,omitempty"`
	Fields      []FormField `json:"fields"`
}

type FormField struct {
	Key         string          `json:"key"`
	Label       string          `json:"label"`
	Type        string          `json:"type"`
	Required    bool            `json:"required"`
	Secret      bool            `json:"secret"`
	WriteOnly   bool            `json:"write_only"`
	Default     any             `json:"default,omitempty"`
	Placeholder string          `json:"placeholder,omitempty"`
	Help        string          `json:"help,omitempty"`
	Options     []FormOption    `json:"options,omitempty"`
	Validation  FieldValidation `json:"validation,omitempty"`
	VisibleWhen *VisibilityRule `json:"visible_when,omitempty"`
	Advanced    bool            `json:"advanced,omitempty"`
}

type FormOption struct {
	Label string `json:"label"`
	Value any    `json:"value"`
}

type FieldValidation struct {
	MinLength      *int     `json:"min_length,omitempty"`
	MaxLength      *int     `json:"max_length,omitempty"`
	Min            *float64 `json:"min,omitempty"`
	Max            *float64 `json:"max,omitempty"`
	Pattern        string   `json:"pattern,omitempty"`
	AllowedSchemes []string `json:"allowed_schemes,omitempty"`
	ItemsMin       *int     `json:"items_min,omitempty"`
	ItemsMax       *int     `json:"items_max,omitempty"`
	Enum           []any    `json:"enum,omitempty"`
}

type VisibilityRule struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value"`
}

// Render contracts are intentionally transport-neutral. Template compilation is stage 6.
// RenderInput.Config 是只读的公开配置，可能在同一批次的多次渲染之间复用。
type RenderInput struct {
	Message any
	Config  map[string]any
}
type CompiledTemplate struct{ Value any }
type TemplateOutput struct {
	Format  string            `json:"format"`
	Subject string            `json:"subject,omitempty"`
	Title   string            `json:"title,omitempty"`
	Body    string            `json:"body"`
	Extra   map[string]string `json:"extra,omitempty"`
}
type RenderedPayload struct {
	Value any `json:"value"`
}
