package routing

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestMatcherAllAnyNoneRegexGlobAndMetadata(t *testing.T) {
	rule, err := Compile(Rule{ID: "one", Name: "production errors", Enabled: true, Match: MatchSpec{
		All:  []Condition{{Field: "route_key", Op: "glob", Value: "ops-*"}, {Field: "title", Op: "regex", Value: `(?i)cpu|memory`}},
		Any:  []Condition{{Field: "tags", Op: "contains", Value: "env:prod"}, {Field: "metadata.service.name", Op: "eq", Value: "billing"}},
		None: []Condition{{Field: "source", Op: "eq", Value: "test"}},
	}})
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	message := Message{RouteKey: "ops-alert", Title: "CPU high", Source: "agent", Tags: []string{"env:prod"}, Metadata: map[string]any{"service": map[string]any{"name": "billing"}}}
	result := MatchRules([]CompiledRule{rule}, message)
	if len(result.MatchedIDs) != 1 || result.MatchedIDs[0] != "one" {
		t.Fatalf("match = %#v", result)
	}
	message.Source = "test"
	if got := MatchRules([]CompiledRule{rule}, message); len(got.MatchedIDs) != 0 {
		t.Fatalf("none condition matched: %#v", got)
	}
}

func TestMatcherOrderStopAndTargetDeduplication(t *testing.T) {
	target := Target{ID: "target", ChannelID: "channel", TemplateID: "template", DeliveryMode: "immediate", Enabled: true}
	first, _ := Compile(Rule{ID: "first", Name: "first", StopOnMatch: true, Match: MatchSpec{}, Targets: []Target{target}})
	second, _ := Compile(Rule{ID: "second", Name: "second", Match: MatchSpec{}, Targets: []Target{target}})
	result := MatchRules([]CompiledRule{first, second}, Message{})
	if len(result.MatchedIDs) != 1 || result.MatchedIDs[0] != "first" || len(result.Targets) != 1 {
		t.Fatalf("result = %#v", result)
	}
}

func TestPreviewValidatesDraftAndDoesNotMatchDisabledRule(t *testing.T) {
	rule := Rule{
		ID:      "draft",
		Name:    "draft rule",
		Enabled: false,
		Match:   MatchSpec{All: []Condition{{Field: "level", Op: "eq", Value: "critical"}}},
		Targets: []Target{{ChannelID: "channel", TemplateID: "template", DeliveryMode: "immediate", Enabled: true}},
	}
	result, err := Preview(rule, Message{Level: "critical"})
	if err != nil {
		t.Fatalf("Preview() error = %v", err)
	}
	if len(result.Rules) != 1 || result.Rules[0].Matched || len(result.MatchedIDs) != 0 || len(result.Targets) != 0 {
		t.Fatalf("disabled preview = %#v", result)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), `null`) {
		t.Fatalf("disabled preview contains null collections: %s", encoded)
	}
	if _, err := Preview(Rule{Name: "invalid", Match: MatchSpec{All: []Condition{{Field: "title", Op: "regex", Value: "("}}}}, Message{}); err == nil {
		t.Fatal("invalid draft accepted")
	}
}

func TestPreviewAppliesTargetDefaultsAndValidatesMaxAttempts(t *testing.T) {
	rule := Rule{
		ID:      "draft",
		Name:    "immediate",
		Enabled: true,
		Targets: []Target{{ChannelID: "channel", TemplateID: "template", DeliveryMode: "immediate", Enabled: true}},
	}
	result, err := Preview(rule, Message{})
	if err != nil {
		t.Fatalf("Preview() error = %v", err)
	}
	if len(result.Targets) != 1 || result.Targets[0].AggregateMaxItems != 100 || result.Targets[0].AggregateOverflow != "count_only" {
		t.Fatalf("target defaults = %#v", result.Targets)
	}
	invalidAttempts := 33
	rule.Targets[0].MaxAttemptsOverride = &invalidAttempts
	if _, err := Preview(rule, Message{}); err == nil {
		t.Fatal("invalid max attempts accepted")
	}
}

func TestCompilerLimitsAndInvalidRegex(t *testing.T) {
	conditions := make([]Condition, 51)
	for index := range conditions {
		conditions[index] = Condition{Field: "level", Op: "eq", Value: "info"}
	}
	if _, err := Compile(Rule{Name: "too many", Match: MatchSpec{All: conditions}}); err == nil {
		t.Fatal("condition limit accepted")
	}
	if _, err := Compile(Rule{Name: "bad regex", Match: MatchSpec{All: []Condition{{Field: "title", Op: "regex", Value: "("}}}}); err == nil {
		t.Fatal("invalid regex accepted")
	}
	if _, err := Compile(Rule{Name: "deep", Match: MatchSpec{All: []Condition{{Field: "metadata.a.b.c.d.e.f.g.h.i", Op: "exists"}}}}); err == nil {
		t.Fatal("deep metadata accepted")
	}
}

func TestAggregationKeyControlledPlaceholdersDefaultsAndUnicode(t *testing.T) {
	message := Message{RouteKey: "ops", Level: "critical", Metadata: map[string]any{"service": "支付", "object": map[string]any{"unsafe": true}}}
	if got := RenderAggregationKey("", message); got != "ops|critical|支付" {
		t.Fatalf("default key=%q", got)
	}
	if got := RenderAggregationKey(`{{ metadata "missing" }}`, message); got != "_default" {
		t.Fatalf("empty key=%q", got)
	}
	if got := RenderAggregationKey(`{{ metadata "object" }}`, message); got != "_default" {
		t.Fatalf("non-scalar key=%q", got)
	}
	message.RouteKey = strings.Repeat("界", 300)
	got := RenderAggregationKey(`{{ .RouteKey }}`, message)
	if len([]rune(got)) != 256 || !strings.HasSuffix(got, "界") {
		t.Fatalf("unicode key runes=%d", len([]rune(got)))
	}
	for _, source := range []string{`{{ .Content }}`, `{{ metadata "a..b" }}`, `{{ metadata "a.b.c.d.e.f.g.h.i" }}`, `{{ env "SECRET" }}`} {
		if _, err := CompileAggregationKey(source); err == nil {
			t.Errorf("unsafe key template accepted: %s", source)
		}
	}
}

func TestIndexedRoutingMatchesExplanationAcrossPriorities(t *testing.T) {
	rules := make([]Rule, MaxEnabledRules)
	for i := range rules {
		id := strconv.Itoa(i)
		rules[i] = Rule{ID: id, Name: id, Priority: i, Enabled: true, Match: MatchSpec{All: []Condition{{Field: "route_key", Op: "eq", Value: id}}}, Targets: []Target{{ID: id, ChannelID: "ch", TemplateID: id, Enabled: true, DeliveryMode: "immediate"}}}
	}
	// 三种索引和通用规则跨越不同位图分组，同一规则的多个条件仍应全部成立。
	rules[1].Match = MatchSpec{All: []Condition{{Field: "source", Op: "eq", Value: "app"}}}
	rules[2].Match = MatchSpec{All: []Condition{{Field: "route_key", Op: "in", Value: []string{"0", "64", "64"}}, {Field: "source", Op: "eq", Value: "app"}}}
	rules[62].Match = MatchSpec{All: []Condition{{Field: "level", Op: "in", Value: []string{"info", "warning"}}}}
	rules[63].Match = MatchSpec{Any: []Condition{{Field: "route_key", Op: "eq", Value: "other"}, {Field: "metadata.a.b", Op: "in", Value: []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}}}}
	rules[64].Targets[0].TemplateID = "63"
	rules[64].StopOnMatch = true
	rules[65].Match = MatchSpec{All: []Condition{{Field: "source", Op: "in", Value: []string{"app", "other"}}, {Field: "level", Op: "eq", Value: "info"}}}
	rules[127].Match = MatchSpec{All: []Condition{{Field: "level", Op: "eq", Value: "info"}}}
	rules[128].Match = MatchSpec{None: []Condition{{Field: "route_key", Op: "eq", Value: "other"}}}
	compiled, err := CompileEnabled(rules)
	if err != nil {
		t.Fatal(err)
	}
	r := NewRegistry(nil)
	r.publish(compiled)
	for _, msg := range []Message{
		{RouteKey: "0", Source: "app", Level: "info"}, {RouteKey: "64", Source: "other", Level: "warning"},
		{RouteKey: "129", Source: "app"}, {RouteKey: "199", Level: "info"}, {}, {RouteKey: "other"},
	} {
		msg.Metadata = map[string]any{"a": map[string]any{"b": "i"}}
		fast, full := r.Match(msg), MatchRules(compiled, msg)
		if !slices.Equal(fast.MatchedIDs, full.MatchedIDs) || !slices.EqualFunc(fast.Targets, full.Targets, func(a, b Target) bool { return a.ID == b.ID }) || len(fast.Rules) > 0 {
			t.Fatalf("message %+v: matches %v want %v", msg, fast.MatchedIDs, full.MatchedIDs)
		}
	}
}
