// Package fake provides deterministic delivery outcomes for tests.
package fake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers"
)

type Provider struct{}

func New() Provider           { return Provider{} }
func (Provider) Type() string { return "fake" }
func (Provider) Definition() providers.ProviderDefinition {
	delayMin, delayMax := float64(0), float64(120000)
	delay := providers.FormField{Key: "delay_ms", Label: "Delay (ms)", Type: "number", Default: 0, Validation: providers.FieldValidation{Min: &delayMin, Max: &delayMax}}
	return providers.ProviderDefinition{Category: providers.CategoryGeneral, Type: "fake", DisplayName: "Fake (testing only)", Description: "Test provider with deterministic results and no external connections", SchemaVersion: providers.SchemaVersion, Capabilities: providers.Capabilities{SupportsTitle: true, SupportsHTML: true, SupportsMarkdown: true}, Form: providers.FormSchema{Version: providers.SchemaVersion, Sections: []providers.FormSection{{Key: "behavior", Title: "Test behavior", Fields: []providers.FormField{{Key: "mode", Label: "Result", Type: "select", Required: true, Default: "success", Options: []providers.FormOption{{Label: "Success", Value: "success"}, {Label: "Timeout", Value: "timeout"}, {Label: "HTTP 429", Value: "rate_limited"}, {Label: "HTTP 5xx", Value: "server_error"}, {Label: "Permanent failure", Value: "permanent_failure"}}}, delay}}}}, DefaultRateLimit: providers.RateLimitConfig{RatePerSecond: 100, Burst: 100, MaxConcurrency: 8}, DefaultTimeoutMS: 15000, DefaultMaxAttempts: 3, SupportedFormats: []string{"text", "markdown", "html"}}
}
func (Provider) DecodeConfig(publicJSON []byte, secrets map[string]string) (any, error) {
	if len(secrets) != 0 {
		return nil, errors.New("fake provider has no secret fields")
	}
	config := map[string]any{}
	if err := json.Unmarshal(publicJSON, &config); err != nil {
		return nil, err
	}
	return config, nil
}
func (p Provider) ValidateConfig(_ context.Context, config any) error {
	values, ok := config.(map[string]any)
	if !ok {
		return errors.New("provider config must be an object")
	}
	return providers.ValidateConfig(p.Definition().Form, values)
}
func (p Provider) MigrateConfig(_ context.Context, fromVersion int, publicJSON []byte) ([]byte, int, error) {
	if fromVersion != providers.SchemaVersion {
		return nil, fromVersion, fmt.Errorf("unsupported schema version %d", fromVersion)
	}
	return publicJSON, providers.SchemaVersion, nil
}
func (Provider) Render(_ context.Context, _ providers.RenderInput, compiled providers.CompiledTemplate) (providers.RenderedPayload, error) {
	output, ok := compiled.Value.(providers.TemplateOutput)
	if !ok {
		return providers.RenderedPayload{}, errors.New("fake render requires a compiled template")
	}
	return providers.RenderedPayload{Value: map[string]any{"provider": "fake", "format": output.Format, "subject": output.Subject, "title": output.Title, "body": output.Body, "extra": output.Extra}}, nil
}
func (Provider) Send(ctx context.Context, config any, _ providers.RenderedPayload) providers.SendResult {
	values, ok := config.(map[string]any)
	if !ok {
		return providers.SendResult{ProviderCode: "INVALID_CONFIG", Err: errors.New("fake config must be an object")}
	}
	mode, _ := values["mode"].(string)
	delay, _ := values["delay_ms"].(float64)
	if mode == "timeout" && delay == 0 {
		delay = 120000
	}
	if delay > 0 {
		timer := time.NewTimer(time.Duration(delay) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return providers.SendResult{Retryable: true, ProviderCode: "CONTEXT_DONE", Err: ctx.Err()}
		case <-timer.C:
		}
	}
	select {
	case <-ctx.Done():
		return providers.SendResult{Retryable: true, ProviderCode: "CONTEXT_DONE", Err: ctx.Err()}
	default:
	}
	switch mode {
	case "success":
		return providers.SendResult{Success: true, HTTPStatus: 200, ProviderCode: "OK", ProviderMessageID: "fake-message"}
	case "rate_limited":
		return providers.SendResult{Retryable: true, RetryAfter: 30 * time.Second, HTTPStatus: 429, ProviderCode: "RATE_LIMITED", Err: errors.New("fake rate limit")}
	case "server_error":
		return providers.SendResult{Retryable: true, HTTPStatus: 503, ProviderCode: "SERVER_ERROR", Err: errors.New("fake server error")}
	case "permanent_failure":
		return providers.SendResult{HTTPStatus: 400, ProviderCode: "PERMANENT_FAILURE", Err: errors.New("fake permanent failure")}
	case "timeout":
		return providers.SendResult{Retryable: true, ProviderCode: "TIMEOUT", Err: context.DeadlineExceeded}
	default:
		return providers.SendResult{ProviderCode: "INVALID_CONFIG", Err: errors.New("unknown fake mode")}
	}
}
