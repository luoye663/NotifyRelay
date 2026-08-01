package routing

import "testing"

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
