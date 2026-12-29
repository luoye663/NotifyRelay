// Package native renders messages for the local NRP device inbox.
package native

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/templates"
)

const Type = "notifyrelay"

type Provider struct{}

func (Provider) Type() string { return Type }

func (Provider) Definition() providers.ProviderDefinition {
	return providers.ProviderDefinition{Category: providers.CategoryPush, Type: Type, DisplayName: "NotifyRelay client", Description: "Pair a device to receive notifications over a persistent TLS connection.", SchemaVersion: 1,
		Capabilities:     providers.Capabilities{SupportsTitle: true, SupportsMarkdown: true},
		Form:             providers.FormSchema{Version: 1, Sections: []providers.FormSection{{Key: "device", Title: "Device pairing", Description: "Save the channel, then select Manage device to generate a pairing QR code.", Fields: []providers.FormField{}}}},
		DefaultRateLimit: providers.RateLimitConfig{RatePerSecond: 100, Burst: 100, MaxConcurrency: 4},
		DefaultTimeoutMS: 5000, DefaultMaxAttempts: 3, SupportedFormats: []string{"text", "markdown"}}
}

func (Provider) DecodeConfig(raw []byte, secrets map[string]string) (any, error) {
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil || len(secrets) > 0 || len(config) > 0 {
		return nil, errors.New("invalid native channel configuration")
	}
	return config, nil
}

func (Provider) ValidateConfig(context.Context, any) error { return nil }

func (Provider) MigrateConfig(_ context.Context, v int, b []byte) ([]byte, int, error) {
	if v != 1 {
		return nil, v, errors.New("unsupported native channel version")
	}
	return b, v, nil
}

var packageName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)

func validURL(target string) bool {
	u, err := url.ParseRequestURI(target)
	return err == nil && len(target) <= 2048 && u.Hostname() != "" && u.User == nil &&
		(u.Scheme == "http" || u.Scheme == "https") && !strings.ContainsAny(target, "\\\r\n\t ")
}

func validPackage(target string) bool {
	return len(target) <= 255 && packageName.MatchString(target)
}

// 只允许消息本身提供 URL。包名必须由管理员固定，禁止模板拼接任意 Intent。
func (Provider) ValidateTemplate(draft templates.Draft) error {
	if draft.Format != "text" && draft.Format != "markdown" {
		return errors.New("Clients only support text and Markdown")
	}
	fields := draft.ExtraTemplateFields
	target := strings.TrimSpace(fields["target"])
	switch fields["action"] {
	case "", "detail":
		return nil
	case "url":
		if target == "{{ .URL }}" || target == "{{.URL}}" || (!strings.Contains(target, "{{") && validURL(target)) {
			return nil
		}
		return errors.New("Enter a fixed HTTP/HTTPS URL or {{ .URL }}")
	case "app":
		if validPackage(target) {
			return nil
		}
		return errors.New("Invalid Android package name")
	default:
		return errors.New("Invalid notification action")
	}
}

func (Provider) Render(_ context.Context, in providers.RenderInput, compiled providers.CompiledTemplate) (providers.RenderedPayload, error) {
	out, ok := compiled.Value.(providers.TemplateOutput)
	if !ok {
		return providers.RenderedPayload{}, errors.New("invalid native template")
	}
	msg, _ := in.Message.(templates.TemplateMessage)
	p := &pb.Push{Title: out.Title, Body: out.Body, GroupKey: msg.GroupKey, Source: msg.Source, Tags: msg.Tags, Level: pb.Level(pb.Level_value[strings.ToUpper(msg.Level)]), Action: &pb.Action{}}
	if out.Format == "markdown" {
		p.Format = pb.Format_MARKDOWN
	}
	target := strings.TrimSpace(out.Extra["target"])
	switch out.Extra["action"] {
	case "", "detail":
	case "url":
		// 动态地址为空或不可用时仍投递正文，客户端打开消息详情。
		if validURL(target) {
			p.Action = &pb.Action{Kind: pb.Action_URL, Target: target}
		}
	case "app":
		if !validPackage(target) {
			return providers.RenderedPayload{}, errors.New("Invalid Android package name")
		}
		p.Action = &pb.Action{Kind: pb.Action_APP, Target: target}
	default:
		return providers.RenderedPayload{}, errors.New("Invalid notification action")
	}
	return providers.RenderedPayload{Value: p}, nil
}

// 真正的入箱由 push_enqueue 在队列完成事务内执行。这里不等待设备在线或 ACK。
func (Provider) Send(_ context.Context, _ any, p providers.RenderedPayload) providers.SendResult {
	if _, ok := p.Value.(map[string]any); !ok {
		return providers.SendResult{ProviderCode: "PAYLOAD_INVALID", Err: errors.New("invalid native payload")}
	}
	return providers.SendResult{Success: true, ProviderCode: "INBOX"}
}
