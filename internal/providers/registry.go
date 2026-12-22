package providers

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

var ErrProviderNotFound = errors.New("provider type not found")

type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
	version   uint64
}

func NewRegistry() *Registry {
	return &Registry{providers: make(map[string]Provider)}
}

func (r *Registry) Register(provider Provider) error {
	if provider == nil {
		return errors.New("provider is required")
	}
	definition := provider.Definition()
	if provider.Type() == "" || definition.Type == "" || provider.Type() != definition.Type {
		return errors.New("provider type must be non-empty and match its definition")
	}
	if err := ValidateDefinition(definition); err != nil {
		return fmt.Errorf("provider %q: %w", provider.Type(), err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.providers[provider.Type()]; exists {
		return fmt.Errorf("duplicate provider type %q", provider.Type())
	}
	r.providers[provider.Type()] = provider
	r.version++
	return nil
}

func (r *Registry) Provider(providerType string) (Provider, error) {
	p, _, err := r.Snapshot(providerType)
	return p, err
}

// Snapshot 在同一把读锁内获取实现与版本，代理或私网策略热更新后使旧配置缓存失效。
func (r *Registry) Snapshot(providerType string) (Provider, uint64, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	provider, ok := r.providers[providerType]
	if !ok {
		return nil, 0, ErrProviderNotFound
	}
	return provider, r.version, nil
}

func (r *Registry) Definitions() []ProviderDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := make([]ProviderDefinition, 0, len(r.providers))
	for _, provider := range r.providers {
		items = append(items, provider.Definition())
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Type < items[j].Type })
	return items
}

// Replace swaps providers in place so long-lived services share new runtime configuration.
func (r *Registry) Replace(source *Registry) {
	source.mu.RLock()
	items := make(map[string]Provider, len(source.providers))
	for providerType, provider := range source.providers {
		items[providerType] = provider
	}
	source.mu.RUnlock()
	r.mu.Lock()
	r.providers = items
	r.version++
	r.mu.Unlock()
}
