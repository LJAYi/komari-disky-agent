package extensions

import (
	"fmt"
	"sort"
	"sync"
)

// Registry owns the enabled extension provider instances.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]Provider
}

func NewRegistry() *Registry {
	return &Registry{providers: make(map[string]Provider)}
}

func providerKey(d Descriptor) string { return d.Name + "/" + d.Instance }

func (r *Registry) Register(provider Provider) error {
	if provider == nil {
		return fmt.Errorf("provider is nil")
	}
	d := normalizeDescriptor(provider.Descriptor())
	if err := ValidateDescriptor(d); err != nil {
		return err
	}
	key := providerKey(d)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.providers[key]; exists {
		return fmt.Errorf("provider %q is already registered", key)
	}
	r.providers[key] = provider
	return nil
}

func (r *Registry) Providers() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	keys := make([]string, 0, len(r.providers))
	for key := range r.providers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	providers := make([]Provider, 0, len(keys))
	for _, key := range keys {
		providers = append(providers, r.providers[key])
	}
	return providers
}

func (r *Registry) Descriptors() []Descriptor {
	providers := r.Providers()
	descriptors := make([]Descriptor, 0, len(providers))
	for _, provider := range providers {
		descriptors = append(descriptors, normalizeDescriptor(provider.Descriptor()))
	}
	return descriptors
}
