package routing

import (
	"context"
	"sort"
	"sync"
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
	r.snapshot.Store(&RoutingSnapshot{Revision: previous.Revision + 1, Rules: compiled})
}

func (r *Registry) Snapshot() *RoutingSnapshot { return r.snapshot.Load() }

func (r *Registry) Match(message Message) MatchResult {
	return MatchRules(r.snapshot.Load().Rules, message)
}
