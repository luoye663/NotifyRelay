package routing

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

type targetKey struct{ channel, template string }

// 接入只需要命中规则和有效目标。试算仍走完整条件解释，包含未命中的规则。
func matches(rule *CompiledRule, message *Message) bool {
	for i := range rule.All {
		if !matchCondition(&rule.All[i], message) {
			return false
		}
	}
	if len(rule.Any) > 0 {
		found := false
		for i := range rule.Any {
			if matchCondition(&rule.Any[i], message) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	for i := range rule.None {
		if matchCondition(&rule.None[i], message) {
			return false
		}
	}
	return true
}

func MatchRules(rules []CompiledRule, message Message) MatchResult {
	return evaluate(rules, message, nil)
}

// 整组试算额外记录逐目标的选中、跳过和重复原因。
func evaluate(rules []CompiledRule, message Message, trace []RuleTrace) MatchResult {
	result := MatchResult{
		Rules:      make([]RuleMatch, 0, len(rules)),
		MatchedIDs: []string{},
		Targets:    []Target{},
	}
	seen := map[targetKey]int{}
	for i := range rules {
		rule := &rules[i]
		if trace != nil {
			trace[i].Status = "missed"
			if !rule.Enabled {
				trace[i].Status = "disabled"
				continue
			}
		}
		matched, details := matchRule(rule, &message)
		result.Rules = append(result.Rules, RuleMatch{RuleID: rule.ID, Name: rule.Name, Matched: matched, Conditions: details})
		if trace != nil {
			trace[i].Conditions = details
		}
		if !matched {
			continue
		}
		result.MatchedIDs = append(result.MatchedIDs, rule.ID)
		if trace != nil {
			trace[i].Status = "matched"
			trace[i].Targets = make([]TargetTrace, len(rule.Targets))
		}
		for j, target := range rule.Targets {
			if !target.Enabled || target.UnavailableReason != "" {
				if trace != nil {
					status := target.UnavailableReason
					if !target.Enabled {
						status = "disabled"
					}
					trace[i].Targets[j].Status = status
				}
				continue
			}
			key := targetKey{target.ChannelID, target.TemplateID}
			if first, exists := seen[key]; exists {
				if trace != nil {
					trace[i].Targets[j] = TargetTrace{Status: "duplicate", FirstRule: first + 1}
				}
			} else {
				if trace != nil {
					trace[i].Targets[j].Status = "selected"
				}
				seen[key] = i
				result.Targets = append(result.Targets, target)
			}
		}
		if rule.StopOnMatch {
			if trace != nil {
				trace[i].Stop = true
				for j := i + 1; j < len(rules); j++ {
					trace[j].Status = "skipped"
					trace[j].StoppedBy = i + 1
					if !rules[j].Enabled {
						trace[j] = RuleTrace{Status: "disabled"}
					}
				}
			}
			break
		}
	}
	return result
}

// Preview validates and evaluates one unpublished rule without changing the active registry.
func Preview(rule Rule, message Message) (MatchResult, error) {
	for index := range rule.Targets {
		applyTargetDefaults(&rule.Targets[index])
	}
	compiled, err := Compile(rule)
	if err != nil {
		return MatchResult{}, err
	}
	result := MatchRules([]CompiledRule{compiled}, message)
	if !rule.Enabled {
		result.MatchedIDs = []string{}
		result.Targets = []Target{}
		if len(result.Rules) == 1 {
			result.Rules[0].Matched = false
		}
	}
	return result, nil
}

func matchRule(rule *CompiledRule, message *Message) (bool, []MatchDetail) {
	details := make([]MatchDetail, 0, len(rule.All)+len(rule.Any)+len(rule.None))
	all := true
	for i := range rule.All {
		condition := &rule.All[i]
		ok := matchCondition(condition, message)
		all = all && ok
		details = append(details, detail(condition, ok))
	}
	any := len(rule.Any) == 0
	for i := range rule.Any {
		condition := &rule.Any[i]
		ok := matchCondition(condition, message)
		any = any || ok
		details = append(details, detail(condition, ok))
	}
	none := true
	for i := range rule.None {
		condition := &rule.None[i]
		ok := matchCondition(condition, message)
		none = none && !ok
		details = append(details, detail(condition, ok))
	}
	return all && any && none, details
}

func detail(condition *CompiledCondition, matched bool) MatchDetail {
	return MatchDetail{Field: condition.Field, Op: condition.Op, Matched: matched}
}

// 内置字段直接按字符串或标签匹配，避免每条规则都把字段装入 any。
// 缺少字段只可能出现在 metadata 路径，内置字段的空值也满足 exists。
func matchCondition(condition *CompiledCondition, message *Message) bool {
	var text string
	switch condition.Field {
	case "route_key":
		text = message.RouteKey
	case "level":
		text = message.Level
	case "source":
		text = message.Source
	case "title":
		text = message.Title
	case "content":
		text = message.Content
	case "tags":
		return condition.Op == "exists" || matchList(condition, message.Tags)
	default:
		value, exists := metadataValue(condition.metadataPath, message.Metadata)
		if !exists {
			return condition.Op == "neq" || condition.Op == "not_in"
		}
		if condition.Op == "exists" {
			return true
		}
		switch v := value.(type) {
		case []string:
			return matchList(condition, v)
		case string:
			text = v
		default:
			text = fmt.Sprint(v)
		}
	}
	switch condition.Op {
	case "exists":
		return true
	case "eq":
		return text == condition.Value.(string)
	case "neq":
		return text != condition.Value.(string)
	case "in", "not_in":
		return condition.contains(text) == (condition.Op == "in")
	case "contains":
		return strings.Contains(text, condition.Value.(string))
	default:
		return matchConditionValue(condition, text)
	}
}

func (condition *CompiledCondition) contains(value string) bool {
	if condition.set != nil {
		_, ok := condition.set[value]
		return ok
	}
	return slices.Contains(condition.Value.([]string), value)
}

func matchList(condition *CompiledCondition, values []string) bool {
	switch condition.Op {
	case "eq", "contains":
		return slices.Contains(values, condition.Value.(string))
	case "neq":
		return !slices.Contains(values, condition.Value.(string))
	case "in", "not_in":
		for _, value := range values {
			if condition.contains(value) {
				return condition.Op == "in"
			}
		}
		return condition.Op == "not_in"
	case "prefix", "suffix", "glob", "regex":
		for _, value := range values {
			if matchConditionValue(condition, value) {
				return true
			}
		}
	}
	return false
}

func matchConditionValue(condition *CompiledCondition, value string) bool {
	switch condition.Op {
	case "prefix":
		return strings.HasPrefix(value, condition.Value.(string))
	case "suffix":
		return strings.HasSuffix(value, condition.Value.(string))
	case "glob":
		return globMatch(condition.Value.(string), value)
	case "regex":
		return condition.regex.MatchString(value)
	}
	return false
}

func metadataValue(path []string, fields map[string]any) (any, bool) {
	current := any(fields)
	for _, part := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = object[part]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func RenderAggregationKey(source string, message Message) string {
	key, _ := CompileAggregationKey(source)
	return key.render(message)
}

func (t *Target) AggregationKey(message Message) string {
	if t.aggregation == nil {
		return RenderAggregationKey(t.AggregateKeyTemplate, message)
	}
	return t.aggregation.render(message)
}

func (key aggregationKey) render(message Message) string {
	var out strings.Builder
	for _, part := range key {
		out.WriteString(part.literal)
		switch part.field {
		case ".RouteKey":
			out.WriteString(message.RouteKey)
		case ".Level":
			out.WriteString(message.Level)
		case "":
		default:
			if value, ok := metadataValue(part.path, message.Metadata); ok {
				switch v := value.(type) {
				case string:
					out.WriteString(v)
				case bool, json.Number, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
					fmt.Fprint(&out, v)
				}
			}
		}
	}
	result := strings.TrimSpace(out.String())
	if result == "" {
		return "_default"
	}
	if len(result) > 256 && utf8.RuneCountInString(result) > 256 {
		return string([]rune(result)[:256])
	}
	return result
}
