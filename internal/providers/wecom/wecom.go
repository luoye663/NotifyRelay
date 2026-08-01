// Package wecom implements WeCom group robot delivery.
package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/providers/outbound"
	"github.com/yourname/notifyrelay/internal/providers/robotutil"
)

const TextMaxBytes, MarkdownMaxBytes = 2048, 4096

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
	return Provider{definition, options.Policy, options.Policy.Transport(), options.Now}
}
func (p Provider) Type() string                             { return "wecom_robot" }
func (p Provider) Definition() providers.ProviderDefinition { return p.definition }
func (p Provider) DecodeConfig(raw []byte, secrets map[string]string) (any, error) {
	return robotutil.DecodeConfig(raw, secrets, "webhook_url")
}
func (p Provider) ValidateConfig(_ context.Context, value any) error {
	config, ok := value.(map[string]any)
	if !ok {
		return errors.New("WeCom configuration must be an object")
	}
	if err := providers.ValidateConfig(p.definition.Form, config); err != nil {
		return err
	}
	for _, mobile := range stringsValue(config["mentioned_mobile_list"]) {
		if mobile != "@all" && !validMobile(mobile) {
			return errors.New("WeCom mentioned mobile is invalid")
		}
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
		return providers.RenderedPayload{}, errors.New("WeCom render requires template output")
	}
	messageType := text(input.Config, "message_type")
	if messageType == "" {
		messageType = output.Format
		if messageType != "markdown_v2" && messageType != "markdown" {
			messageType = "text"
		}
	}
	limit := MarkdownMaxBytes
	if messageType == "text" {
		limit = TextMaxBytes
	}
	content := output.Body
	if len(content) > limit {
		if text(input.Config, "oversize_policy") == "reject" {
			return providers.RenderedPayload{}, errors.New("PAYLOAD_TOO_LARGE: WeCom content exceeds platform limit")
		}
		content = robotutil.TruncateUTF8(content, limit)
	}
	message := map[string]any{"content": content}
	if messageType == "text" {
		message["mentioned_list"] = stringsValue(input.Config["mentioned_list"])
		message["mentioned_mobile_list"] = stringsValue(input.Config["mentioned_mobile_list"])
	}
	return providers.RenderedPayload{Value: map[string]any{"msgtype": messageType, messageType: message}}, nil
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
	response, early := robotutil.PostJSON(ctx, target, body, p.policy, p.transport, 15*time.Second, text(config, "webhook_url"))
	if early != nil {
		return *early
	}
	if response.Oversized {
		return providers.SendResult{Retryable: response.Status >= 500, HTTPStatus: response.Status, ProviderCode: "RESPONSE_TOO_LARGE", ResponseExcerpt: response.Excerpt, Err: errors.New("WeCom response exceeds 64 KiB")}
	}
	var envelope struct {
		ErrCode *int   `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if json.Unmarshal(response.Body, &envelope) != nil || envelope.ErrCode == nil {
		return providers.SendResult{Retryable: response.Status >= 500 || response.Status/100 == 2, HTTPStatus: response.Status, ProviderCode: "MALFORMED_RESPONSE", ResponseExcerpt: response.Excerpt, Err: errors.New("WeCom returned malformed JSON")}
	}
	if response.Status/100 == 2 && *envelope.ErrCode == 0 {
		return providers.SendResult{Success: true, HTTPStatus: response.Status, ProviderCode: "OK", ResponseExcerpt: response.Excerpt}
	}
	if response.Status/100 != 2 {
		if response.Status != http.StatusUnauthorized && response.Status != http.StatusForbidden && (*envelope.ErrCode == -1 || *envelope.ErrCode == 45009) {
			code := "WECOM_API_ERROR"
			if *envelope.ErrCode == 45009 {
				code = "RATE_LIMITED"
			}
			result := failure(code, response.Status, true)
			result.ResponseExcerpt = response.Excerpt
			if response.Status == http.StatusTooManyRequests {
				result.RetryAfter = outbound.ParseRetryAfter(response.Header.Get("Retry-After"), p.now())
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
	retryable := *envelope.ErrCode == -1 || *envelope.ErrCode == 45009
	code := "WECOM_API_ERROR"
	if *envelope.ErrCode == 45009 {
		code = "RATE_LIMITED"
	}
	result := failure(code, response.Status, retryable)
	result.ResponseExcerpt = response.Excerpt
	return result
}
func text(values map[string]any, key string) string { value, _ := values[key].(string); return value }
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
func validMobile(value string) bool {
	if len(value) < 5 || len(value) > 20 {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}
func validPayload(body map[string]any) bool {
	messageType, _ := body["msgtype"].(string)
	section, ok := body[messageType].(map[string]any)
	if !ok {
		return false
	}
	content, _ := section["content"].(string)
	limit := MarkdownMaxBytes
	if messageType == "text" {
		limit = TextMaxBytes
	} else if messageType != "markdown" && messageType != "markdown_v2" {
		return false
	}
	return content != "" && len(content) <= limit
}
func failure(code string, status int, retryable bool) providers.SendResult {
	return providers.SendResult{HTTPStatus: status, Retryable: retryable, ProviderCode: code, Err: errors.New("WeCom robot rejected the request")}
}
