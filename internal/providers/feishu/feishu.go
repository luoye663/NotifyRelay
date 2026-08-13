// Package feishu implements Feishu custom bot delivery.
package feishu

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
	"github.com/luoye663/NotifyRelay/internal/providers/robotutil"
)

const (
	MaxRequestBytes           = 20 << 10
	MaxUnsignedRequestBytes   = MaxRequestBytes - maxSignatureOverheadBytes
	maxTimestampBytes         = 19
	maxSignatureBytes         = 44
	maxSignatureOverheadBytes = len(`,"timestamp":""`) + maxTimestampBytes +
		len(`,"sign":""`) + maxSignatureBytes
)

type Provider struct {
	definition providers.ProviderDefinition
	policy     outbound.Policy
	transport  http.RoundTripper
	now        func() time.Time
}
type Options struct {
	Policy outbound.Policy
	Now    func() time.Time
}

func New(definition providers.ProviderDefinition, options Options) Provider {
	if options.Now == nil {
		options.Now = time.Now
	}
	return Provider{definition: definition, policy: options.Policy, transport: options.Policy.Transport(), now: options.Now}
}
func (p Provider) Type() string                             { return "feishu_robot" }
func (p Provider) Definition() providers.ProviderDefinition { return p.definition }
func (p Provider) DecodeConfig(raw []byte, secrets map[string]string) (any, error) {
	return robotutil.DecodeConfig(raw, secrets, "webhook_url", "sign_secret")
}
func (p Provider) ValidateConfig(_ context.Context, value any) error {
	config, ok := value.(map[string]any)
	if !ok {
		return errors.New("Feishu configuration must be an object")
	}
	if err := providers.ValidateConfig(p.definition.Form, config); err != nil {
		return err
	}
	return robotutil.ValidateWebhook(text(config, "webhook_url"))
}
func (p Provider) MigrateConfig(_ context.Context, version int, raw []byte) ([]byte, int, error) {
	if version != p.definition.SchemaVersion {
		return nil, version, fmt.Errorf("unsupported schema version %d", version)
	}
	return raw, version, nil
}
func (p Provider) Render(_ context.Context, input providers.RenderInput, compiled providers.CompiledTemplate) (providers.RenderedPayload, error) {
	output, ok := compiled.Value.(providers.TemplateOutput)
	if !ok {
		return providers.RenderedPayload{}, errors.New("Feishu render requires template output")
	}
	messageType := text(input.Config, "message_type")
	if messageType == "" {
		switch output.Format {
		case "post":
			messageType = "post"
		case "card", "interactive":
			messageType = "interactive"
		default:
			messageType = "text"
		}
	}
	var payload map[string]any
	switch messageType {
	case "text":
		payload = map[string]any{"msg_type": "text", "content": map[string]any{"text": output.Body}}
		if raw, _ := json.Marshal(payload); len(raw) > MaxUnsignedRequestBytes {
			if text(input.Config, "oversize_policy") == "reject" {
				return providers.RenderedPayload{}, errors.New("PAYLOAD_TOO_LARGE: Feishu request exceeds safe signed limit")
			}
			payload["content"].(map[string]any)["text"] = fitText(output.Body, len(raw), MaxUnsignedRequestBytes)
		}
	case "post":
		object, err := jsonObject(output.Body)
		if err != nil || !validPost(object) {
			return providers.RenderedPayload{}, errors.New("Feishu post must be a complete JSON object")
		}
		locale := text(input.Config, "locale")
		if locale == "" {
			locale = "zh_cn"
		}
		payload = map[string]any{"msg_type": "post", "content": map[string]any{"post": map[string]any{locale: object}}}
	case "interactive":
		object, err := jsonObject(output.Body)
		if err != nil || !validCard(object) {
			return providers.RenderedPayload{}, errors.New("Feishu card must be a complete JSON object")
		}
		payload = map[string]any{"msg_type": "interactive", "card": object}
	default:
		return providers.RenderedPayload{}, errors.New("Feishu message type is invalid")
	}
	if raw, _ := json.Marshal(payload); len(raw) > MaxUnsignedRequestBytes {
		return providers.RenderedPayload{}, errors.New("PAYLOAD_TOO_LARGE: Feishu structured request exceeds safe signed limit")
	}
	return providers.RenderedPayload{Value: payload}, nil
}
func (p Provider) Send(ctx context.Context, value any, payload providers.RenderedPayload) providers.SendResult {
	config, ok := value.(map[string]any)
	body, bodyOK := payload.Value.(map[string]any)
	if !ok || !bodyOK || !validPayload(body) {
		return failure("PAYLOAD_INVALID", 0, false)
	}
	if raw, err := json.Marshal(body); err != nil || len(raw) > MaxRequestBytes {
		return failure("PAYLOAD_TOO_LARGE", 0, false)
	}
	target, err := url.Parse(text(config, "webhook_url"))
	if err != nil {
		return failure("TARGET_NOT_ALLOWED", 0, false)
	}
	secret, signature := text(config, "sign_secret"), ""
	if secret != "" {
		timestamp := strconv.FormatInt(p.now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(timestamp+"\n"+secret))
		_, _ = mac.Write(nil)
		signature = base64.StdEncoding.EncodeToString(mac.Sum(nil))
		body = clone(body)
		body["timestamp"], body["sign"] = timestamp, signature
	}
	if raw, err := json.Marshal(body); err != nil || len(raw) > MaxRequestBytes {
		return failure("PAYLOAD_TOO_LARGE", 0, false)
	}
	response, early := robotutil.PostJSON(ctx, target, body, p.policy, p.transport, 15*time.Second, text(config, "webhook_url"), secret, signature)
	if early != nil {
		return *early
	}
	var envelope struct {
		Code          *int   `json:"code"`
		StatusCode    *int   `json:"StatusCode"`
		Msg           string `json:"msg"`
		StatusMessage string `json:"StatusMessage"`
	}
	if response.Status/100 != 2 {
		businessCode, parsed := feishuBusinessCode(response.Body, &envelope)
		if parsed && response.Status != http.StatusUnauthorized && response.Status != http.StatusForbidden && (businessCode == 11232 || businessCode == 11233 || businessCode == 99991400) {
			result := failure("RATE_LIMITED", response.Status, true)
			result.ResponseExcerpt = response.Excerpt
			result.RetryAfter = retryAfter(response.Header, p.now())
			return result
		}
		result := failure(robotutil.HTTPCode(response.Status), response.Status, robotutil.RetryableHTTP(response.Status))
		result.ResponseExcerpt = response.Excerpt
		if response.Status == 429 {
			result.RetryAfter = retryAfter(response.Header, p.now())
		}
		return result
	}
	if response.Oversized {
		return providers.SendResult{HTTPStatus: response.Status, ProviderCode: "RESPONSE_TOO_LARGE", ResponseExcerpt: response.Excerpt, Err: errors.New("Feishu response exceeds 64 KiB")}
	}
	businessCode, parsed := feishuBusinessCode(response.Body, &envelope)
	if !parsed {
		return providers.SendResult{Retryable: true, HTTPStatus: response.Status, ProviderCode: "MALFORMED_RESPONSE", ResponseExcerpt: response.Excerpt, Err: errors.New("Feishu response omitted or malformed its business status")}
	}
	if businessCode == 0 {
		return providers.SendResult{Success: true, HTTPStatus: response.Status, ProviderCode: "OK", ResponseExcerpt: response.Excerpt}
	}
	retryable := businessCode == 11232 || businessCode == 11233 || businessCode == 99991400
	code := "FEISHU_API_ERROR"
	if retryable {
		code = "RATE_LIMITED"
	}
	result := failure(code, response.Status, retryable)
	result.ResponseExcerpt = response.Excerpt
	if retryable {
		result.RetryAfter = retryAfter(response.Header, p.now())
	}
	return result
}
func jsonObject(raw string) (map[string]any, error) {
	var value map[string]any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	err := decoder.Decode(&value)
	var trailing any
	if err != nil || value == nil || decoder.Decode(&trailing) != io.EOF {
		return nil, errors.New("invalid object")
	}
	return value, nil
}
func fitText(value string, initialRequestBytes, limit int) string {
	encoded, _ := json.Marshal(value)
	fixedBytes := initialRequestBytes - len(encoded)
	low, high, best := 0, min(len(value), limit), ""
	for low <= high {
		middle := low + (high-low)/2
		candidate := robotutil.TruncateUTF8(value, middle)
		raw, _ := json.Marshal(candidate)
		if fixedBytes+len(raw) <= limit {
			best = candidate
			low = middle + 1
		} else {
			high = middle - 1
		}
	}
	return best
}
func feishuBusinessCode(raw []byte, envelope *struct {
	Code          *int   `json:"code"`
	StatusCode    *int   `json:"StatusCode"`
	Msg           string `json:"msg"`
	StatusMessage string `json:"StatusMessage"`
}) (int, bool) {
	if json.Unmarshal(raw, envelope) != nil {
		return 0, false
	}
	if envelope.Code != nil {
		return *envelope.Code, true
	}
	if envelope.StatusCode != nil {
		return *envelope.StatusCode, true
	}
	return 0, false
}
func retryAfter(header http.Header, now time.Time) time.Duration {
	if value := header.Get("x-ogw-ratelimit-reset"); value != "" {
		if seconds, err := strconv.ParseInt(value, 10, 64); err == nil && seconds > 0 {
			return min(time.Duration(seconds)*time.Second, outbound.MaxRetryAfter)
		}
	}
	return outbound.ParseRetryAfter(header.Get("Retry-After"), now)
}
func clone(value map[string]any) map[string]any {
	result := make(map[string]any, len(value)+2)
	for key, item := range value {
		result[key] = item
	}
	return result
}
func validPayload(body map[string]any) bool {
	switch body["msg_type"] {
	case "text":
		content, ok := body["content"].(map[string]any)
		text, _ := content["text"].(string)
		return ok && text != ""
	case "post":
		content, ok := body["content"].(map[string]any)
		post, postOK := content["post"].(map[string]any)
		if !ok || !postOK || len(post) == 0 {
			return false
		}
		for _, localePost := range post {
			object, objectOK := localePost.(map[string]any)
			if !objectOK || !validPost(object) {
				return false
			}
		}
		return true
	case "interactive":
		card, ok := body["card"].(map[string]any)
		return ok && validCard(card)
	default:
		return false
	}
}
func validPost(object map[string]any) bool {
	paragraphs, ok := object["content"].([]any)
	if !ok || len(paragraphs) == 0 {
		return false
	}
	for _, paragraph := range paragraphs {
		nodes, nodeOK := paragraph.([]any)
		if !nodeOK || len(nodes) == 0 {
			return false
		}
	}
	return true
}
func validCard(object map[string]any) bool {
	if elements, ok := object["elements"].([]any); ok && len(elements) > 0 {
		return true
	}
	if body, ok := object["body"].(map[string]any); ok {
		if elements, elementsOK := body["elements"].([]any); elementsOK && len(elements) > 0 {
			return true
		}
	}
	if object["type"] == "template" {
		data, ok := object["data"].(map[string]any)
		templateID, _ := data["template_id"].(string)
		return ok && templateID != ""
	}
	return false
}
func text(values map[string]any, key string) string { value, _ := values[key].(string); return value }
func failure(code string, status int, retryable bool) providers.SendResult {
	return providers.SendResult{HTTPStatus: status, Retryable: retryable, ProviderCode: code, Err: errors.New("Feishu robot rejected the request")}
}
