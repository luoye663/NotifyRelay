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
	return providers.ProviderDefinition{Category: providers.CategoryPush, Type: Type, DisplayName: "NotifyRelay 客户端", Description: "扫码绑定一台设备，通过 TLS 加密长连接接收通知。", SchemaVersion: 1,
		Capabilities:     providers.Capabilities{SupportsTitle: true, SupportsMarkdown: true},
		Form:             providers.FormSchema{Version: 1, Sections: []providers.FormSection{{Key: "device", Title: "设备配对", Description: "保存通道后，点击「管理设备」生成配对二维码。", Fields: []providers.FormField{}}}},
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
		return errors.New("客户端仅支持文本和 Markdown")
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
		return errors.New("请填写固定 HTTP/HTTPS 地址或 {{ .URL }}")
	case "app":
		if validPackage(target) {
			return nil
		}
		return errors.New("无效的 Android 应用包名")
	default:
		return errors.New("无效的通知点击动作")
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
			return providers.RenderedPayload{}, errors.New("无效的 Android 应用包名")
		}
		p.Action = &pb.Action{Kind: pb.Action_APP, Target: target}
	default:
		return providers.RenderedPayload{}, errors.New("无效的通知点击动作")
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
