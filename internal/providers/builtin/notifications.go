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
		f := field("server_url", "Server URL", "url", true, false)
		f.Validation.AllowedSchemes = []string{"http", "https"}
		f.Placeholder = "https://push.example.com"
		f.Help = "Enter the base URL, including any reverse proxy path prefix. Use the separate credentials field."
		if base != "" {
			f.Default = base
		}
		return f
	}
	priority := func(value int, low, high float64) providers.FormField {
		f := field("priority", "Priority", "number", true, false)
		f.Default, f.Validation.Min, f.Validation.Max = value, &low, &high
		return f
	}
	tags := field("tags", "Tags", "tags", false, false)
	tags.Placeholder = "alerts, production"
	click := switchField("open_url", "Open message link on click", true)
	click.Help = "Use the HTTP or HTTPS link from the message."
	icon := field("icon", "Icon URL", "url", false, false)
	icon.Validation.AllowedSchemes = []string{"https", "http"}
	avatar := field("avatar_url", "Avatar URL", "url", false, false)
	avatar.Validation.AllowedSchemes = []string{"https"}
	topic := field("topic", "Topic", "text", true, false)
	topic.Validation.Pattern = "^[a-zA-Z0-9_-]{1,64}$"
	topic.Help = "Match the subscription topic. Use a hard-to-guess name on public servers."
	threadID := optional("thread_id", "Thread ID", "e.g. 123456789012345678")
	threadID.Validation.Pattern = "^[0-9]{1,20}$"
	spt := secret("spt", "Personal push token (SPT)", "Copy the token starting with SPT_ from Me → SPT in WxPusher.")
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
		push(httpnotify.ServerChan, public, "ServerChan", "Send to a linked device via ServerChan", []providers.FormField{
			secret("send_key", "SendKey", "Automatically detects Turbo (SCT), ServerChan³ (sctp) and Max (scx-)."),
		}, tags),
		push(httpnotify.PushPlus, public, "PushPlus", "Send to an individual or group via PushPlus", []providers.FormField{
			secret("token", "Token", "Use a PushPlus user or message token."),
			optional("topic", "Group code", "Leave blank to send to yourself"),
		}),
		push(httpnotify.WxPusher, public, "WxPusher", "Send to yourself with WxPusher Simple Push", []providers.FormField{spt}, click),
		push(httpnotify.Bark, selfHosted, "Bark", "Send to Apple devices linked to Bark", []providers.FormField{
			server("https://api.day.app"), secret("device_key", "Device key", "Enter the device key from the Bark push URL."),
		}, optional("group", "Group", "e.g. production"), optional("sound", "Sound", "e.g. alarm"), icon,
			selectField("level", "Notification level", true, "active", option("Normal", "active"), option("Silent", "passive"), option("Time sensitive", "timeSensitive"), option("Critical alert", "critical")), click),
		push(httpnotify.PushDeer, selfHosted, "PushDeer", "Send via hosted or self-hosted PushDeer", []providers.FormField{
			server("https://api2.pushdeer.com"), secret("push_key", "PushKey", "Enter the push key generated in PushDeer."),
		}),
		push(httpnotify.Ntfy, selfHosted, "ntfy", "Publish to an ntfy topic", []providers.FormField{
			server("https://ntfy.sh"), topic, field("access_token", "Access token", "secret", false, true),
		}, priority(3, 1, 5), tags, click),
		push(httpnotify.Gotify, selfHosted, "Gotify", "Send via a self-hosted Gotify server", []providers.FormField{
			server(""), secret("app_token", "Application token", "Create an app in Gotify Apps and copy its token."),
		}, priority(5, 0, 10)),
		push(httpnotify.Pushover, public, "Pushover", "Send to a Pushover user or device", []providers.FormField{
			secret("app_token", "Application token", "Enter the application API token."), secret("user_key", "User key", "Enter a user or group key."),
			optional("device", "Device name", "Leave blank for all devices"),
		}, priority(0, -2, 1), optional("sound", "Sound", "e.g. pushover"), click),
		chat(httpnotify.Slack, "Slack", "Send to a channel via an incoming webhook", "Paste the incoming webhook URL from your Slack app.",
			switchField("unfurl_links", "Expand links and media", false)),
		chat(httpnotify.Discord, "Discord", "Send to a channel or thread via webhook", "Copy the webhook URL from Integrations in channel settings.",
			optional("username", "Sender name", "Leave blank to use the webhook default"), avatar, threadID),
		chat(httpnotify.Teams, "Microsoft Teams", "Send Adaptive Cards via Workflows", "Use a Teams workflow webhook URL. The trigger must allow anyone to call it."),
		chat(httpnotify.GoogleChat, "Google Chat", "Send to a space via webhook", "Paste the space webhook URL including key and token.",
			optional("thread_key", "Thread key", "Leave blank to start a new thread")),
	}
}

func notification(platform httpnotify.Platform, policy outbound.Policy, category, name, description string, connection, options []providers.FormField) providers.Provider {
	capabilities := providers.Capabilities{SupportsTitle: true, SupportsHTML: slices.Contains(platform.Formats, "html"), SupportsMarkdown: slices.Contains(platform.Formats, "markdown")}
	def := definition(category, platform.Type, name, description, capabilities, limits(1, 1, 1), 15000, platform.Formats,
		providers.FormSection{Key: "connection", Title: "Connection", Fields: connection},
		providers.FormSection{Key: "message", Title: "Message", Fields: append(options, oversizeField())})
	return httpnotify.New(def, policy, platform)
}
