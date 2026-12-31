package routing

import (
	"context"
	"math/bits"
	"sort"
	"sync"
	"sync/atomic"
)

// 位序就是排序后的规则顺序。合并通用规则和索引候选后仍按优先级检查 stop_on_match。
type ruleMask [(MaxEnabledRules + 63) / 64]uint64

func (m *ruleMask) add(i int) { m[i/64] |= 1 << (i % 64) }

// 只有 all 中的条件是必需条件。短列表直接建索引，长列表沿用编译时
// 生成的集合，限制每条规则在位图索引中占用的键数。
type ruleIndex map[string]ruleMask

func (index ruleIndex) add(i int, field string, all []CompiledCondition) bool {
	for _, c := range all {
		if c.Field != field || c.set != nil {
			continue
		}
		var values []string
		switch c.Op {
		case "eq":
			values = []string{c.Value.(string)}
		case "in":
			values = c.Value.([]string)
		default:
			continue
		}
		for _, value := range values {
			mask := index[value]
			mask.add(i)
			index[value] = mask
		}
		return true
	}
	return false
}

type RoutingSnapshot struct {
	general                  ruleMask
	byKey, bySource, byLevel ruleIndex
	Revision                 int64
	Rules                    []CompiledRule
}

type Loader interface {
	LoadEnabled(context.Context) ([]Rule, error)
}

type Registry struct {
	mu       sync.Mutex
	loader   Loader
	snapshot atomic.Pointer[RoutingSnapshot]
}

func NewRegistry(loader Loader) *Registry {
	registry := &Registry{loader: loader}
	registry.snapshot.Store(&RoutingSnapshot{})
	return registry
}

func (r *Registry) Reload(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	rules, err := r.loader.LoadEnabled(ctx)
	if err != nil {
		return err
	}
	compiled, err := CompileEnabled(rules)
	if err != nil {
		return err
	}
	r.publish(compiled)
	return nil
}

func CompileEnabled(rules []Rule) ([]CompiledRule, error) {
	if len(rules) > MaxEnabledRules {
		return nil, invalid("enabled rule limit")
	}
	compiled := make([]CompiledRule, 0, len(rules))
	for _, rule := range rules {
		item, err := Compile(rule)
		if err != nil {
			return nil, err
		}
		compiled = append(compiled, item)
	}
	sort.SliceStable(compiled, func(i, j int) bool {
		if compiled[i].Priority == compiled[j].Priority {
			return compiled[i].CreatedAt.Before(compiled[j].CreatedAt)
		}
		return compiled[i].Priority < compiled[j].Priority
	})
	return compiled, nil
}

func (r *Registry) publish(compiled []CompiledRule) {
	previous := r.snapshot.Load()
	next := &RoutingSnapshot{
		Revision: previous.Revision + 1, Rules: compiled,
		byKey: make(ruleIndex), bySource: make(ruleIndex), byLevel: make(ruleIndex),
	}
	// 按路由键、来源、等级的顺序选一个必要条件。候选仍需完整匹配。
	for i := range compiled {
		all := compiled[i].All
		if !next.byKey.add(i, "route_key", all) &&
			!next.bySource.add(i, "source", all) &&
			!next.byLevel.add(i, "level", all) {
			next.general.add(i)
		}
	}
	r.snapshot.Store(next)
}

func (r *Registry) Snapshot() *RoutingSnapshot { return r.snapshot.Load() }

func (r *Registry) Match(message Message) MatchResult {
	s := r.snapshot.Load()
	return s.Match(message)
}

func (s *RoutingSnapshot) Match(message Message) MatchResult {
	result := MatchResult{MatchedIDs: []string{}, Targets: []Target{}}
	seen := map[targetKey]struct{}{}
	exact, source, level := s.byKey[message.RouteKey], s.bySource[message.Source], s.byLevel[message.Level]
	for word, group := range s.general {
		for mask := group | exact[word] | source[word] | level[word]; mask != 0; mask &= mask - 1 {
			rule := &s.Rules[word*64+bits.TrailingZeros64(mask)]
			if !matches(rule, &message) {
				continue
			}
			result.MatchedIDs = append(result.MatchedIDs, rule.ID)
			for i := range rule.Targets {
				target := &rule.Targets[i]
				if !target.Enabled || target.UnavailableReason != "" {
					continue
				}
				key := targetKey{target.ChannelID, target.TemplateID}
				if _, ok := seen[key]; !ok {
					seen[key] = struct{}{}
					result.Targets = append(result.Targets, *target)
				}
			}
			if rule.StopOnMatch {
				return result
			}
		}
	}
	return result
}
