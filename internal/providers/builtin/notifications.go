package builtin

import (
	"slices"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/httpnotify"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
)

func notificationProviders(public, selfHosted outbound.Policy) []providers.Provider {
	secret := func(key, label, help string) providers.FormField {
		f := field(key, label, "secret", true, true)
		f.Help = help
		return f
	}
	optional := func(key, label, placeholder string) providers.FormField {
		f := field(key, label, "text", false, false)
		f.Placeholder = placeholder
		return f
	}
	server := func(base string) providers.FormField {
		f := field("server_url", "服务地址", "url", true, false)
		f.Validation.AllowedSchemes = []string{"http", "https"}
		f.Placeholder = "https://push.example.com"
		f.Help = "填写服务根地址，可包含反向代理路径前缀，凭据请填在独立字段中。"
		if base != "" {
			f.Default = base
		}
		return f
	}
	priority := func(value int, low, high float64) providers.FormField {
		f := field("priority", "优先级", "number", true, false)
		f.Default, f.Validation.Min, f.Validation.Max = value, &low, &high
		return f
	}
	tags := field("tags", "标签", "tags", false, false)
	tags.Placeholder = "alerts, production"
	click := switchField("open_url", "点击打开消息链接", true)
	click.Help = "使用消息中的 HTTP 或 HTTPS 链接。"
	icon := field("icon", "图标地址", "url", false, false)
	icon.Validation.AllowedSchemes = []string{"https", "http"}
	avatar := field("avatar_url", "头像地址", "url", false, false)
	avatar.Validation.AllowedSchemes = []string{"https"}
	topic := field("topic", "主题", "text", true, false)
	topic.Validation.Pattern = "^[a-zA-Z0-9_-]{1,64}$"
	topic.Help = "与订阅端一致。公开服务器上请使用难以猜测的主题名。"
	threadID := optional("thread_id", "子频道 ID", "例如 123456789012345678")
	threadID.Validation.Pattern = "^[0-9]{1,20}$"
	spt := secret("spt", "个人推送令牌（SPT）", "从 WxPusher 客户端「我的 → SPT」复制一个以 SPT_ 开头的令牌。")
	spt.Validation.Pattern = "^SPT_[A-Za-z0-9_-]+$"
	push := func(platform httpnotify.Platform, policy outbound.Policy, name, description string, connection []providers.FormField, options ...providers.FormField) providers.Provider {
		return notification(platform, policy, providers.CategoryPush, name, description, connection, options)
	}
	chat := func(platform httpnotify.Platform, name, description, help string, options ...providers.FormField) providers.Provider {
		webhook := secretURLField("webhook_url", "Webhook URL")
		webhook.Validation.AllowedSchemes = []string{"https"}
		webhook.Help = help
		return notification(platform, public, providers.CategoryChat, name, description, []providers.FormField{webhook}, options)
	}
	return []providers.Provider{
		push(httpnotify.ServerChan, public, "Server酱", "通过 Server酱推送到绑定的接收端", []providers.FormField{
			secret("send_key", "SendKey", "自动识别 Turbo（SCT）、Server酱³（sctp）和 Max（scx-）。"),
		}, tags),
		push(httpnotify.PushPlus, public, "PushPlus", "通过 PushPlus 推送到个人或群组", []providers.FormField{
			secret("token", "Token", "使用 PushPlus 用户令牌或消息令牌。"),
			optional("topic", "群组编码", "留空发给自己"),
		}),
		push(httpnotify.WxPusher, public, "WxPusher", "使用 WxPusher 极简推送给自己发送消息", []providers.FormField{spt}, click),
		push(httpnotify.Bark, selfHosted, "Bark", "向 Bark 绑定的 Apple 设备推送通知", []providers.FormField{
			server("https://api.day.app"), secret("device_key", "设备密钥", "填写 Bark 推送地址中的设备密钥。"),
		}, optional("group", "分组", "例如 production"), optional("sound", "铃声", "例如 alarm"), icon,
			selectField("level", "通知级别", true, "active", option("普通", "active"), option("静默", "passive"), option("时效性", "timeSensitive"), option("关键警报", "critical")), click),
		push(httpnotify.PushDeer, selfHosted, "PushDeer", "使用 PushDeer 官方或自建服务发送消息", []providers.FormField{
			server("https://api2.pushdeer.com"), secret("push_key", "PushKey", "填写 PushDeer 客户端生成的推送密钥。"),
		}),
		push(httpnotify.Ntfy, selfHosted, "ntfy", "向 ntfy 订阅主题发布消息", []providers.FormField{
			server("https://ntfy.sh"), topic, field("access_token", "访问令牌", "secret", false, true),
		}, priority(3, 1, 5), tags, click),
		push(httpnotify.Gotify, selfHosted, "Gotify", "通过自建 Gotify 应用推送消息", []providers.FormField{
			server(""), secret("app_token", "应用令牌", "在 Gotify 的 Apps 中创建应用并复制令牌。"),
		}, priority(5, 0, 10)),
		push(httpnotify.Pushover, public, "Pushover", "推送到 Pushover 用户或设备", []providers.FormField{
			secret("app_token", "应用令牌", "填写应用的 API Token。"), secret("user_key", "用户密钥", "填写用户或群组的 Key。"),
			optional("device", "设备名称", "留空发给全部设备"),
		}, priority(0, -2, 1), optional("sound", "铃声", "例如 pushover"), click),
		chat(httpnotify.Slack, "Slack", "通过 Incoming Webhook 发送到指定频道", "粘贴 Slack 应用的 Incoming Webhook 地址。",
			switchField("unfurl_links", "展开链接和媒体预览", false)),
		chat(httpnotify.Discord, "Discord", "通过 Webhook 发送到频道或子频道", "从频道设置的集成页面复制 Webhook 地址。",
			optional("username", "发送者名称", "留空使用 Webhook 默认名称"), avatar, threadID),
		chat(httpnotify.Teams, "Microsoft Teams", "通过 Workflows 发送自适应卡片", "使用 Teams 工作流生成的 Webhook 地址，触发器应允许任何人调用。"),
		chat(httpnotify.GoogleChat, "Google Chat", "通过 Webhook 发送到聊天室", "粘贴含 key 和 token 的聊天室 Webhook 地址。",
			optional("thread_key", "消息线程标识", "留空开启新线程")),
	}
}

func notification(platform httpnotify.Platform, policy outbound.Policy, category, name, description string, connection, options []providers.FormField) providers.Provider {
	capabilities := providers.Capabilities{SupportsTitle: true, SupportsHTML: slices.Contains(platform.Formats, "html"), SupportsMarkdown: slices.Contains(platform.Formats, "markdown")}
	def := definition(category, platform.Type, name, description, capabilities, limits(1, 1, 1), 15000, platform.Formats,
		providers.FormSection{Key: "connection", Title: "连接", Fields: connection},
		providers.FormSection{Key: "message", Title: "消息", Fields: append(options, oversizeField())})
	return httpnotify.New(def, policy, platform)
}
