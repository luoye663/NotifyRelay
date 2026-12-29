package httpnotify

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/luoye663/NotifyRelay/internal/providers"
)

func (c config) tags() []string {
	if items, ok := c["tags"].([]string); ok {
		return items
	}
	items, _ := c["tags"].([]any)
	tags := make([]string, 0, len(items))
	for _, item := range items {
		if tag, ok := item.(string); ok {
			tags = append(tags, tag)
		}
	}
	return tags
}

func (c config) endpoint(path string) string {
	return strings.TrimRight(c.text("server_url"), "/") + path
}

func (m message) withTitle() string {
	if m.title == "" {
		return m.body
	}
	return m.title + "\n" + m.body
}

func (m message) defaultTitle() string {
	if strings.TrimSpace(m.title) == "" {
		return "NotifyRelay"
	}
	return m.title
}

func put(body fields, key, value string) {
	if value != "" {
		body[key] = value
	}
}

var (
	maxKey   = regexp.MustCompile(`^scx-([1-9][0-9]{0,19})-[A-Za-z0-9_-]+$`)
	sc3Key   = regexp.MustCompile(`^sctp([0-9]{1,63})t[A-Za-z0-9_-]+$`)
	turboKey = regexp.MustCompile(`^SCT[A-Za-z0-9_-]+$`)
)

// 三代 SendKey 对应不同域名。只用匹配出的数字构造子域，格式错误时不能将密钥发往其他入口。
func serverChanURL(key string) string {
	if m := maxKey.FindStringSubmatch(key); m != nil {
		return "https://" + m[1] + ".max.ft07.com/" + key + ".send"
	}
	if m := sc3Key.FindStringSubmatch(key); m != nil {
		return "https://" + m[1] + ".push.ft07.com/send/" + key + ".send"
	}
	if turboKey.MatchString(key) {
		return "https://sctapi.ftqq.com/" + key + ".send"
	}
	return ""
}

var ServerChan = Platform{
	Type: "serverchan", bodyField: "desp", Formats: []string{"text", "markdown"}, titleRunes: 32, bodyBytes: 32 << 10, form: true,
	validate: func(c config) error {
		if serverChanURL(c.text("send_key")) == "" {
			return providers.ValidationErrors{"send_key": {Reason: "SEND_KEY_INVALID", Message: "Check SendKey format and capitalization"}}
		}
		return nil
	},
	render: func(c config, m message) fields {
		b := fields{"title": m.defaultTitle(), "desp": m.body}
		put(b, "tags", strings.Join(c.tags(), "|"))
		return b
	},
	prepare: func(c config, _ fields, _ http.Header) string { return serverChanURL(c.text("send_key")) },
	parse:   codeResponse("SERVERCHAN", 0),
}

var PushPlus = Platform{
	Type: "pushplus", bodyField: "content", Formats: []string{"text", "markdown", "html"}, titleRunes: 100, bodyRunes: 20000,
	render: func(c config, m message) fields {
		template := m.format
		if template == "text" {
			template = "txt"
		}
		b := fields{"title": m.defaultTitle(), "content": m.body, "template": template}
		put(b, "topic", c.text("topic"))
		return b
	},
	prepare: func(c config, b fields, _ http.Header) string {
		b["token"] = c.text("token")
		return "https://www.pushplus.plus/send"
	},
	parse: codeResponse("PUSHPLUS", 200),
}

var WxPusher = Platform{
	Type: "wxpusher", bodyField: "content", Formats: []string{"text", "markdown", "html"},
	titleRunes: 100, bodyRunes: 40000, bodyBytes: 65535,
	render: func(_ config, m message) fields {
		contentType := 1
		switch m.format {
		case "html":
			contentType = 2
		case "markdown":
			contentType = 3
		}
		b := fields{"content": m.body, "contentType": contentType}
		put(b, "summary", m.title)
		// 截断链接可能改变跳转目标，超长时只发送消息本身。
		if utf8.RuneCountInString(m.link) <= 1000 {
			put(b, "url", m.link)
		}
		return b
	},
	prepare: func(c config, b fields, _ http.Header) string {
		b["spt"] = c.text("spt")
		return "https://wxpusher.zjiecode.com/api/send/message/simple-push"
	},
	parse: parseWxPusher,
}

func parseWxPusher(raw []byte) providers.SendResult {
	var r struct {
		Code *int
		Data json.RawMessage
	}
	if json.Unmarshal(raw, &r) != nil || r.Code == nil {
		return malformed()
	}
	if *r.Code != 1000 {
		return failure("WXPUSHER_"+strconv.Itoa(*r.Code), false)
	}
	// 顶层成功时仍可能有目标失败。每个通道只发给一个 SPT，响应中回显的令牌和状态文本不能进入投递记录。
	var targets []struct {
		Code             *int
		MessageContentID int64
	}
	if json.Unmarshal(r.Data, &targets) != nil || len(targets) != 1 || targets[0].Code == nil {
		return malformed()
	}
	target := targets[0]
	if *target.Code != 1000 {
		return failure("WXPUSHER_TARGET_"+strconv.Itoa(*target.Code), false)
	}
	if target.MessageContentID > 0 {
		return accepted(strconv.FormatInt(target.MessageContentID, 10))
	}
	return accepted("")
}

var Bark = Platform{
	Type: "bark", bodyField: "body", Formats: []string{"text"}, titleRunes: 128, maxJSON: 3800,
	render: func(c config, m message) fields {
		b := fields{"title": m.title, "body": m.body}
		for _, k := range []string{"group", "sound", "icon", "level"} {
			put(b, k, c.text(k))
		}
		put(b, "url", m.link)
		return b
	},
	prepare: func(c config, b fields, _ http.Header) string {
		b["device_key"] = c.text("device_key")
		return c.endpoint("/push")
	},
	parse: codeResponse("BARK", 200),
}

var PushDeer = Platform{
	Type: "pushdeer", bodyField: "text", Formats: []string{"text", "markdown"}, titleRunes: 256, bodyBytes: 32 << 10, form: true,
	render: func(_ config, m message) fields {
		if m.title == "" {
			return fields{"text": m.body, "type": m.format}
		}
		return fields{"text": m.title, "desp": m.body, "type": m.format}
	},
	prepare: func(c config, b fields, _ http.Header) string {
		b["pushkey"] = c.text("push_key")
		return c.endpoint("/message/push")
	},
	parse: codeResponse("PUSHDEER", 0),
}

var Ntfy = Platform{
	Type: "ntfy", bodyField: "message", Formats: []string{"text", "markdown"}, titleRunes: 256, bodyBytes: 4096,
	render: func(c config, m message) fields {
		b := fields{"title": m.title, "message": m.body, "markdown": m.format == "markdown"}
		if tags := c.tags(); len(tags) > 0 {
			b["tags"] = tags
		}
		if v, ok := c["priority"]; ok {
			b["priority"] = v
		}
		put(b, "click", m.link)
		return b
	},
	prepare: func(c config, b fields, h http.Header) string {
		if token := c.text("access_token"); token != "" {
			h.Set("Authorization", "Bearer "+token)
		}
		// JSON 发布到服务根路径，主题放在请求体中。
		b["topic"] = c.text("topic")
		return c.endpoint("/")
	},
	parse: func(raw []byte) providers.SendResult {
		var r struct {
			ID    string
			Event string
		}
		if json.Unmarshal(raw, &r) != nil || r.ID == "" || r.Event != "message" {
			return malformed()
		}
		return accepted(r.ID)
	},
}

var Gotify = Platform{
	Type: "gotify", bodyField: "message", Formats: []string{"text", "markdown"}, titleRunes: 256, bodyBytes: 32 << 10,
	render: func(c config, m message) fields {
		b := fields{"title": m.title, "message": m.body}
		if v, ok := c["priority"]; ok {
			b["priority"] = v
		}
		if m.format == "markdown" {
			b["extras"] = fields{"client::display": fields{"contentType": "text/markdown"}}
		}
		return b
	},
	prepare: func(c config, _ fields, h http.Header) string {
		h.Set("X-Gotify-Key", c.text("app_token"))
		return c.endpoint("/message")
	},
	parse: func(raw []byte) providers.SendResult {
		var r struct{ ID int64 }
		if json.Unmarshal(raw, &r) != nil || r.ID <= 0 {
			return malformed()
		}
		return accepted(strconv.FormatInt(r.ID, 10))
	},
}

var Pushover = Platform{
	Type: "pushover", bodyField: "message", Formats: []string{"text", "html"}, titleRunes: 250, bodyRunes: 1024,
	render: func(c config, m message) fields {
		b := fields{"title": m.title, "message": m.body}
		if v, ok := c["priority"]; ok {
			b["priority"] = v
		}
		if m.format == "html" {
			b["html"] = 1
		}
		put(b, "url", m.link)
		put(b, "sound", c.text("sound"))
		put(b, "device", c.text("device"))
		return b
	},
	prepare: func(c config, b fields, _ http.Header) string {
		b["token"] = c.text("app_token")
		b["user"] = c.text("user_key")
		return "https://api.pushover.net/1/messages.json"
	},
	parse: func(raw []byte) providers.SendResult {
		var r struct {
			Status  *int
			Request string
		}
		if json.Unmarshal(raw, &r) != nil || r.Status == nil {
			return malformed()
		}
		if *r.Status != 1 {
			return failure("PUSHOVER_API_ERROR", false)
		}
		return accepted(r.Request)
	},
}

// 几个推送平台都用 HTTP 200 表示请求到达，业务码才决定消息是否受理。
// code 必须显式存在，避免空对象被解释成成功的零值。
func codeResponse(platform string, success int) func([]byte) providers.SendResult {
	return func(raw []byte) providers.SendResult {
		var r struct {
			Code *int
			Data json.RawMessage
		}
		if json.Unmarshal(raw, &r) != nil || r.Code == nil {
			return malformed()
		}
		code := *r.Code
		if code == success {
			var id string
			if platform == "PUSHPLUS" {
				_ = json.Unmarshal(r.Data, &id)
			}
			return accepted(id)
		}
		switch {
		case code == 429:
			return failure("RATE_LIMITED", true)
		case code == 401 || platform == "PUSHPLUS" && code == 903:
			return failure("UNAUTHORIZED", false)
		case code == 403:
			return failure("FORBIDDEN", false)
		default:
			return failure(platform+"_"+strconv.Itoa(code), code >= 500 && code < 600)
		}
	}
}
