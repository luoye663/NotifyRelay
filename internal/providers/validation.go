package providers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"
)

var fieldTypes = map[string]struct{}{
	"text": {}, "secret": {}, "url": {}, "email": {}, "email_list": {},
	"number": {}, "switch": {}, "select": {}, "multi_select": {},
	"textarea": {}, "tags": {}, "key_value": {}, "json": {}, "template": {},
}

// Message 供旧客户端直接展示，Reason 和 Params 用于按字段翻译，不能包含用户提交的凭据。
type FieldIssue struct {
	Reason  string            `json:"reason"`
	Params  map[string]string `json:"params,omitempty"`
	Message string            `json:"-"`
}
type ValidationErrors map[string]FieldIssue

func limitIssue(reason, format string, limit any) FieldIssue {
	return FieldIssue{Reason: reason, Message: fmt.Sprintf(format, limit), Params: map[string]string{"limit": fmt.Sprint(limit)}}
}

func (e ValidationErrors) Error() string { return "provider configuration is invalid" }

func ValidateDefinition(definition ProviderDefinition) error {
	if definition.SchemaVersion < 1 || definition.Form.Version != definition.SchemaVersion {
		return errors.New("schema versions must match and be positive")
	}
	if definition.DisplayName == "" || definition.DefaultRateLimit.RatePerSecond <= 0 || definition.DefaultRateLimit.Burst < 1 || definition.DefaultRateLimit.MaxConcurrency < 1 || definition.DefaultTimeoutMS < 1 || definition.DefaultMaxAttempts < 1 {
		return errors.New("display name and positive delivery defaults are required")
	}
	sections := make(map[string]struct{})
	fields := make(map[string]struct{})
	for _, section := range definition.Form.Sections {
		if section.Key == "" || section.Title == "" {
			return errors.New("section key and title are required")
		}
		if _, duplicate := sections[section.Key]; duplicate {
			return fmt.Errorf("duplicate section key %q", section.Key)
		}
		sections[section.Key] = struct{}{}
		for _, field := range section.Fields {
			if field.Key == "" || field.Label == "" {
				return errors.New("field key and label are required")
			}
			if _, duplicate := fields[field.Key]; duplicate {
				return fmt.Errorf("duplicate field key %q", field.Key)
			}
			fields[field.Key] = struct{}{}
			if _, supported := fieldTypes[field.Type]; !supported {
				return fmt.Errorf("field %q has unsupported type %q", field.Key, field.Type)
			}
			if field.WriteOnly && !field.Secret {
				return fmt.Errorf("field %q is write-only but not secret", field.Key)
			}
			if field.Secret && !field.WriteOnly {
				return fmt.Errorf("secret field %q must be write-only", field.Key)
			}
			if field.Secret && field.Default != nil {
				return fmt.Errorf("secret field %q must not declare a default", field.Key)
			}
			if field.Validation.Pattern != "" {
				if _, err := regexp.Compile(field.Validation.Pattern); err != nil {
					return fmt.Errorf("field %q has invalid pattern: %w", field.Key, err)
				}
			}
			if err := validateBounds(field); err != nil {
				return err
			}
		}
	}
	for _, section := range definition.Form.Sections {
		for _, field := range section.Fields {
			if field.VisibleWhen == nil {
				continue
			}
			if _, exists := fields[field.VisibleWhen.Field]; !exists {
				return fmt.Errorf("field %q visibility references unknown field %q", field.Key, field.VisibleWhen.Field)
			}
			if field.VisibleWhen.Op != "equals" && field.VisibleWhen.Op != "not_equals" && field.VisibleWhen.Op != "in" {
				return fmt.Errorf("field %q has unsupported visibility operator %q", field.Key, field.VisibleWhen.Op)
			}
		}
	}
	return nil
}

func validateBounds(field FormField) error {
	v := field.Validation
	if v.MinLength != nil && v.MaxLength != nil && *v.MinLength > *v.MaxLength {
		return fmt.Errorf("field %q has invalid length range", field.Key)
	}
	if v.Min != nil && v.Max != nil && *v.Min > *v.Max {
		return fmt.Errorf("field %q has invalid number range", field.Key)
	}
	if v.ItemsMin != nil && v.ItemsMax != nil && *v.ItemsMin > *v.ItemsMax {
		return fmt.Errorf("field %q has invalid item range", field.Key)
	}
	return nil
}

func ValidateConfig(schema FormSchema, config map[string]any) error {
	known := make(map[string]FormField)
	for _, section := range schema.Sections {
		for _, field := range section.Fields {
			known[field.Key] = field
		}
	}
	errorsByField := ValidationErrors{}
	for key := range config {
		if _, ok := known[key]; !ok {
			errorsByField[key] = FieldIssue{Reason: "UNKNOWN_FIELD", Message: "Unknown field"}
		}
	}
	for key, field := range known {
		value, present := config[key]
		if !FieldVisible(field, config) && (!present || emptyValue(value)) {
			continue
		}
		if !present || emptyValue(value) {
			if field.Required {
				errorsByField[key] = FieldIssue{Reason: "REQUIRED", Message: "This field is required"}
			}
			continue
		}
		if message := validateField(field, value); message.Reason != "" {
			errorsByField[key] = message
		}
	}
	if len(errorsByField) > 0 {
		return errorsByField
	}
	return nil
}

func FieldVisible(field FormField, values map[string]any) bool {
	rule := field.VisibleWhen
	if rule == nil {
		return true
	}
	actual := values[rule.Field]
	switch rule.Op {
	case "equals":
		return reflect.DeepEqual(actual, rule.Value)
	case "not_equals":
		return !reflect.DeepEqual(actual, rule.Value)
	case "in":
		for _, candidate := range anySlice(rule.Value) {
			if reflect.DeepEqual(actual, candidate) {
				return true
			}
		}
	}
	return false
}

func validateField(field FormField, value any) FieldIssue {
	v := field.Validation
	switch field.Type {
	case "text", "secret", "textarea", "template", "url", "email", "select", "json":
		text, ok := value.(string)
		if !ok {
			return FieldIssue{Reason: "STRING", Message: "Value must be a string"}
		}
		length := utf8.RuneCountInString(text)
		if v.MinLength != nil && length < *v.MinLength {
			return limitIssue("MIN_LENGTH", "Minimum length is %d", *v.MinLength)
		}
		if v.MaxLength != nil && length > *v.MaxLength {
			return limitIssue("MAX_LENGTH", "Maximum length is %d", *v.MaxLength)
		}
		if v.Pattern != "" && !regexp.MustCompile(v.Pattern).MatchString(text) {
			return FieldIssue{Reason: "FORMAT", Message: "Invalid format"}
		}
		if field.Type == "url" {
			parsed, err := url.ParseRequestURI(text)
			if err != nil || parsed.Scheme == "" || parsed.Host == "" {
				return FieldIssue{Reason: "URL", Message: "Invalid URL"}
			}
			if len(v.AllowedSchemes) > 0 && !containsString(v.AllowedSchemes, strings.ToLower(parsed.Scheme)) {
				return FieldIssue{Reason: "URL_SCHEME", Message: "Unsupported URL scheme"}
			}
		}
		if field.Type == "email" {
			if _, err := mail.ParseAddress(text); err != nil || strings.ContainsAny(text, "\r\n") {
				return FieldIssue{Reason: "EMAIL", Message: "Invalid email address"}
			}
		}
		if field.Type == "json" && !json.Valid([]byte(text)) {
			return FieldIssue{Reason: "JSON", Message: "Invalid JSON"}
		}
	case "number":
		number, ok := numberValue(value)
		if !ok {
			return FieldIssue{Reason: "NUMBER", Message: "Value must be a number"}
		}
		if v.Min != nil && number < *v.Min {
			return limitIssue("MIN", "Minimum value is %g", *v.Min)
		}
		if v.Max != nil && number > *v.Max {
			return limitIssue("MAX", "Maximum value is %g", *v.Max)
		}
	case "switch":
		if _, ok := value.(bool); !ok {
			return FieldIssue{Reason: "BOOLEAN", Message: "Value must be a boolean"}
		}
	case "email_list", "multi_select", "tags":
		items, ok := stringSlice(value)
		if !ok {
			return FieldIssue{Reason: "STRING_ARRAY", Message: "Value must be an array of strings"}
		}
		if v.ItemsMin != nil && len(items) < *v.ItemsMin {
			return limitIssue("MIN_ITEMS", "Minimum item count is %d", *v.ItemsMin)
		}
		if v.ItemsMax != nil && len(items) > *v.ItemsMax {
			return limitIssue("MAX_ITEMS", "Maximum item count is %d", *v.ItemsMax)
		}
		if field.Type == "email_list" {
			for _, item := range items {
				if _, err := mail.ParseAddress(item); err != nil || strings.ContainsAny(item, "\r\n") {
					return FieldIssue{Reason: "EMAIL_LIST", Message: "Invalid email address in list"}
				}
			}
		}
		if field.Type == "multi_select" && len(field.Options) > 0 {
			for _, item := range items {
				allowed := false
				for _, option := range field.Options {
					allowed = allowed || reflect.DeepEqual(option.Value, item)
				}
				if !allowed {
					return FieldIssue{Reason: "ENUM", Message: "Value is not allowed"}
				}
			}
		}
	case "key_value":
		if !stringMap(value) {
			return FieldIssue{Reason: "STRING_MAP", Message: "Value must be an object with string keys and values"}
		}
		count := mapLength(value)
		if v.ItemsMin != nil && count < *v.ItemsMin {
			return limitIssue("MIN_ITEMS", "Minimum item count is %d", *v.ItemsMin)
		}
		if v.ItemsMax != nil && count > *v.ItemsMax {
			return limitIssue("MAX_ITEMS", "Maximum item count is %d", *v.ItemsMax)
		}
	}
	if len(v.Enum) > 0 && !enumContains(v.Enum, value) {
		return FieldIssue{Reason: "ENUM", Message: "Value is not allowed"}
	}
	if field.Type == "select" && len(field.Options) > 0 {
		allowed := false
		for _, option := range field.Options {
			allowed = allowed || reflect.DeepEqual(option.Value, value)
		}
		if !allowed {
			return FieldIssue{Reason: "ENUM", Message: "Value is not allowed"}
		}
	}
	return FieldIssue{}
}

func SplitConfig(schema FormSchema, config map[string]any) (map[string]any, map[string]string, error) {
	if err := ValidateConfig(schema, config); err != nil {
		return nil, nil, err
	}
	secretFields := make(map[string]bool)
	for _, section := range schema.Sections {
		for _, field := range section.Fields {
			secretFields[field.Key] = field.Secret
		}
	}
	publicConfig := make(map[string]any)
	secrets := make(map[string]string)
	for key, value := range config {
		if secretFields[key] {
			encoded, err := canonicalJSON(value)
			if err != nil {
				return nil, nil, fmt.Errorf("encode secret field %q: %w", key, err)
			}
			if text, ok := value.(string); ok {
				secrets[key] = text
			} else {
				secrets[key] = string(encoded)
			}
			continue
		}
		publicConfig[key] = value
	}
	return publicConfig, secrets, nil
}

func canonicalJSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(buffer.Bytes()), nil
}
func emptyValue(value any) bool {
	if value == nil {
		return true
	}
	if text, ok := value.(string); ok {
		return text == ""
	}
	reflected := reflect.ValueOf(value)
	if reflected.IsValid() && (reflected.Kind() == reflect.Slice || reflected.Kind() == reflect.Map) {
		return reflected.Len() == 0
	}
	return false
}
func numberValue(value any) (float64, bool) {
	n, ok := value.(float64)
	if ok {
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	}
	switch n := value.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}
func stringSlice(value any) ([]string, bool) {
	if items, ok := value.([]string); ok {
		return items, true
	}
	raw, ok := value.([]any)
	if !ok {
		return nil, false
	}
	items := make([]string, len(raw))
	for i, item := range raw {
		text, ok := item.(string)
		if !ok {
			return nil, false
		}
		items[i] = text
	}
	return items, true
}
func anySlice(value any) []any {
	if values, ok := value.([]any); ok {
		return values
	}
	if values, ok := value.([]string); ok {
		result := make([]any, len(values))
		for i := range values {
			result[i] = values[i]
		}
		return result
	}
	return nil
}
func stringMap(value any) bool {
	if _, ok := value.(map[string]string); ok {
		return true
	}
	raw, ok := value.(map[string]any)
	if !ok {
		return false
	}
	for key, item := range raw {
		if key == "" {
			return false
		}
		if _, ok := item.(string); !ok {
			return false
		}
	}
	return true
}
func mapLength(value any) int {
	reflected := reflect.ValueOf(value)
	if reflected.IsValid() && reflected.Kind() == reflect.Map {
		return reflected.Len()
	}
	return 0
}
func containsString(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(value, target) {
			return true
		}
	}
	return false
}
func enumContains(values []any, target any) bool {
	if targets := anySlice(target); targets != nil {
		for _, item := range targets {
			if !enumContains(values, item) {
				return false
			}
		}
		return true
	}
	for _, value := range values {
		if reflect.DeepEqual(value, target) {
			return true
		}
	}
	return false
}
