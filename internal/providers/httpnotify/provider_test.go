package httpnotify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
	"github.com/luoye663/NotifyRelay/internal/templates"
)

type publicResolver struct{}

func (publicResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
}

// 在 HTTP 边界截获官方地址的请求，避免测试依赖公网 DNS 和真实账号。
type localTransport struct{ handler http.HandlerFunc }

func (tr localTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	tr.handler(recorder, req)
	return recorder.Result(), nil
}

func TestPlatformRequests(t *testing.T) {
	const link = "https://example.org/ops"
	const host = "https://push.example.org/base/"
	const hook = "https://chat.example.org/private-hook"
	tests := []struct {
		platform                        Platform
		public, secrets                 fields
		format, target, body, reply, id string
	}{
		{ServerChan, fields{"tags": []any{"a", "b"}}, fields{"send_key": "SCTprivate-key"}, "markdown", "https://sctapi.ftqq.com/SCTprivate-key.send",
			`{"title":"告警","desp":"故障 & 恢复","tags":"a|b"}`, `{"code":0}`, ""},
		{PushPlus, fields{"topic": "ops"}, fields{"token": "private-key"}, "html", "https://www.pushplus.plus/send",
			`{"token":"private-key","title":"告警","content":"故障 & 恢复","topic":"ops","template":"html"}`, `{"code":200,"data":"receipt1"}`, "receipt1"},
		{WxPusher, fields{}, fields{"spt": "SPT_private-key"}, "markdown", "https://wxpusher.zjiecode.com/api/send/message/simple-push",
			`{"spt":"SPT_private-key","summary":"告警","content":"故障 & 恢复","contentType":3,"url":"https://example.org/ops"}`,
			`{"code":1000,"data":[{"spt":"SPT_private-key","code":1000,"messageContentId":1234567890123456789}]}`, "1234567890123456789"},
		{Bark, fields{"server_url": host, "group": "ops", "level": "active", "sound": "bell", "icon": link}, fields{"device_key": "private-key"}, "text", host + "push",
			`{"device_key":"private-key","title":"告警","body":"故障 & 恢复","group":"ops","level":"active","sound":"bell","url":"https://example.org/ops","icon":"https://example.org/ops"}`, `{"code":200}`, ""},
		{PushDeer, fields{"server_url": host}, fields{"push_key": "private-key"}, "markdown", host + "message/push",
			`{"pushkey":"private-key","text":"告警","desp":"故障 & 恢复","type":"markdown"}`, `{"code":0,"content":{"result":["ok"]}}`, ""},
		{Ntfy, fields{"server_url": host, "topic": "alerts", "priority": 4, "tags": []string{"work"}}, fields{"access_token": "private-key"}, "markdown", host,
			`{"title":"告警","message":"故障 & 恢复","markdown":true,"priority":4,"topic":"alerts","tags":["work"],"click":"https://example.org/ops"}`, `{"event":"message","id":"m1"}`, "m1"},
		{Gotify, fields{"server_url": host, "priority": 5}, fields{"app_token": "private-key"}, "markdown", host + "message",
			`{"title":"告警","message":"故障 & 恢复","priority":5,"extras":{"client::display":{"contentType":"text/markdown"}}}`, `{"id":123}`, "123"},
		{Pushover, fields{"sound": "bell", "device": "work", "priority": -1}, fields{"app_token": "private-key", "user_key": "private-user"}, "html", "https://api.pushover.net/1/messages.json",
			`{"title":"告警","message":"故障 & 恢复","token":"private-key","user":"private-user","html":1,"priority":-1,"sound":"bell","device":"work","url":"https://example.org/ops"}`, `{"status":1,"request":"r1"}`, "r1"},
		{Slack, fields{"unfurl_links": false}, fields{"webhook_url": hook}, "markdown", hook,
			`{"text":"告警\n故障 & 恢复","mrkdwn":true,"unfurl_links":false,"unfurl_media":false}`, "ok\n", ""},
		{Discord, fields{"thread_id": "42", "username": "ops", "avatar_url": link}, fields{"webhook_url": hook + "?wait=false"}, "text", hook + "?thread_id=42&wait=true",
			`{"content":"告警\n故障 & 恢复","allowed_mentions":{"parse":[]},"username":"ops","avatar_url":"https://example.org/ops"}`, `{"id":"333"}`, "333"},
		{Teams, fields{}, fields{"webhook_url": hook + "?sig=private-key"}, "text", hook + "?sig=private-key",
			`{"type":"message","attachments":[{"contentType":"application/vnd.microsoft.card.adaptive","content":{"type":"AdaptiveCard","version":"1.2","body":[{"type":"TextBlock","text":"告警","weight":"Bolder","wrap":true},{"type":"TextBlock","text":"故障 & 恢复","wrap":true}]}}]}`, "", ""},
		{GoogleChat, fields{"thread_key": "ops"}, fields{"webhook_url": hook + "?key=private-key&token=a%2Bb"}, "text", hook + "?key=private-key&messageReplyOption=REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD&token=a%2Bb",
			`{"text":"告警\n故障 & 恢复","thread":{"threadKey":"ops"}}`, `{"name":"spaces/1/messages/2"}`, "spaces/1/messages/2"},
	}
	for _, tc := range tests {
		t.Run(tc.platform.Type, func(t *testing.T) {
			p := New(providers.ProviderDefinition{}, outbound.Policy{Resolver: publicResolver{}}, tc.platform)
			p.client.Transport = localTransport{func(w http.ResponseWriter, r *http.Request) {
				if r.URL.String() != tc.target || r.Method != http.MethodPost {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				if tc.platform.Type == "ntfy" && r.Header.Get("Authorization") != "Bearer private-key" || tc.platform.Type == "gotify" && r.Header.Get("X-Gotify-Key") != "private-key" {
					t.Error("missing access token")
				}
				var want, got fields
				if err := json.Unmarshal([]byte(tc.body), &want); err != nil {
					t.Fatal(err)
				}
				if tc.platform.form {
					if err := r.ParseForm(); err != nil {
						t.Fatal(err)
					}
					got = fields{}
					for key := range r.PostForm {
						got[key] = r.PostForm.Get(key)
					}
				} else if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || json.NewDecoder(r.Body).Decode(&got) != nil {
					t.Fatal("invalid JSON request")
				}
				if !reflect.DeepEqual(want, got) {
					t.Errorf("want %#v, got %#v", want, got)
				}
				if tc.platform.Type == "teams_workflow" {
					w.WriteHeader(http.StatusAccepted)
				}
				_, _ = io.WriteString(w, tc.reply)
			}}
			input := providers.RenderInput{Config: tc.public, Message: templates.TemplateMessage{URL: link}}
			payload, err := p.Render(t.Context(), input, providers.CompiledTemplate{Value: providers.TemplateOutput{Title: "告警", Body: "故障 & 恢复", Format: tc.format}})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(payload.Value)
			if err != nil || strings.Contains(string(raw), "private-") {
				t.Fatalf("unsafe rendered payload: %s, %v", raw, err)
			}
			var queued fields
			if err := json.Unmarshal(raw, &queued); err != nil {
				t.Fatal(err)
			}
			conf := fields{}
			for k, v := range tc.public {
				conf[k] = v
			}
			for k, v := range tc.secrets {
				conf[k] = v
			}
			result := p.Send(t.Context(), conf, providers.RenderedPayload{Value: queued})
			if !result.Success || result.ProviderMessageID != tc.id || strings.Contains(result.ResponseExcerpt, "private-") {
				t.Fatalf("result=%+v", result)
			}
			after, _ := json.Marshal(queued)
			if string(after) != string(raw) {
				t.Fatal("send changed queued payload")
			}
		})
	}
}

func TestServerChanKeyRouting(t *testing.T) {
	for key, want := range map[string]string{
		"sctp123tABC":   "https://123.push.ft07.com/send/sctp123tABC.send",
		"scx-42-T0k_en": "https://42.max.ft07.com/scx-42-T0k_en.send",
		"scx-0-invalid": "", "sctp@example.com/": "", "SCT/../key": "", "scx-21-": "", "sctp23t": "",
	} {
		if got := serverChanURL(key); got != want {
			t.Errorf("%q: %q", key, got)
		}
	}
}

func TestWxPusherFormatAndLink(t *testing.T) {
	p := New(providers.ProviderDefinition{}, outbound.Policy{}, WxPusher)
	const prefix = "https://example.org/"
	link := prefix + strings.Repeat("页", 1000-len(prefix))
	for _, tc := range []struct {
		format, url string
		enabled     bool
		want        fields
	}{
		{"text", link, true, fields{"content": "通知", "contentType": 1, "url": link}},
		{"html", link, false, fields{"content": "通知", "contentType": 2}},
		{"text", link + "1", true, fields{"content": "通知", "contentType": 1}},
	} {
		input := providers.RenderInput{Config: fields{"open_url": tc.enabled}, Message: templates.TemplateMessage{URL: tc.url}}
		payload, err := p.Render(t.Context(), input, providers.CompiledTemplate{Value: providers.TemplateOutput{Body: "通知", Format: tc.format}})
		if err != nil || !reflect.DeepEqual(payload.Value, tc.want) {
			t.Errorf("format=%s, open_url=%t, payload=%v, err=%v", tc.format, tc.enabled, payload.Value, err)
		}
	}
}

func TestWxPusherCharacterAndByteLimits(t *testing.T) {
	// 混合正文共 40000 个字符，预留省略号后，字节上限落在一个 emoji 中间。
	mixedPrefix := strings.Repeat("a", 31486) + strings.Repeat("🚀", 8511)
	for _, tc := range []struct {
		title, body, wantTitle, wantBody string
	}{
		{strings.Repeat("告", 101), "通知", strings.Repeat("告", 99) + "…", "通知"},
		{"", strings.Repeat("a", 40001), "", strings.Repeat("a", 39999) + "…"},
		{"", mixedPrefix + "🚀🚀🚀", "", mixedPrefix + "…"},
	} {
		m := message{title: tc.title, body: tc.body, format: "text"}
		if _, err := WxPusher.payload(config{"oversize_policy": "reject"}, m); err != tooLarge {
			t.Fatalf("reject=%v", err)
		}
		b, err := WxPusher.payload(nil, m)
		if err != nil {
			t.Fatal(err)
		}
		summary, _ := b["summary"].(string)
		body := b["content"].(string)
		if summary != tc.wantTitle || body != tc.wantBody {
			t.Errorf("invalid truncation: summary=%d runes, content=%d runes, %d bytes", utf8.RuneCountInString(summary), utf8.RuneCountInString(body), len(body))
		}
	}
}

func TestFailureClassificationAndRedaction(t *testing.T) {
	for _, tc := range []struct {
		platform       Platform
		status         int
		response, code string
		retry          bool
		delay          time.Duration
	}{
		{PushPlus, 200, `{"code":903,"msg":"private-value"}`, "UNAUTHORIZED", false, 0},
		{PushPlus, 200, `{"code":500}`, "PUSHPLUS_500", true, 0},
		{WxPusher, 200, `{"code":1001,"msg":"SPT_private-value","data":null}`, "WXPUSHER_1001", false, 0},
		{WxPusher, 200, `{"code":1000,"data":[{"code":1001,"spt":"SPT_private-value","status":"private-value"}]}`, "WXPUSHER_TARGET_1001", false, 0},
		{WxPusher, 200, `{"code":1000,"data":[]}`, "MALFORMED_RESPONSE", true, 0},
		{WxPusher, 200, `{"code":1000,"data":[{}]}`, "MALFORMED_RESPONSE", true, 0},
		{WxPusher, 200, `{"code":1000,"data":[{"code":1000},{"code":1000}]}`, "MALFORMED_RESPONSE", true, 0},
		{PushDeer, 200, `{"code":80501}`, "PUSHDEER_80501", false, 0},
		{ServerChan, 200, `{}`, "MALFORMED_RESPONSE", true, 0},
		{Bark, 200, `{"code":400}`, "BARK_400", false, 0},
		{Pushover, 200, `{"status":0}`, "PUSHOVER_API_ERROR", false, 0},
		{Teams, 200, `{"error":{"code":"private-value"}}`, "TEAMS_WORKFLOW_ERROR", false, 0},
		{Slack, 200, "invalid_token", "SLACK_WEBHOOK_ERROR", false, 0},
		{Discord, 429, `{"retry_after":1.25}`, "RATE_LIMITED", true, 1250 * time.Millisecond},
		{Ntfy, 429, "private-value", "RATE_LIMITED", true, 5 * time.Second},
		{Gotify, 503, "private-value", "HTTP_SERVER_ERROR", true, 0},
		{GoogleChat, 403, "private-value", "FORBIDDEN", false, 0},
		{Slack, 302, "private-value", "HTTP_CLIENT_ERROR", false, 0},
		{Gotify, 200, strings.Repeat("x", outbound.MaxResponseBytes+1), "RESPONSE_TOO_LARGE", false, 0},
	} {
		t.Run(tc.platform.Type+"/"+tc.code, func(t *testing.T) {
			p := New(providers.ProviderDefinition{}, outbound.Policy{Resolver: publicResolver{}}, tc.platform)
			p.client.Transport = localTransport{func(w http.ResponseWriter, r *http.Request) {
				if tc.platform.Type == "ntfy" {
					w.Header().Set("Retry-After", "5")
				}
				if tc.status == 302 {
					w.Header().Set("Location", "https://example.com/redirect")
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.response)
			}}
			c := fields{"webhook_url": "https://example.org/private-value", "server_url": "https://example.org", "send_key": "SCTprivate-value", "spt": "SPT_private-value"}
			payload, err := p.Render(t.Context(), providers.RenderInput{}, providers.CompiledTemplate{Value: providers.TemplateOutput{Format: "text", Body: "test"}})
			if err != nil {
				t.Fatal(err)
			}
			result := p.Send(t.Context(), c, payload)
			if result.Success || result.Retryable != tc.retry || result.ProviderCode != tc.code || result.RetryAfter != tc.delay || result.HTTPStatus != tc.status || result.Err == nil || strings.Contains(result.Err.Error()+result.ResponseExcerpt, "private-value") {
				t.Errorf("result=%+v", result)
			}
		})
	}
}

func TestLengthLimits(t *testing.T) {
	for _, tc := range []struct {
		p     Platform
		key   string
		limit int
		bytes bool
	}{
		{Discord, "content", 2000, false}, {Pushover, "message", 1024, false}, {Ntfy, "message", 4096, true},
		{WxPusher, "content", 65535, true},
		{GoogleChat, "", 32 << 10, true}, {Teams, "", 28 << 10, true}, {Bark, "", 3800, true},
	} {
		t.Run(tc.p.Type, func(t *testing.T) {
			m := message{title: "标题", body: strings.Repeat("通知🚀<&", 8000), format: "text"}
			if _, err := tc.p.payload(config{"oversize_policy": "reject"}, m); err != tooLarge {
				t.Fatalf("reject=%v", err)
			}
			b, err := tc.p.payload(nil, m)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(b)
			value := string(raw)
			if tc.key != "" {
				value = b[tc.key].(string)
			}
			length := len(value)
			if !tc.bytes {
				length = utf8.RuneCountInString(value)
			}
			if length > tc.limit || length < tc.limit-12 || !utf8.ValidString(value) || strings.Contains(value, "�") {
				t.Errorf("invalid truncation, length %d", length)
			}
		})
	}
}
