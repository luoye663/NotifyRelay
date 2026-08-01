package routing

import (
	"context"
	"sort"
	"sync/atomic"
)

type RoutingSnapshot struct {
	Revision int64
	Rules    []CompiledRule
}

type Loader interface {
	LoadEnabled(context.Context) ([]Rule, error)
}

type Registry struct {
	loader   Loader
	snapshot atomic.Pointer[RoutingSnapshot]
}

func NewRegistry(loader Loader) *Registry {
	registry := &Registry{loader: loader}
	registry.snapshot.Store(&RoutingSnapshot{})
	return registry
}

func (r *Registry) Reload(ctx context.Context) error {
	rules, err := r.loader.LoadEnabled(ctx)
	if err != nil {
		return err
	}
	if len(rules) > MaxEnabledRules {
		return invalid("enabled rule limit")
	}
	compiled := make([]CompiledRule, 0, len(rules))
	for _, rule := range rules {
		item, err := Compile(rule)
		if err != nil {
			return err
		}
		compiled = append(compiled, item)
	}
	sort.SliceStable(compiled, func(i, j int) bool {
		if compiled[i].Priority == compiled[j].Priority {
			return compiled[i].CreatedAt.Before(compiled[j].CreatedAt)
		}
		return compiled[i].Priority < compiled[j].Priority
	})
	previous := r.snapshot.Load()
	r.snapshot.Store(&RoutingSnapshot{Revision: previous.Revision + 1, Rules: compiled})
	return nil
}

func (r *Registry) Snapshot() *RoutingSnapshot { return r.snapshot.Load() }

func (r *Registry) Match(message Message) MatchResult {
	return MatchRules(r.snapshot.Load().Rules, message)
}
