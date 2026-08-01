// Package dingtalk implements DingTalk custom robot delivery.
package dingtalk

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/providers/outbound"
	"github.com/yourname/notifyrelay/internal/providers/robotutil"
)

const MaxContentBytes = 20_000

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

func (p Provider) Type() string                             { return "dingtalk_robot" }
func (p Provider) Definition() providers.ProviderDefinition { return p.definition }
func (p Provider) DecodeConfig(raw []byte, secrets map[string]string) (any, error) {
	return robotutil.DecodeConfig(raw, secrets, "webhook_url", "sign_secret")
}
func (p Provider) ValidateConfig(_ context.Context, value any) error {
	config, ok := value.(map[string]any)
	if !ok {
		return errors.New("DingTalk configuration must be an object")
	}
	if err := providers.ValidateConfig(p.definition.Form, config); err != nil {
		return err
	}
	if len(stringsValue(config["at_mobiles"])) > 50 || len(stringsValue(config["at_user_ids"])) > 50 {
		return errors.New("DingTalk mention list exceeds 50 entries")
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
		return providers.RenderedPayload{}, errors.New("DingTalk render requires template output")
	}
	messageType := text(input.Config, "message_type")
	if messageType == "" {
		messageType = map[bool]string{true: "markdown", false: "text"}[output.Format == "markdown"]
	}
	body := output.Body
	if len(body) > MaxContentBytes {
		if text(input.Config, "oversize_policy") == "reject" {
			return providers.RenderedPayload{}, errors.New("PAYLOAD_TOO_LARGE: DingTalk content exceeds 20000 bytes")
		}
		body = robotutil.TruncateUTF8(body, MaxContentBytes)
	}
	payload := map[string]any{"msgtype": messageType, "at": map[string]any{"atMobiles": stringsValue(input.Config["at_mobiles"]), "atUserIds": stringsValue(input.Config["at_user_ids"]), "isAtAll": boolean(input.Config, "at_all")}}
	if messageType == "markdown" {
		title := output.Title
		if title == "" {
			title = "NotifyRelay"
		}
		payload["markdown"] = map[string]any{"title": title, "text": body}
	} else {
		payload["text"] = map[string]any{"content": body}
	}
	return providers.RenderedPayload{Value: payload}, nil
}
func (p Provider) Send(ctx context.Context, value any, payload providers.RenderedPayload) providers.SendResult {
	config, ok := value.(map[string]any)
	body, bodyOK := payload.Value.(map[string]any)
	if !ok || !bodyOK || !validPayload(body) {
		return failure("PAYLOAD_INVALID", 0, false)
	}
	target, err := url.Parse(text(config, "webhook_url"))
	if err != nil {
		return failure("TARGET_NOT_ALLOWED", 0, false)
	}
	secret := text(config, "sign_secret")
	signature := ""
	if secret != "" {
		timestamp := strconv.FormatInt(p.now().UnixMilli(), 10)
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = mac.Write([]byte(timestamp + "\n" + secret))
		signature = base64.StdEncoding.EncodeToString(mac.Sum(nil))
		query := target.Query()
		query.Set("timestamp", timestamp)
		query.Set("sign", signature)
		target.RawQuery = query.Encode()
	}
	response, early := robotutil.PostJSON(ctx, target, body, p.policy, p.transport, 15*time.Second, text(config, "webhook_url"), secret, signature)
	if early != nil {
		return *early
	}
	if response.Oversized {
		return providers.SendResult{Retryable: response.Status >= 500, HTTPStatus: response.Status, ProviderCode: "RESPONSE_TOO_LARGE", ResponseExcerpt: response.Excerpt, Err: errors.New("DingTalk response exceeds 64 KiB")}
	}
	var envelope struct {
		ErrCode *int   `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if json.Unmarshal(response.Body, &envelope) != nil || envelope.ErrCode == nil {
		return providers.SendResult{Retryable: response.Status >= 500 || response.Status/100 == 2, HTTPStatus: response.Status, ProviderCode: "MALFORMED_RESPONSE", ResponseExcerpt: response.Excerpt, Err: errors.New("DingTalk returned malformed JSON")}
	}
	if response.Status/100 == 2 && *envelope.ErrCode == 0 {
		return providers.SendResult{Success: true, HTTPStatus: response.Status, ProviderCode: "OK", ResponseExcerpt: response.Excerpt}
	}
	if response.Status/100 != 2 {
		if response.Status != http.StatusUnauthorized && response.Status != http.StatusForbidden && (*envelope.ErrCode == -1 || *envelope.ErrCode == 410100) {
			result := failure(map[bool]string{true: "RATE_LIMITED", false: "DINGTALK_API_ERROR"}[*envelope.ErrCode == 410100], response.Status, true)
			result.ResponseExcerpt = response.Excerpt
			if *envelope.ErrCode == 410100 {
				result.RetryAfter = 10 * time.Minute
			}
			return result
		}
		result := failure(robotutil.HTTPCode(response.Status), response.Status, robotutil.RetryableHTTP(response.Status))
		result.ResponseExcerpt = response.Excerpt
		if response.Status == 429 {
			result.RetryAfter = outbound.ParseRetryAfter(response.Header.Get("Retry-After"), p.now())
		}
		return result
	}
	retryable := *envelope.ErrCode == -1 || *envelope.ErrCode == 410100
	code := "DINGTALK_API_ERROR"
	if *envelope.ErrCode == 410100 {
		code = "RATE_LIMITED"
	}
	result := failure(code, response.Status, retryable)
	result.ResponseExcerpt = response.Excerpt
	if *envelope.ErrCode == 410100 {
		result.RetryAfter = 10 * time.Minute
	}
	return result
}

func text(values map[string]any, key string) string  { value, _ := values[key].(string); return value }
func boolean(values map[string]any, key string) bool { value, _ := values[key].(bool); return value }
func stringsValue(value any) []string {
	if values, ok := value.([]string); ok {
		return values
	}
	result := []string{}
	if values, ok := value.([]any); ok {
		for _, item := range values {
			if text, ok := item.(string); ok {
				result = append(result, text)
			}
		}
	}
	return result
}
func validPayload(body map[string]any) bool {
	messageType, _ := body["msgtype"].(string)
	section, ok := body[messageType].(map[string]any)
	if !ok || (messageType != "text" && messageType != "markdown") {
		return false
	}
	key := "content"
	if messageType == "markdown" {
		key = "text"
		if title, _ := section["title"].(string); title == "" {
			return false
		}
	}
	content, _ := section[key].(string)
	return content != "" && len(content) <= MaxContentBytes
}
func failure(code string, status int, retryable bool) providers.SendResult {
	return providers.SendResult{HTTPStatus: status, Retryable: retryable, ProviderCode: code, Err: errors.New("DingTalk robot rejected the request")}
}
