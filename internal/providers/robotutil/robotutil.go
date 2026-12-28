// Package robotutil contains shared safety helpers for webhook robot providers.
package robotutil

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/outbound"
)

var urlPattern = regexp.MustCompile(`https?://[^\s<>]+`)

type Response struct {
	Status    int
	Header    http.Header
	Body      []byte
	Excerpt   string
	Oversized bool
}

func DecodeConfig(publicJSON []byte, secrets map[string]string, allowedSecrets ...string) (map[string]any, error) {
	config := map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(publicJSON))
	decoder.UseNumber()
	if err := decoder.Decode(&config); err != nil || config == nil {
		return nil, errors.New("robot configuration is invalid")
	}
	allowed := map[string]bool{}
	for _, key := range allowedSecrets {
		allowed[key] = true
	}
	for key, value := range secrets {
		if !allowed[key] {
			return nil, errors.New("robot configuration contains an unknown secret")
		}
		config[key] = value
	}
	return config, nil
}

func ValidateWebhook(raw string) error {
	target, err := url.Parse(raw)
	if err != nil || target.User != nil || target.Hostname() == "" || (target.Scheme != "http" && target.Scheme != "https") {
		return errors.New("robot webhook URL is invalid")
	}
	return nil
}

func PostJSON(ctx context.Context, target *url.URL, body any, policy outbound.Policy, transport http.RoundTripper, timeout time.Duration, secrets ...string) (Response, *providers.SendResult) {
	if target == nil || policy.ValidateURL(ctx, target) != nil {
		result := providers.SendResult{ProviderCode: "TARGET_NOT_ALLOWED", Err: errors.New("robot webhook target is not allowed")}
		return Response{}, &result
	}
	rawRequest, err := json.Marshal(body)
	if err != nil {
		result := providers.SendResult{ProviderCode: "PAYLOAD_INVALID", Err: errors.New("robot payload is invalid")}
		return Response{}, &result
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(rawRequest))
	if err != nil {
		result := providers.SendResult{ProviderCode: "REQUEST_INVALID", Err: errors.New("robot request is invalid")}
		return Response{}, &result
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	client := outbound.NewClientWithTransport(transport, policy, false, map[string]bool{}, timeout)
	response, err := client.Do(request)
	if err != nil {
		code, safeErr := outbound.SafeNetworkError(ctx, err)
		result := providers.SendResult{Retryable: true, ProviderCode: code, Err: safeErr}
		return Response{}, &result
	}
	defer response.Body.Close()
	raw, oversized, readErr := outbound.ReadLimited(response.Body)
	secrets = append(secrets, target.String(), target.Scheme+"://"+target.Host)
	for _, values := range target.Query() {
		secrets = append(secrets, values...)
	}
	excerpt := outbound.RedactExcerpt(raw, secrets...)
	if readErr != nil {
		result := providers.SendResult{Retryable: true, HTTPStatus: response.StatusCode, ProviderCode: "RESPONSE_READ_FAILED", ResponseExcerpt: excerpt, Err: errors.New("robot response could not be read")}
		return Response{}, &result
	}
	return Response{Status: response.StatusCode, Header: response.Header, Body: raw, Excerpt: excerpt, Oversized: oversized}, nil
}

func TruncateUTF8(message string, limit int) string {
	if len(message) <= limit {
		return message
	}
	marker := "\n[content truncated]"
	if limit <= len(marker) {
		return utf8Prefix(marker, max(limit, 0))
	}
	keep := limit - len(marker)
	result := utf8Prefix(message, keep)
	if match := urlPattern.FindString(message); match != "" && !strings.Contains(result, match) {
		urlSuffix := "\n" + match
		if len(urlSuffix)+len(marker) <= limit {
			result = utf8Prefix(message, limit-len(urlSuffix)-len(marker)) + urlSuffix
		}
	}
	return result + marker
}

func utf8Prefix(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit]
}

func RetryableHTTP(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooEarly || status == http.StatusTooManyRequests || status >= 500
}

func HTTPCode(status int) string {
	switch {
	case status == http.StatusTooManyRequests:
		return "RATE_LIMITED"
	case status == http.StatusUnauthorized:
		return "UNAUTHORIZED"
	case status == http.StatusForbidden:
		return "FORBIDDEN"
	case status >= 500:
		return "HTTP_SERVER_ERROR"
	default:
		return "HTTP_CLIENT_ERROR"
	}
}
