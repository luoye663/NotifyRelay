package providers_test

import (
	"errors"
	"testing"

	"github.com/luoye663/NotifyRelay/internal/providers"
)

func number(value float64) *float64 { return &value }

func validationSchema() providers.FormSchema {
	return providers.FormSchema{Version: 1, Sections: []providers.FormSection{{Key: "main", Title: "Main", Fields: []providers.FormField{
		{Key: "endpoint", Label: "Endpoint", Type: "url", Required: true, Validation: providers.FieldValidation{AllowedSchemes: []string{"https"}}},
		{Key: "port", Label: "Port", Type: "number", Required: true, Validation: providers.FieldValidation{Min: number(1), Max: number(65535)}},
		{Key: "auth", Label: "Auth", Type: "select", Required: true, Options: []providers.FormOption{{Label: "None", Value: "none"}, {Label: "Token", Value: "token"}}},
		{Key: "token", Label: "Token", Type: "secret", Required: true, Secret: true, WriteOnly: true, VisibleWhen: &providers.VisibilityRule{Field: "auth", Op: "equals", Value: "token"}},
		{Key: "headers", Label: "Headers", Type: "key_value", Secret: true, WriteOnly: true},
	}}}}
}

func TestValidateConfigRequiredURLRangeAndVisibility(t *testing.T) {
	schema := validationSchema()
	if err := providers.ValidateConfig(schema, map[string]any{"endpoint": "https://example.com", "port": float64(443), "auth": "none"}); err != nil {
		t.Fatal(err)
	}
	err := providers.ValidateConfig(schema, map[string]any{"endpoint": "http://example.com", "port": float64(70000), "auth": "token"})
	var fields providers.ValidationErrors
	if !errors.As(err, &fields) {
		t.Fatalf("error = %v", err)
	}
	for _, key := range []string{"endpoint", "port", "token"} {
		if fields[key].Message == "" || fields[key].Reason == "" {
			t.Errorf("missing error for %s", key)
		}
	}
	if err := providers.ValidateConfig(schema, map[string]any{"endpoint": "https://example.com", "port": float64(443), "auth": "none", "token": ""}); err != nil {
		t.Fatalf("hidden required field was validated: %v", err)
	}
}

func TestSplitConfigNeverExposesSecrets(t *testing.T) {
	config := map[string]any{"endpoint": "https://example.com", "port": float64(443), "auth": "token", "token": "top-secret", "headers": map[string]any{"Authorization": "credential"}}
	publicConfig, secrets, err := providers.SplitConfig(validationSchema(), config)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := publicConfig["token"]; ok {
		t.Fatal("token leaked into public config")
	}
	if _, ok := publicConfig["headers"]; ok {
		t.Fatal("headers leaked into public config")
	}
	if secrets["token"] != "top-secret" || secrets["headers"] == "" {
		t.Fatalf("secrets = %#v", secrets)
	}
}

func TestAllControlledValidationCapabilities(t *testing.T) {
	minLength, maxLength, itemsMin, itemsMax := 3, 5, 1, 2
	schema := providers.FormSchema{Version: 1, Sections: []providers.FormSection{{Key: "rules", Title: "Rules", Fields: []providers.FormField{
		{Key: "mode", Label: "Mode", Type: "select", Required: true, Options: []providers.FormOption{{Label: "A", Value: "a"}, {Label: "B", Value: "b"}}},
		{Key: "name", Label: "Name", Type: "text", Validation: providers.FieldValidation{MinLength: &minLength, MaxLength: &maxLength, Pattern: `^[a-z]+$`}},
		{Key: "tags", Label: "Tags", Type: "multi_select", Validation: providers.FieldValidation{ItemsMin: &itemsMin, ItemsMax: &itemsMax, Enum: []any{"x", "y"}}, Options: []providers.FormOption{{Label: "X", Value: "x"}, {Label: "Y", Value: "y"}}},
		{Key: "not_a", Label: "Not A", Type: "text", Required: true, VisibleWhen: &providers.VisibilityRule{Field: "mode", Op: "not_equals", Value: "a"}},
		{Key: "in_ab", Label: "In AB", Type: "text", Required: true, VisibleWhen: &providers.VisibilityRule{Field: "mode", Op: "in", Value: []any{"a", "b"}}},
	}}}}
	valid := map[string]any{"mode": "a", "name": "abc", "tags": []any{"x"}, "in_ab": "shown"}
	if err := providers.ValidateConfig(schema, valid); err != nil {
		t.Fatal(err)
	}
	invalid := map[string]any{"mode": "a", "name": "A", "tags": []any{"z"}, "not_a": "supplied hidden value", "in_ab": ""}
	err := providers.ValidateConfig(schema, invalid)
	var fields providers.ValidationErrors
	if !errors.As(err, &fields) {
		t.Fatalf("error = %v", err)
	}
	for _, key := range []string{"name", "tags", "in_ab"} {
		if fields[key].Message == "" || fields[key].Reason == "" {
			t.Errorf("missing validation error for %q", key)
		}
	}
}
