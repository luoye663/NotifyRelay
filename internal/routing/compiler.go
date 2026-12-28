// Package routing compiles and evaluates immutable routing rules.
package routing

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/templates"
)

const (
	MaxConditions   = 50
	MaxEnabledRules = 200
	MaxRegexLength  = 256
)

var (
	ErrInvalid  = errors.New("routing rule is invalid")
	ErrNotFound = errors.New("routing rule not found")
	ErrInUse    = errors.New("routing rule has digest history")
)

type Message struct {
	Title         string         `json:"title"`
	Content       string         `json:"content"`
	ContentFormat string         `json:"content_format"`
	Level         string         `json:"level"`
	Source        string         `json:"source"`
	RouteKey      string         `json:"route_key"`
	URL           string         `json:"url"`
	Tags          []string       `json:"tags"`
	Metadata      map[string]any `json:"metadata"`
}

type MatchSpec struct {
	All  []Condition `json:"all,omitempty"`
	Any  []Condition `json:"any,omitempty"`
	None []Condition `json:"none,omitempty"`
}

type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value,omitempty"`
}

type ChannelSnapshot struct {
	ID, Name, ProviderType string
	ConfigJSON             string
	ConfigVersion          int
	MaxAttempts            int
	Enabled, Archived      bool
}

type TemplateSnapshot struct {
	ID, ProviderType  string
	Version           int
	Draft             templates.Draft
	Enabled, Archived bool
}

type Target struct {
	// 同一通道的投递配置变更时，仅用于把原画布连线转移到新目标。
	PreviousID           string           `json:"-"`
	ID                   string           `json:"id,omitempty"`
	RuleID               string           `json:"-"`
	ChannelID            string           `json:"channel_id"`
	TemplateID           string           `json:"template_id"`
	DeliveryMode         string           `json:"delivery_mode"`
	AggregateKeyTemplate string           `json:"aggregate_key_template,omitempty"`
	AggregateOverflow    string           `json:"aggregate_overflow,omitempty"`
	Enabled              bool             `json:"enabled"`
	UnavailableReason    string           `json:"unavailable_reason,omitempty"`
	Direct               bool             `json:"-"`
	DeliveryPriority     int              `json:"delivery_priority"`
	AggregateWindowMS    int              `json:"aggregate_window_ms,omitempty"`
	AggregateMaxItems    int              `json:"aggregate_max_items,omitempty"`
	MaxAttemptsOverride  *int             `json:"max_attempts_override,omitempty"`
	Channel              ChannelSnapshot  `json:"-"`
	Template             TemplateSnapshot `json:"-"`
	CreatedAt            time.Time        `json:"created_at,omitempty"`
	UpdatedAt            time.Time        `json:"updated_at,omitempty"`
}

type Rule struct {
	ID          string    `json:"id,omitempty"`
	Name        string    `json:"name"`
	Priority    int       `json:"priority"`
	Enabled     bool      `json:"enabled"`
	StopOnMatch bool      `json:"stop_on_match"`
	Match       MatchSpec `json:"match"`
	Targets     []Target  `json:"targets"`
	CreatedAt   time.Time `json:"created_at,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitempty"`
}

type CompiledCondition struct {
	Condition
	regex *regexp.Regexp
}

type CompiledRule struct {
	Rule
	All, Any, None []CompiledCondition
}

type MatchDetail struct {
	Field   string `json:"field"`
	Op      string `json:"op"`
	Matched bool   `json:"matched"`
}

type RuleMatch struct {
	RuleID     string        `json:"rule_id"`
	Name       string        `json:"name"`
	Matched    bool          `json:"matched"`
	Conditions []MatchDetail `json:"conditions"`
}

type MatchResult struct {
	Rules      []RuleMatch `json:"rules"`
	MatchedIDs []string    `json:"matched_ids"`
	Targets    []Target    `json:"targets"`
}

func DecodeMatch(raw json.RawMessage) (MatchSpec, error) {
	var value MatchSpec
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return MatchSpec{}, invalid("match_json")
	}
	return value, nil
}

func Compile(rule Rule) (CompiledRule, error) {
	count := len(rule.Match.All) + len(rule.Match.Any) + len(rule.Match.None)
	if strings.TrimSpace(rule.Name) == "" || len(rule.Name) > 128 || count > MaxConditions {
		return CompiledRule{}, invalid("name or condition count")
	}
	result := CompiledRule{Rule: rule}
	seenTargetIDs := map[string]bool{}
	var err error
	if result.All, err = compileConditions(rule.Match.All); err != nil {
		return CompiledRule{}, err
	}
	if result.Any, err = compileConditions(rule.Match.Any); err != nil {
		return CompiledRule{}, err
	}
	if result.None, err = compileConditions(rule.Match.None); err != nil {
		return CompiledRule{}, err
	}
	for _, target := range rule.Targets {
		if target.ID != "" {
			if seenTargetIDs[target.ID] {
				return CompiledRule{}, invalid("duplicate target")
			}
			seenTargetIDs[target.ID] = true
		}
		if err := validateTarget(target); err != nil {
			return CompiledRule{}, err
		}
	}
	return result, nil
}

func compileConditions(items []Condition) ([]CompiledCondition, error) {
	result := make([]CompiledCondition, 0, len(items))
	for _, item := range items {
		if !validField(item.Field) || !slices.Contains([]string{"eq", "neq", "in", "not_in", "contains", "prefix", "suffix", "glob", "regex", "exists"}, item.Op) {
			return nil, invalid("condition")
		}
		compiled := CompiledCondition{Condition: item}
		if item.Op == "exists" {
			if item.Value != nil {
				return nil, invalid("exists value")
			}
		} else if item.Op == "in" || item.Op == "not_in" {
			values, ok := stringSlice(item.Value)
			if !ok || len(values) == 0 {
				return nil, invalid("condition value")
			}
			compiled.Value = values
		} else {
			value, ok := item.Value.(string)
			if !ok {
				return nil, invalid("condition value")
			}
			if item.Op == "regex" {
				if len(value) > MaxRegexLength {
					return nil, invalid("regex length")
				}
				var err error
				compiled.regex, err = regexp.Compile(value)
				if err != nil {
					return nil, invalid("regex")
				}
			}
		}
		result = append(result, compiled)
	}
	return result, nil
}

func validField(field string) bool {
	if slices.Contains([]string{"route_key", "level", "source", "title", "content", "tags"}, field) {
		return true
	}
	if !strings.HasPrefix(field, "metadata.") {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(field, "metadata."), ".")
	if len(parts) == 0 || len(parts) > 8 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
	}
	return true
}

func validateTarget(target Target) error {
	if target.ChannelID == "" || target.TemplateID == "" || !slices.Contains([]string{"immediate", "digest"}, target.DeliveryMode) {
		return invalid("target")
	}
	if target.MaxAttemptsOverride != nil && (*target.MaxAttemptsOverride < 1 || *target.MaxAttemptsOverride > 32) {
		return invalid("target max attempts")
	}
	if target.DeliveryMode == "digest" && (target.AggregateWindowMS < 1000 || target.AggregateWindowMS > 3600000 || target.AggregateMaxItems < 1 || target.AggregateMaxItems > 1000) {
		return invalid("digest target")
	}
	if target.DeliveryMode == "digest" && !slices.Contains([]string{"count_only", "drop_oldest_sample"}, target.AggregateOverflow) {
		return invalid("digest overflow")
	}
	if target.AggregateKeyTemplate != "" {
		if len([]rune(target.AggregateKeyTemplate)) > 256 {
			return invalid("aggregation key template")
		}
		if _, err := CompileAggregationKey(target.AggregateKeyTemplate); err != nil {
			return err
		}
	}
	return nil
}

func applyTargetDefaults(target *Target) {
	if target.AggregateMaxItems == 0 {
		target.AggregateMaxItems = 100
	}
	if target.AggregateOverflow == "" {
		target.AggregateOverflow = "count_only"
	}
}

func CompileAggregationKey(source string) (*regexp.Regexp, error) {
	// Aggregation keys intentionally support only documented scalar placeholders.
	allowed := regexp.MustCompile(`\{\{\s*(\.RouteKey|\.Level|metadata\s+"[A-Za-z0-9_.]+")\s*\}\}`)
	for _, match := range allowed.FindAllStringSubmatch(source, -1) {
		if strings.HasPrefix(match[1], "metadata") {
			key := strings.Trim(strings.TrimSpace(strings.TrimPrefix(match[1], "metadata")), `"`)
			parts := strings.Split(key, ".")
			if len(parts) > 8 {
				return nil, invalid("aggregation key metadata path")
			}
			for _, part := range parts {
				if part == "" {
					return nil, invalid("aggregation key metadata path")
				}
			}
		}
	}
	remainder := allowed.ReplaceAllString(source, "")
	if strings.Contains(remainder, "{{") || strings.Contains(remainder, "}}") {
		return nil, invalid("aggregation key template")
	}
	return allowed, nil
}

func stringSlice(value any) ([]string, bool) {
	switch values := value.(type) {
	case []string:
		return values, true
	case []any:
		result := make([]string, len(values))
		for index, value := range values {
			var ok bool
			result[index], ok = value.(string)
			if !ok {
				return nil, false
			}
		}
		return result, true
	default:
		return nil, false
	}
}

func invalid(field string) error { return fmt.Errorf("%w: %s", ErrInvalid, field) }

func globMatch(pattern, value string) bool {
	matched, err := path.Match(pattern, value)
	return err == nil && matched
}
