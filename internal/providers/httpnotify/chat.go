package httpnotify

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
)

func webhook(c config, _ fields, _ http.Header) string { return c.text("webhook_url") }

func webhookQuery(c config, params map[string]string) string {
	u, err := url.Parse(c.text("webhook_url"))
	if err != nil {
		return ""
	}
	q := u.Query()
	for key, value := range params {
		if value != "" {
			q.Set(key, value)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

var Slack = Platform{
	Type: "slack_webhook", bodyField: "text", Formats: []string{"text", "markdown"}, combineTitle: true, bodyRunes: 40000,
	render: func(c config, m message) fields {
		unfurl, _ := c["unfurl_links"].(bool)
		return fields{"text": m.body, "mrkdwn": m.format == "markdown", "unfurl_links": unfurl, "unfurl_media": unfurl}
	},
	prepare: webhook,
	parse: func(raw []byte) providers.SendResult {
		if strings.TrimSpace(string(raw)) == "ok" {
			return accepted("")
		}
		return failure("SLACK_WEBHOOK_ERROR", false)
	},
}

var Discord = Platform{
	Type: "discord_webhook", bodyField: "content", Formats: []string{"text", "markdown"}, combineTitle: true, bodyRunes: 2000,
	render: func(c config, m message) fields {
		// 路由接收的上游文本可能包含 @everyone 或角色标记，默认禁止触发提及。
		b := fields{"content": m.body, "allowed_mentions": fields{"parse": []string{}}}
		put(b, "username", c.text("username"))
		put(b, "avatar_url", c.text("avatar_url"))
		return b
	},
	prepare: func(c config, _ fields, _ http.Header) string {
		return webhookQuery(c, map[string]string{"wait": "true", "thread_id": c.text("thread_id")})
	},
	parse: func(raw []byte) providers.SendResult {
		var r struct{ ID string }
		if json.Unmarshal(raw, &r) != nil || r.ID == "" {
			return malformed()
		}
		return accepted(r.ID)
	},
}

func discordRetryAfter(raw []byte) time.Duration {
	var r struct {
		Seconds float64 `json:"retry_after"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Seconds <= 0 {
		return 0
	}
	return time.Duration(min(r.Seconds, outbound.MaxRetryAfter.Seconds()) * float64(time.Second))
}

var Teams = Platform{
	Type: "teams_workflow", Formats: []string{"text"}, titleRunes: 256, maxJSON: 28 << 10,
	render: func(_ config, m message) fields {
		blocks := []fields{}
		if m.title != "" {
			blocks = append(blocks, fields{"type": "TextBlock", "text": m.title, "weight": "Bolder", "wrap": true})
		}
		blocks = append(blocks, fields{"type": "TextBlock", "text": m.body, "wrap": true})
		card := fields{"type": "AdaptiveCard", "version": "1.2", "body": blocks}
		return fields{"type": "message", "attachments": []fields{{"contentType": "application/vnd.microsoft.card.adaptive", "content": card}}}
	},
	prepare: webhook,
	parse: func(raw []byte) providers.SendResult {
		// Workflows 通常以空的 202 响应确认接收，后续发到频道由工作流异步执行。
		if text := strings.TrimSpace(string(raw)); text == "" || text == "1" {
			return accepted("")
		}
		var r struct{ Error json.RawMessage }
		if json.Unmarshal(raw, &r) != nil {
			return malformed()
		}
		if len(r.Error) > 0 && string(r.Error) != "null" {
			return failure("TEAMS_WORKFLOW_ERROR", false)
		}
		return accepted("")
	},
}

var GoogleChat = Platform{
	Type: "google_chat_webhook", bodyField: "text", Formats: []string{"text"}, combineTitle: true, maxJSON: 32 << 10,
	validate: func(c config) error {
		u, err := url.Parse(c.text("webhook_url"))
		if err != nil || u.Query().Get("key") == "" || u.Query().Get("token") == "" {
			return providers.ValidationErrors{"webhook_url": {Reason: "CHAT_URL_INVALID", Message: "Google Chat webhook URL must include key and token"}}
		}
		return nil
	},
	render: func(c config, m message) fields {
		b := fields{"text": m.body}
		if key := c.text("thread_key"); key != "" {
			b["thread"] = fields{"threadKey": key}
		}
		return b
	},
	prepare: func(c config, b fields, h http.Header) string {
		if b["thread"] != nil {
			return webhookQuery(c, map[string]string{"messageReplyOption": "REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD"})
		}
		return webhook(c, b, h)
	},
	parse: func(raw []byte) providers.SendResult {
		var r struct{ Name string }
		if json.Unmarshal(raw, &r) != nil || r.Name == "" {
			return malformed()
		}
		return accepted(r.Name)
	},
}
