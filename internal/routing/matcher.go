package routing

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

func MatchRules(rules []CompiledRule, message Message) MatchResult {
	return evaluate(rules, message, nil)
}

// 仅整组试算收集解释，正常接入不分配逐目标的追踪记录。
func evaluate(rules []CompiledRule, message Message, trace []RuleTrace) MatchResult {
	result := MatchResult{
		Rules:      make([]RuleMatch, 0, len(rules)),
		MatchedIDs: []string{},
		Targets:    []Target{},
	}
	seen := map[string]int{}
	for i, rule := range rules {
		if trace != nil {
			trace[i].Status = "missed"
			if !rule.Enabled {
				trace[i].Status = "disabled"
				continue
			}
		}
		matched, details := matchRule(rule, message)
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
			key := target.ChannelID + "\x00" + target.TemplateID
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

func matchRule(rule CompiledRule, message Message) (bool, []MatchDetail) {
	details := make([]MatchDetail, 0, len(rule.All)+len(rule.Any)+len(rule.None))
	all := true
	for _, condition := range rule.All {
		ok := matchCondition(condition, message)
		all = all && ok
		details = append(details, detail(condition, ok))
	}
	any := len(rule.Any) == 0
	for _, condition := range rule.Any {
		ok := matchCondition(condition, message)
		any = any || ok
		details = append(details, detail(condition, ok))
	}
	none := true
	for _, condition := range rule.None {
		ok := matchCondition(condition, message)
		none = none && !ok
		details = append(details, detail(condition, ok))
	}
	return all && any && none, details
}

func detail(condition CompiledCondition, matched bool) MatchDetail {
	return MatchDetail{Field: condition.Field, Op: condition.Op, Matched: matched}
}

func matchCondition(condition CompiledCondition, message Message) bool {
	value, exists := fieldValue(condition.Field, message)
	if condition.Op == "exists" {
		return exists
	}
	if !exists {
		return condition.Op == "neq" || condition.Op == "not_in"
	}
	if values, ok := value.([]string); ok {
		return matchList(condition, values)
	}
	text := fmt.Sprint(value)
	switch condition.Op {
	case "eq":
		return text == condition.Value
	case "neq":
		return text != condition.Value
	case "in":
		values, _ := condition.Value.([]string)
		return slices.Contains(values, text)
	case "not_in":
		values, _ := condition.Value.([]string)
		return !slices.Contains(values, text)
	case "contains":
		return strings.Contains(text, condition.Value.(string))
	case "prefix":
		return strings.HasPrefix(text, condition.Value.(string))
	case "suffix":
		return strings.HasSuffix(text, condition.Value.(string))
	case "glob":
		return globMatch(condition.Value.(string), text)
	case "regex":
		return condition.regex.MatchString(text)
	default:
		return false
	}
}

func matchList(condition CompiledCondition, values []string) bool {
	switch condition.Op {
	case "eq", "contains":
		return slices.Contains(values, condition.Value.(string))
	case "neq":
		return !slices.Contains(values, condition.Value.(string))
	case "in", "not_in":
		wanted, _ := condition.Value.([]string)
		found := false
		for _, value := range values {
			found = found || slices.Contains(wanted, value)
		}
		if condition.Op == "not_in" {
			return !found
		}
		return found
	case "prefix", "suffix", "glob", "regex":
		for _, value := range values {
			copy := condition
			copy.Field = "title"
			if matchConditionValue(copy, value) {
				return true
			}
		}
	}
	return false
}

func matchConditionValue(condition CompiledCondition, value string) bool {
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

func fieldValue(field string, message Message) (any, bool) {
	switch field {
	case "route_key":
		return message.RouteKey, true
	case "level":
		return message.Level, true
	case "source":
		return message.Source, true
	case "title":
		return message.Title, true
	case "content":
		return message.Content, true
	case "tags":
		return message.Tags, true
	}
	current := any(message.Metadata)
	for _, part := range strings.Split(strings.TrimPrefix(field, "metadata."), ".") {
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
	if strings.TrimSpace(source) == "" {
		source = `{{ .RouteKey }}|{{ .Level }}|{{ metadata "service" }}`
	}
	pattern, _ := CompileAggregationKey(source)
	result := pattern.ReplaceAllStringFunc(source, func(token string) string {
		expression := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(token, "{{"), "}}"))
		switch expression {
		case ".RouteKey":
			return message.RouteKey
		case ".Level":
			return message.Level
		}
		key := strings.Trim(strings.TrimSpace(strings.TrimPrefix(expression, "metadata")), `"`)
		if value, ok := fieldValue("metadata."+key, message); ok {
			switch value.(type) {
			case string, bool, json.Number, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
				return fmt.Sprint(value)
			}
		}
		return ""
	})
	result = strings.TrimSpace(result)
	if result == "" {
		return "_default"
	}
	chars := []rune(result)
	if len(chars) > 256 {
		result = string(chars[:256])
	}
	return result
}
