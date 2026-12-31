package templates

import "time"

func DefaultTemplates(now time.Time) []Template {
	items := []Template{
		{ID: "builtin.fake.text", Name: "Fake Text", ProviderType: "fake", Draft: Draft{Format: "text", TitleTemplate: "{{ .Title }}", BodyTemplate: "{{ .Content }}"}},
		{ID: "builtin.notifyrelay.text", Name: "NotifyRelay client", ProviderType: "notifyrelay", Draft: Draft{Format: "text", TitleTemplate: "{{ .Title }}", BodyTemplate: "{{ .Content }}"}},
		{ID: "builtin.telegram.html", Name: "Telegram HTML", ProviderType: "telegram", Draft: Draft{Format: "html", BodyTemplate: "<b>{{ escapeHTML .Title }}</b>\n{{ escapeHTML .Content }}"}},
		{ID: "builtin.telegram.markdown-v2", Name: "Telegram MarkdownV2", ProviderType: "telegram", Draft: Draft{Format: "markdown_v2", BodyTemplate: "*{{ escapeMarkdownV2 .Title }}*\n{{ escapeMarkdownV2 .Content }}"}},
		{ID: "builtin.smtp.text", Name: "SMTP Text", ProviderType: "smtp", Draft: Draft{Format: "text", SubjectTemplate: `{{ .Title }}`, BodyTemplate: "{{ .Content }}\n\nSource: {{ .Source }}"}},
		{ID: "builtin.smtp.html", Name: "SMTP HTML", ProviderType: "smtp", Draft: Draft{Format: "html", SubjectTemplate: `{{ .Title }}`, BodyTemplate: `<h2>{{ .Title }}</h2><p>{{ .Content }}</p>`}},
		{ID: "builtin.dingtalk.markdown", Name: "DingTalk Markdown", ProviderType: "dingtalk_robot", Draft: Draft{Format: "markdown", TitleTemplate: `{{ .Title }}`, BodyTemplate: "## {{ .Title }}\n\n{{ .Content }}"}},
		{ID: "builtin.feishu.text", Name: "Feishu Text", ProviderType: "feishu_robot", Draft: Draft{Format: "text", BodyTemplate: "{{ .Title }}\n{{ .Content }}"}},
		{ID: "builtin.feishu.post", Name: "Feishu Post", ProviderType: "feishu_robot", Draft: Draft{Format: "post", BodyTemplate: `{"title":{{ json .Title }},"content":[[{"tag":"text","text":{{ json .Content }}}]]}`}},
		{ID: "builtin.feishu.card", Name: "Feishu Card", ProviderType: "feishu_robot", Draft: Draft{Format: "card", BodyTemplate: `{"header":{"title":{"tag":"plain_text","content":{{ json .Title }}}},"elements":[{"tag":"div","text":{"tag":"plain_text","content":{{ json .Content }}}}]}`}},
		{ID: "builtin.wecom.markdown", Name: "WeCom Markdown", ProviderType: "wecom_robot", Draft: Draft{Format: "markdown", BodyTemplate: "## {{ .Title }}\n{{ .Content }}"}},
		{ID: "builtin.generic.json", Name: "Generic JSON", ProviderType: "generic_webhook", Draft: Draft{Format: "json", BodyTemplate: `{"id":{{ json .ID }},"title":{{ json .Title }},"content":{{ json .Content }},"level":{{ json .Level }},"server":{{ json (metadata "server.name") }}}`}},
		{ID: "builtin.digest.summary", Name: "Digest Summary", ProviderType: "digest", Draft: Draft{Format: "digest", BodyTemplate: `Digest {{ .Key }}
Window: {{ date "2006-01-02 15:04:05 MST" (localTime .WindowStart) }} - {{ date "2006-01-02 15:04:05 MST" (localTime .WindowEnd) }}
Total: {{ .TotalCount }}
Samples: {{ .StoredCount }}
Omitted: {{ .DroppedCount }}{{ range .Items }}
- {{ .Title }}: {{ .Content }}{{ end }}`}},
	}
	// 每个新增通道只有一个默认模板，确保 API 直发和路由起始格式一致。
	for _, provider := range []struct{ key, name string }{
		{"serverchan", "ServerChan"}, {"pushplus", "PushPlus"}, {"wxpusher", "WxPusher"}, {"bark", "Bark"}, {"pushdeer", "PushDeer"},
		{"ntfy", "ntfy"}, {"gotify", "Gotify"}, {"pushover", "Pushover"}, {"slack_webhook", "Slack"},
		{"discord_webhook", "Discord"}, {"teams_workflow", "Microsoft Teams"}, {"google_chat_webhook", "Google Chat"},
	} {
		items = append(items, Template{ID: "builtin." + provider.key + ".text", Name: provider.name + " Text", ProviderType: provider.key, Draft: Draft{Format: "text", TitleTemplate: "{{ .Title }}", BodyTemplate: "{{ .Content }}"}})
	}
	for index := range items {
		items[index].Version = 1
		switch items[index].ID {
		case "builtin.telegram.html", "builtin.telegram.markdown-v2", "builtin.smtp.text", "builtin.feishu.text", "builtin.digest.summary":
			items[index].Version = 2
		}
		items[index].Enabled = true
		items[index].IsBuiltin = true
		items[index].CreatedAt = now
		items[index].UpdatedAt = now
		items[index].Draft.ExtraTemplateFields = map[string]string{}
	}
	return items
}
