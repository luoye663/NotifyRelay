// Package genericwebhook implements the configurable HTTP webhook provider.
package genericwebhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
)

const MaxBodyBytes = 256 << 10

var simplePath = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*){0,7}$`)

type bodyCache struct {
	mu        sync.RWMutex
	templates map[string]*template.Template
}

type Provider struct {
	bodies     *bodyCache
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
	return Provider{
		bodies:     &bodyCache{templates: make(map[string]*template.Template)},
		definition: definition, policy: options.Policy, transport: options.Policy.Transport(), now: options.Now,
	}
}

func (p Provider) Type() string                             { return "generic_webhook" }
func (p Provider) Definition() providers.ProviderDefinition { return p.definition }

func (p Provider) DecodeConfig(publicJSON []byte, secrets map[string]string) (any, error) {
	config := map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(publicJSON))
	decoder.UseNumber()
	if err := decoder.Decode(&config); err != nil {
		return nil, errors.New("generic webhook configuration is invalid")
	}
	for key, value := range secrets {
		if key != "url" && key != "headers" && key != "bearer_token" && key != "basic_password" && key != "auth_header_value" && key != "signature_secret" {
			return nil, errors.New("generic webhook configuration contains an unknown secret")
		}
		if key == "headers" {
			var headers map[string]any
			if json.Unmarshal([]byte(value), &headers) != nil {
				return nil, errors.New("generic webhook headers are invalid")
			}
			config[key] = headers
		} else {
			config[key] = value
		}
	}
	return config, nil
}

func (p Provider) ValidateConfig(_ context.Context, value any) error {
	config, ok := value.(map[string]any)
	if !ok {
		return errors.New("generic webhook configuration must be an object")
	}
	if err := providers.ValidateConfig(p.definition.Form, config); err != nil {
		return err
	}
	method := text(config, "method")
	if method != http.MethodPost && method != http.MethodPut && method != http.MethodPatch {
		return errors.New("generic webhook method is not allowed")
	}
	parsed, err := url.Parse(text(config, "url"))
	if err != nil || outbound.ValidateURLSyntax(parsed) != nil {
		return errors.New("generic webhook URL is invalid")
	}
	if err := validateHeaders(config); err != nil {
		return err
	}
	if _, err := parseStatuses(text(config, "success_statuses")); err != nil {
		return err
	}
	path := text(config, "success_json_path")
	if path != "" && !simplePath.MatchString(path) {
		return errors.New("generic webhook success JSON path is invalid")
	}
	if source := text(config, "body_template"); source != "" {
		if _, err := parseBodyTemplate(source); err != nil {
			return errors.New("generic webhook body template is invalid")
		}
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
	if !ok || output.Format != "json" {
		return providers.RenderedPayload{}, errors.New("generic webhook render requires JSON template output")
	}
	body := output.Body
	if input.Config == nil {
		var preview any
		decoder := json.NewDecoder(strings.NewReader(body))
		decoder.UseNumber()
		if err := decoder.Decode(&preview); err != nil {
			return providers.RenderedPayload{}, errors.New("generic webhook rendered body is invalid JSON")
		}
		return providers.RenderedPayload{Value: preview}, nil
	}
	// 默认模板原样传递已渲染的正文，省去二次解析和复制。
	if source := text(input.Config, "body_template"); source != "" && source != "{{ .Body }}" {
		tmpl, err := p.bodyTemplate(source)
		if err != nil {
			return providers.RenderedPayload{}, errors.New("generic webhook body template is invalid")
		}
		var buffer limitedBody
		if err := tmpl.Execute(&buffer, output); err != nil {
			if errors.Is(err, errBodySize) {
				return providers.RenderedPayload{}, errBodySize
			}
			return providers.RenderedPayload{}, errors.New("generic webhook body template execution failed")
		}
		body = buffer.builder.String()
	}
	if len(body) > MaxBodyBytes {
		return providers.RenderedPayload{}, errBodySize
	}
	return providers.RenderedPayload{Value: map[string]any{"body": body}}, nil
}

var errBodySize = errors.New("generic webhook body exceeds 256 KiB")

// 模板可能重复展开正文，写入时即检查总量，避免在返回错误前生成整个结果。
type limitedBody struct{ builder strings.Builder }

func (b *limitedBody) Write(data []byte) (int, error) {
	if len(data) > MaxBodyBytes-b.builder.Len() {
		return 0, errBodySize
	}
	return b.builder.Write(data)
}

func (p Provider) bodyTemplate(source string) (*template.Template, error) {
	if p.bodies == nil || len(source) > 16<<10 {
		return parseBodyTemplate(source)
	}
	// 缓存仅以公开模板原文为键。已解析的模板只读，渲染输入和输出各自独立。
	c := p.bodies
	c.mu.RLock()
	t := c.templates[source]
	c.mu.RUnlock()
	if t != nil {
		return t, nil
	}
	t, err := parseBodyTemplate(source)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if len(c.templates) >= 32 {
		for key := range c.templates {
			delete(c.templates, key)
			break
		}
	}
	c.templates[source] = t
	c.mu.Unlock()
	return t, nil
}

func parseBodyTemplate(source string) (*template.Template, error) {
	return template.New("webhook-body").Option("missingkey=error").Funcs(template.FuncMap{
		"json": func(value any) (string, error) { raw, err := json.Marshal(value); return string(raw), err },
	}).Parse(source)
}

func (p Provider) Send(ctx context.Context, value any, payload providers.RenderedPayload) providers.SendResult {
	config, ok := value.(map[string]any)
	if !ok {
		return failure("INVALID_CONFIG", 0, false, errors.New("generic webhook configuration is invalid"))
	}
	body, ok := payloadBody(payload.Value)
	if !ok || len(body) > MaxBodyBytes {
		return failure("PAYLOAD_INVALID", 0, false, errors.New("generic webhook payload is invalid"))
	}
	target, err := url.Parse(text(config, "url"))
	if err != nil || p.policy.ValidateURL(ctx, target) != nil {
		return failure("TARGET_NOT_ALLOWED", 0, false, errors.New("generic webhook target is not allowed"))
	}
	request, err := http.NewRequestWithContext(ctx, text(config, "method"), target.String(), strings.NewReader(body))
	if err != nil {
		return failure("REQUEST_INVALID", 0, false, errors.New("generic webhook request is invalid"))
	}
	request.Header.Set("Content-Type", text(config, "content_type"))
	sensitive, secretValues := map[string]bool{}, []string{text(config, "url")}
	for name, headerValue := range stringMap(config["headers"]) {
		request.Header.Set(name, headerValue)
		sensitive[http.CanonicalHeaderKey(name)] = true
		secretValues = append(secretValues, headerValue)
	}
	switch text(config, "auth_type") {
	case "bearer":
		token := text(config, "bearer_token")
		request.Header.Set("Authorization", "Bearer "+token)
		secretValues = append(secretValues, token)
		sensitive["Authorization"] = true
	case "basic":
		request.SetBasicAuth(text(config, "basic_username"), text(config, "basic_password"))
		secretValues = append(secretValues, text(config, "basic_password"), request.Header.Get("Authorization"))
		sensitive["Authorization"] = true
	case "header":
		name, headerValue := text(config, "auth_header_name"), text(config, "auth_header_value")
		request.Header.Set(name, headerValue)
		sensitive[http.CanonicalHeaderKey(name)] = true
		secretValues = append(secretValues, headerValue)
	}
	if text(config, "signature_type") == "hmac_sha256" {
		timestamp := strconv.FormatInt(p.now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(text(config, "signature_secret")))
		_, _ = mac.Write([]byte(timestamp))
		_, _ = mac.Write([]byte("\n"))
		_, _ = mac.Write([]byte(body))
		signature := hex.EncodeToString(mac.Sum(nil))
		request.Header.Set(text(config, "timestamp_header"), timestamp)
		request.Header.Set(text(config, "signature_header"), signature)
		sensitive[http.CanonicalHeaderKey(text(config, "signature_header"))] = true
		secretValues = append(secretValues, text(config, "signature_secret"), signature)
	}
	timeout := time.Duration(number(config, "timeout_ms")) * time.Millisecond
	client := outbound.NewClientWithTransport(p.transport, p.policy, boolean(config, "follow_redirects"), sensitive, timeout)
	response, err := client.Do(request)
	if err != nil {
		if errors.Is(err, outbound.ErrRedirectLimit) || errors.Is(err, outbound.ErrRedirectTarget) {
			return failure("REDIRECT_REJECTED", 0, false, errors.New("generic webhook redirect was rejected"))
		}
		code, safeErr := outbound.SafeNetworkError(ctx, err)
		return failure(code, 0, true, safeErr)
	}
	defer response.Body.Close()
	raw, oversized, readErr := outbound.ReadLimited(response.Body)
	excerpt := outbound.RedactExcerpt(raw, secretValues...)
	if readErr != nil {
		return providers.SendResult{Retryable: true, HTTPStatus: response.StatusCode, ProviderCode: "RESPONSE_READ_FAILED", ResponseExcerpt: excerpt, Err: errors.New("generic webhook response could not be read")}
	}
	statuses, _ := parseStatuses(text(config, "success_statuses"))
	if statuses[response.StatusCode] {
		if oversized {
			return providers.SendResult{HTTPStatus: response.StatusCode, ProviderCode: "RESPONSE_TOO_LARGE", ResponseExcerpt: excerpt, Err: errors.New("generic webhook response exceeds 64 KiB")}
		}
		if path := text(config, "success_json_path"); path != "" {
			if !jsonCondition(raw, path, text(config, "success_expected_value")) {
				return providers.SendResult{HTTPStatus: response.StatusCode, ProviderCode: "BUSINESS_CONDITION_FAILED", ResponseExcerpt: excerpt, Err: errors.New("generic webhook success condition was not met")}
			}
		}
		return providers.SendResult{Success: true, HTTPStatus: response.StatusCode, ProviderCode: "OK", ResponseExcerpt: excerpt}
	}
	retryable := response.StatusCode == 408 || response.StatusCode == 425 || response.StatusCode == 429 || response.StatusCode >= 500
	result := providers.SendResult{Retryable: retryable, HTTPStatus: response.StatusCode, ProviderCode: statusCode(response.StatusCode), ResponseExcerpt: excerpt, Err: outbound.Errorf(statusCode(response.StatusCode))}
	result.RetryAfter = outbound.ParseRetryAfter(response.Header.Get("Retry-After"), p.now())
	return result
}

func validateHeaders(config map[string]any) error {
	protected := map[string]bool{"host": true, "content-length": true, "connection": true, "keep-alive": true, "proxy-connection": true, "proxy-authenticate": true, "proxy-authorization": true, "te": true, "trailer": true, "transfer-encoding": true, "upgrade": true}
	for name, value := range stringMap(config["headers"]) {
		if outbound.ValidateHeaderName(name) != nil || strings.ContainsAny(value, "\x00\r\n") || protected[strings.ToLower(name)] {
			return errors.New("generic webhook contains a forbidden header")
		}
	}
	for _, key := range []string{"auth_header_name", "signature_header", "timestamp_header"} {
		if name := text(config, key); name != "" && (outbound.ValidateHeaderName(name) != nil || protected[strings.ToLower(name)]) {
			return errors.New("generic webhook contains an invalid controlled header")
		}
	}
	if strings.ContainsAny(text(config, "auth_header_value"), "\x00\r\n") {
		return errors.New("generic webhook contains an invalid controlled header")
	}
	return nil
}

func parseStatuses(expression string) (map[int]bool, error) {
	result := map[int]bool{}
	for _, item := range strings.Split(expression, ",") {
		bounds := strings.Split(item, "-")
		if len(bounds) > 2 {
			return nil, errors.New("generic webhook success statuses are invalid")
		}
		start, err := strconv.Atoi(bounds[0])
		if err != nil {
			return nil, errors.New("generic webhook success statuses are invalid")
		}
		end := start
		if len(bounds) == 2 {
			end, err = strconv.Atoi(bounds[1])
		}
		if err != nil || start < 100 || end > 599 || start > end {
			return nil, errors.New("generic webhook success statuses are invalid")
		}
		for status := start; status <= end; status++ {
			result[status] = true
		}
	}
	return result, nil
}

func jsonCondition(raw []byte, path, expected string) bool {
	var current any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&current) != nil {
		return false
	}
	for _, part := range strings.Split(path, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return false
		}
		current, ok = object[part]
		if !ok {
			return false
		}
	}
	if expected == "" {
		return true
	}
	return fmt.Sprint(current) == expected
}

func payloadBody(value any) (string, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return "", false
	}
	body, ok := object["body"].(string)
	return body, ok
}
func text(values map[string]any, key string) string  { value, _ := values[key].(string); return value }
func boolean(values map[string]any, key string) bool { value, _ := values[key].(bool); return value }
func number(values map[string]any, key string) int {
	switch value := values[key].(type) {
	case float64:
		return int(value)
	case json.Number:
		result, _ := value.Int64()
		return int(result)
	case int:
		return value
	}
	return 0
}
func stringMap(value any) map[string]string {
	result := map[string]string{}
	switch values := value.(type) {
	case map[string]string:
		return values
	case map[string]any:
		for key, item := range values {
			result[key], _ = item.(string)
		}
	}
	return result
}
func failure(code string, status int, retryable bool, err error) providers.SendResult {
	return providers.SendResult{HTTPStatus: status, Retryable: retryable, ProviderCode: code, Err: err}
}
func statusCode(status int) string {
	switch {
	case status == 429:
		return "RATE_LIMITED"
	case status >= 500:
		return "HTTP_SERVER_ERROR"
	case status >= 400:
		return "HTTP_CLIENT_ERROR"
	default:
		return "HTTP_STATUS_REJECTED"
	}
}
