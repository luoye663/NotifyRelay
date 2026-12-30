package routing

import (
	"context"
	"math/bits"
	"sort"
	"sync"
	"sync/atomic"
)

// 位序就是排序后的规则顺序。合并通用规则和精确键候选后仍按优先级检查 stop_on_match。
type ruleMask [(MaxEnabledRules + 63) / 64]uint64

func (m *ruleMask) add(i int) { m[i/64] |= 1 << (i % 64) }

type RoutingSnapshot struct {
	general  ruleMask
	byKey    map[string]ruleMask
	Revision int64
	Rules    []CompiledRule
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
	next := &RoutingSnapshot{Revision: previous.Revision + 1, Rules: compiled, byKey: make(map[string]ruleMask)}
rules:
	for i := range compiled {
		// 只有 all 中的等值条件是必需条件。any、none 仍走通用路径。
		for _, c := range compiled[i].All {
			if c.Field == "route_key" && c.Op == "eq" {
				key := c.Value.(string)
				mask := next.byKey[key]
				mask.add(i)
				next.byKey[key] = mask
				continue rules
			}
		}
		next.general.add(i)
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
	exact := s.byKey[message.RouteKey]
	for word, group := range s.general {
		for mask := group | exact[word]; mask != 0; mask &= mask - 1 {
			rule := &s.Rules[word*64+bits.TrailingZeros64(mask)]
			if !matches(rule, message) {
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
