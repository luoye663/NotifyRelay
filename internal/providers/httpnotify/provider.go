// Package httpnotify implements HTTP push services and incoming chat webhooks.
package httpnotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
	"github.com/luoye663/NotifyRelay/internal/providers/robotutil"
	"github.com/luoye663/NotifyRelay/internal/templates"
)

type fields = map[string]any
type config map[string]any

func (c config) text(key string) string {
	value, _ := c[key].(string)
	return value
}

type message struct {
	title, body, format, link string
}

// 平台的渲染函数只接收公开配置。组装请求时才允许读取凭据，避免密钥进入预览和队列快照。
type Platform struct {
	Type    string
	Formats []string

	titleRunes, bodyRunes, bodyBytes, maxJSON int
	bodyField                                 string
	combineTitle                              bool

	validate func(config) error
	render   func(config, message) fields
	prepare  func(config, fields, http.Header) string
	form     bool
	parse    func([]byte) providers.SendResult
}

type Provider struct {
	definition providers.ProviderDefinition
	platform   Platform
	policy     outbound.Policy
	client     *http.Client
	secretKeys []string
}

func New(def providers.ProviderDefinition, policy outbound.Policy, platform Platform) Provider {
	p := Provider{definition: def, platform: platform, policy: policy, client: outbound.NewClient(policy, false, nil, 0)}
	for _, section := range def.Form.Sections {
		for _, f := range section.Fields {
			if f.Secret {
				p.secretKeys = append(p.secretKeys, f.Key)
			}
		}
	}
	return p
}

func (p Provider) Type() string                             { return p.platform.Type }
func (p Provider) Definition() providers.ProviderDefinition { return p.definition }
func (p Provider) MigrateConfig(_ context.Context, version int, raw []byte) ([]byte, int, error) {
	if version != p.definition.SchemaVersion {
		return nil, version, fmt.Errorf("unsupported schema version %d", version)
	}
	return raw, version, nil
}

func (p Provider) DecodeConfig(raw []byte, secrets map[string]string) (any, error) {
	return robotutil.DecodeConfig(raw, secrets, p.secretKeys...)
}

func (p Provider) ValidateConfig(_ context.Context, value any) error {
	c, ok := value.(fields)
	if !ok {
		return errors.New("invalid notification configuration")
	}
	if err := providers.ValidateConfig(p.definition.Form, c); err != nil {
		return err
	}
	cfg := config(c)
	for _, key := range p.secretKeys {
		if v := cfg.text(key); v != "" && (strings.TrimSpace(v) != v || strings.ContainsAny(v, "\r\n\x00")) {
			return providers.ValidationErrors{key: {Reason: "CREDENTIAL_SPACE", Message: "Check credentials for whitespace or line breaks"}}
		}
	}
	for _, key := range []string{"server_url", "webhook_url", "avatar_url", "icon"} {
		if raw := cfg.text(key); raw != "" {
			target, err := url.Parse(raw)
			if err != nil || outbound.ValidateURLSyntax(target) != nil || key == "server_url" && (target.RawQuery != "" || target.ForceQuery) {
				return providers.ValidationErrors{key: {Reason: "SERVER_URL_INVALID", Message: "Enter a valid server URL"}}
			}
		}
	}
	if v, ok := c["priority"]; ok {
		// 配置解码用 json.Number，预览及 API 表单也可能直接传入数字。
		n, err := json.Number(fmt.Sprint(v)).Float64()
		if err != nil || n != math.Trunc(n) {
			return providers.ValidationErrors{"priority": {Reason: "PRIORITY_INTEGER", Message: "Priority must be an integer"}}
		}
	}
	if p.platform.validate != nil {
		return p.platform.validate(c)
	}
	return nil
}

func (p Provider) ValidateTemplate(draft templates.Draft) error {
	if !slices.Contains(p.platform.Formats, draft.Format) {
		return errors.New("This channel does not support this message format")
	}
	return nil
}

func (p Provider) Render(_ context.Context, input providers.RenderInput, compiled providers.CompiledTemplate) (providers.RenderedPayload, error) {
	out, ok := compiled.Value.(providers.TemplateOutput)
	if !ok || !slices.Contains(p.platform.Formats, out.Format) || strings.TrimSpace(out.Body) == "" {
		return providers.RenderedPayload{}, errors.New("Unsupported message format or empty body")
	}
	m := message{title: out.Title, body: out.Body, format: out.Format}
	source, _ := input.Message.(templates.TemplateMessage)
	enabled, configured := input.Config["open_url"].(bool)
	if source.URL != "" && (!configured || enabled) {
		if u, err := url.Parse(source.URL); err == nil && u.Hostname() != "" && u.User == nil && (u.Scheme == "http" || u.Scheme == "https") {
			m.link = source.URL
		}
	}
	body, err := p.platform.payload(input.Config, m)
	return providers.RenderedPayload{Value: body}, err
}

var tooLarge = errors.New("PAYLOAD_TOO_LARGE: Message exceeds the platform length limit")

func truncateRunes(value string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit-1]) + "…"
}

func (p Platform) payload(c config, m message) (fields, error) {
	reject := c.text("oversize_policy") == "reject"
	if p.combineTitle {
		m.body, m.title = m.withTitle(), ""
	}
	title := truncateRunes(m.title, p.titleRunes)
	body := truncateRunes(m.body, p.bodyRunes)
	switch {
	case p.bodyRunes > 0 && p.bodyBytes >= len("…") && len(body) > p.bodyBytes:
		// 同时限制字符数和字节数时，长截断提示可能让字符数再次超限。只保留一个省略号，并去掉末尾不完整的字符。
		body = strings.ToValidUTF8(body[:p.bodyBytes-len("…")], "") + "…"
	case p.bodyBytes > 0:
		body = robotutil.TruncateUTF8(body, p.bodyBytes)
	}
	if reject && (title != m.title || body != m.body) {
		return nil, tooLarge
	}
	m.title, m.body = title, body
	payload := p.render(c, m)
	if p.maxJSON == 0 {
		return payload, nil
	}
	// Teams 等服务限制整个请求。按最终 JSON 字节数计算，计入转义、卡片结构和标题。
	fits := func(v fields) bool {
		raw, err := json.Marshal(v)
		return err == nil && len(raw) <= p.maxJSON
	}
	if fits(payload) {
		return payload, nil
	}
	if reject {
		return nil, tooLarge
	}
	runes := []rune(body)
	lo, hi := 0, min(len(runes), p.maxJSON)
	var best fields
	for lo <= hi {
		mid := (lo + hi) / 2
		m.body = string(runes[:mid]) + "…"
		candidate := p.render(c, m)
		if fits(candidate) {
			best = candidate
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if best == nil {
		return nil, tooLarge
	}
	return best, nil
}

func failure(code string, retry bool) providers.SendResult {
	return providers.SendResult{ProviderCode: code, Retryable: retry, Err: outbound.Errorf(code)}
}

func (p Provider) Send(ctx context.Context, value any, payload providers.RenderedPayload) providers.SendResult {
	c, ok := value.(fields)
	rendered, valid := payload.Value.(fields)
	if !ok || !valid || len(rendered) == 0 {
		return failure("PAYLOAD_INVALID", false)
	}
	// 队列和远端节点的载荷经过 JSON 反序列化，发送前检查平台必需的正文字段。
	if p.Type() == Teams.Type {
		if rendered["type"] != "message" || rendered["attachments"] == nil {
			return failure("PAYLOAD_INVALID", false)
		}
	} else if text, _ := rendered[p.platform.bodyField].(string); strings.TrimSpace(text) == "" {
		return failure("PAYLOAD_INVALID", false)
	}
	// 发送可能重试或并发执行，凭据只写入单次请求的副本。
	body := maps.Clone(rendered)
	headers := make(http.Header)
	target, err := url.Parse(p.platform.prepare(c, body, headers))
	if err != nil || p.policy.ValidateURL(ctx, target) != nil {
		if ctx.Err() != nil {
			return failure("TIMEOUT", true)
		}
		return failure("TARGET_NOT_ALLOWED", false)
	}
	var raw []byte
	if p.platform.form {
		form := url.Values{}
		for k, v := range body {
			text, ok := v.(string)
			if !ok {
				return failure("PAYLOAD_INVALID", false)
			}
			form.Set(k, text)
		}
		raw = []byte(form.Encode())
		headers.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		raw, err = json.Marshal(body)
		if err != nil {
			return failure("PAYLOAD_INVALID", false)
		}
		headers.Set("Content-Type", "application/json; charset=utf-8")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(raw))
	if err != nil {
		return failure("REQUEST_INVALID", false)
	}
	req.Header = headers
	resp, err := p.client.Do(req)
	if err != nil {
		code, safeErr := outbound.SafeNetworkError(ctx, err)
		return providers.SendResult{ProviderCode: code, Retryable: true, Err: safeErr}
	}
	defer resp.Body.Close()
	return p.readResponse(resp, c)
}

func (p Provider) readResponse(resp *http.Response, c config) providers.SendResult {
	data, oversized, err := outbound.ReadLimited(resp.Body)
	var result providers.SendResult
	switch {
	case resp.StatusCode/100 != 2:
		result = failure(robotutil.HTTPCode(resp.StatusCode), robotutil.RetryableHTTP(resp.StatusCode))
		if p.Type() == Discord.Type && resp.StatusCode == http.StatusTooManyRequests {
			result.RetryAfter = discordRetryAfter(data)
		}
	case err != nil:
		result = failure("RESPONSE_READ_FAILED", true)
	case oversized:
		result = failure("RESPONSE_TOO_LARGE", false)
	case p.Type() == Discord.Type && resp.StatusCode == http.StatusNoContent:
		// 部分兼容服务即使设置 wait=true 仍返回 204，避免重试已接受的消息。
		result = accepted("")
	default:
		result = p.platform.parse(data)
	}
	result.HTTPStatus = resp.StatusCode
	if retry := outbound.ParseRetryAfter(resp.Header.Get("Retry-After"), time.Now()); retry > 0 {
		result.RetryAfter = retry
	}
	// 部分平台会回显完整消息、目标地址甚至令牌。只保留已解析的业务码和消息标识。
	if id := result.ProviderMessageID; id != "" {
		if len(id) > 512 || strings.ContainsAny(id, "\\\r\n\t") {
			result.ProviderMessageID = ""
		}
		for _, key := range p.secretKeys {
			secret := c.text(key)
			if secret != "" && (strings.Contains(id, secret) || key == "webhook_url" && strings.Contains(secret, id)) {
				result.ProviderMessageID = ""
			}
		}
	}
	result.ResponseExcerpt = result.ProviderCode
	return result
}

func accepted(id string) providers.SendResult {
	return providers.SendResult{Success: true, ProviderCode: "OK", ProviderMessageID: id}
}

func malformed() providers.SendResult { return failure("MALFORMED_RESPONSE", true) }
