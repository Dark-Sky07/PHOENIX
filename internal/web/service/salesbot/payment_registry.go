package salesbot

import (
	"sort"
	"strings"
	"sync"
)

// PaymentProviderRegistry stores opt-in PaymentProvider implementations by name.
type PaymentProviderRegistry struct {
	mu        sync.RWMutex
	providers map[string]PaymentProvider
}

// NewPaymentProviderRegistry constructs an empty provider registry.
func NewPaymentProviderRegistry() *PaymentProviderRegistry {
	return &PaymentProviderRegistry{
		providers: make(map[string]PaymentProvider),
	}
}

// Register adds or replaces a named payment provider.
func (r *PaymentProviderRegistry) Register(p PaymentProvider) {
	if r == nil || p == nil {
		return
	}
	name := strings.ToLower(strings.TrimSpace(p.ProviderName()))
	if name == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[name] = p
}

// Get retrieves a registered payment provider by name.
func (r *PaymentProviderRegistry) Get(name string) (PaymentProvider, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[strings.ToLower(strings.TrimSpace(name))]
	return p, ok
}

// List returns sorted names of all registered payment providers.
func (r *PaymentProviderRegistry) List() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.providers))
	for k := range r.providers {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}
