// Package telegram implements Telegram Bot API message delivery.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/providers/outbound"
)

const MaxMessageRunes = 4096

var urlPattern = regexp.MustCompile(`https?://[^\s<>]+`)

type Provider struct {
	definition providers.ProviderDefinition
	policy     outbound.Policy
	transport  http.RoundTripper
	baseURL    string
	now        func() time.Time
}

type Options struct {
	Policy  outbound.Policy
	BaseURL string
	Now     func() time.Time
}

func New(definition providers.ProviderDefinition, options Options) Provider {
	if options.Now == nil {
		options.Now = time.Now
	}
	return Provider{definition: definition, policy: options.Policy, transport: options.Policy.Transport(), baseURL: options.BaseURL, now: options.Now}
}

func (p Provider) Type() string                             { return "telegram" }
func (p Provider) Definition() providers.ProviderDefinition { return p.definition }

func (p Provider) DecodeConfig(publicJSON []byte, secrets map[string]string) (any, error) {
	config := map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(publicJSON))
	decoder.UseNumber()
	if err := decoder.Decode(&config); err != nil {
		return nil, errors.New("Telegram configuration is invalid")
	}
	if token := secrets["bot_token"]; token != "" {
		config["bot_token"] = token
	}
	for key := range secrets {
		if key != "bot_token" {
			return nil, errors.New("Telegram configuration contains an unknown secret")
		}
	}
	return config, nil
}

func (p Provider) ValidateConfig(_ context.Context, value any) error {
	config, ok := value.(map[string]any)
	if !ok {
		return errors.New("Telegram configuration must be an object")
	}
	if err := providers.ValidateConfig(p.definition.Form, config); err != nil {
		return err
	}
	base, err := url.Parse(p.apiBase(config))
	if err != nil || base.User != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Hostname() == "" {
		return errors.New("Telegram API base URL is invalid")
	}
	return nil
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
		return providers.RenderedPayload{}, errors.New("Telegram render requires template output")
	}
	parseMode := text(input.Config, "parse_mode")
	if input.Config == nil {
		switch output.Format {
		case "html":
			parseMode = "HTML"
		case "markdown_v2":
			parseMode = "MarkdownV2"
		}
	}
	message := output.Body
	if utf8.RuneCountInString(message) > MaxMessageRunes {
		if text(input.Config, "oversize_policy") == "reject" {
			return providers.RenderedPayload{}, errors.New("PAYLOAD_TOO_LARGE: Telegram message exceeds 4096 characters")
		}
		message = truncate(message, MaxMessageRunes)
	}
	return providers.RenderedPayload{Value: map[string]any{"text": message, "parse_mode": parseMode}}, nil
}

func truncate(message string, limit int) string {
	marker := "\n[content truncated]"
	markerRunes := []rune(marker)
	content := []rune(message)
	keep := limit - len(markerRunes)
	if keep < 0 {
		keep = 0
	}
	result := string(content[:keep])
	if match := urlPattern.FindString(message); match != "" && !strings.Contains(result, match) {
		urlRunes := []rune("\n" + match)
		keep = limit - len(markerRunes) - len(urlRunes)
		if keep >= 0 {
			result = string(content[:keep]) + string(urlRunes)
		}
	}
	return result + marker
}

func (p Provider) Send(ctx context.Context, value any, payload providers.RenderedPayload) providers.SendResult {
	config, ok := value.(map[string]any)
	if !ok {
		return result("INVALID_CONFIG", 0, false, errors.New("Telegram configuration is invalid"))
	}
	message, ok := payload.Value.(map[string]any)
	if !ok {
		return result("PAYLOAD_INVALID", 0, false, errors.New("Telegram payload is invalid"))
	}
	messageText, _ := message["text"].(string)
	if messageText == "" || utf8.RuneCountInString(messageText) > MaxMessageRunes {
		return result("PAYLOAD_TOO_LARGE", 0, false, errors.New("Telegram payload is invalid or too large"))
	}
	base, err := url.Parse(p.apiBase(config))
	if err != nil || p.policy.ValidateURL(ctx, base) != nil {
		return result("TARGET_NOT_ALLOWED", 0, false, errors.New("Telegram API target is not allowed"))
	}
	token := text(config, "bot_token")
	requestURL := *base
	escapedToken := url.PathEscape(token)
	requestURL.Path = strings.TrimSuffix(base.Path, "/") + "/bot" + token + "/sendMessage"
	requestURL.RawPath = strings.TrimSuffix(base.EscapedPath(), "/") + "/bot" + escapedToken + "/sendMessage"
	body := map[string]any{
		"chat_id":              text(config, "chat_id"),
		"text":                 messageText,
		"disable_notification": boolean(config, "disable_notification"),
		"protect_content":      boolean(config, "protect_content"),
	}
	if mode, _ := message["parse_mode"].(string); mode != "" {
		body["parse_mode"] = mode
	}
	if thread := positiveInt(config["message_thread_id"]); thread > 0 {
		body["message_thread_id"] = thread
	}
	rawRequest, _ := json.Marshal(body)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL.String(), bytes.NewReader(rawRequest))
	if err != nil {
		return result("REQUEST_INVALID", 0, false, errors.New("Telegram request is invalid"))
	}
	request.Header.Set("Content-Type", "application/json")
	client := outbound.NewClientWithTransport(p.transport, p.policy, false, map[string]bool{}, 15*time.Second)
	response, err := client.Do(request)
	if err != nil {
		code, safeErr := outbound.SafeNetworkError(ctx, err)
		return result(code, 0, true, safeErr)
	}
	defer response.Body.Close()
	raw, oversized, readErr := outbound.ReadLimited(response.Body)
	excerpt := outbound.RedactExcerpt(raw, token, url.PathEscape(token))
	if readErr != nil {
		return providers.SendResult{Retryable: true, HTTPStatus: response.StatusCode, ProviderCode: "RESPONSE_READ_FAILED", ResponseExcerpt: excerpt, Err: errors.New("Telegram response could not be read")}
	}
	if oversized {
		return providers.SendResult{Retryable: response.StatusCode >= 500, HTTPStatus: response.StatusCode, ProviderCode: "RESPONSE_TOO_LARGE", ResponseExcerpt: excerpt, Err: errors.New("Telegram response exceeds 64 KiB")}
	}
	var envelope struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		ErrorCode   int    `json:"error_code"`
		Result      struct {
			MessageID json.Number `json:"message_id"`
		} `json:"result"`
		Parameters struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&envelope) != nil {
		return providers.SendResult{Retryable: response.StatusCode >= 500 || response.StatusCode == http.StatusOK, HTTPStatus: response.StatusCode, ProviderCode: "MALFORMED_RESPONSE", ResponseExcerpt: excerpt, Err: errors.New("Telegram returned malformed JSON")}
	}
	if response.StatusCode == http.StatusOK && envelope.OK {
		return providers.SendResult{Success: true, HTTPStatus: response.StatusCode, ProviderCode: "OK", ProviderMessageID: envelope.Result.MessageID.String(), ResponseExcerpt: excerpt}
	}
	status := response.StatusCode
	if envelope.ErrorCode != 0 {
		status = envelope.ErrorCode
	}
	retryable := status == 408 || status == 425 || status == 429 || status >= 500
	code := telegramCode(status)
	sendResult := providers.SendResult{Retryable: retryable, HTTPStatus: status, ProviderCode: code, ResponseExcerpt: outbound.RedactExcerpt([]byte(envelope.Description), token), Err: errors.New("Telegram API rejected the request")}
	if status == 429 {
		if envelope.Parameters.RetryAfter > 0 {
			sendResult.RetryAfter = min(time.Duration(envelope.Parameters.RetryAfter)*time.Second, outbound.MaxRetryAfter)
		} else {
			sendResult.RetryAfter = outbound.ParseRetryAfter(response.Header.Get("Retry-After"), p.now())
		}
	}
	return sendResult
}

func (p Provider) apiBase(config map[string]any) string {
	if p.baseURL != "" {
		return p.baseURL
	}
	return text(config, "api_base_url")
}
func telegramCode(status int) string {
	switch status {
	case 401:
		return "UNAUTHORIZED"
	case 403:
		return "FORBIDDEN"
	case 429:
		return "RATE_LIMITED"
	default:
		if status >= 500 {
			return "TELEGRAM_SERVER_ERROR"
		}
		return "TELEGRAM_API_ERROR"
	}
}
func text(values map[string]any, key string) string  { value, _ := values[key].(string); return value }
func boolean(values map[string]any, key string) bool { value, _ := values[key].(bool); return value }
func positiveInt(value any) int {
	switch number := value.(type) {
	case float64:
		return int(number)
	case json.Number:
		value, _ := number.Int64()
		return int(value)
	case int:
		return number
	}
	return 0
}
func result(code string, status int, retryable bool, err error) providers.SendResult {
	return providers.SendResult{ProviderCode: code, HTTPStatus: status, Retryable: retryable, Err: err}
}
