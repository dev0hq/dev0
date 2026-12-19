package registry

import (
	"fmt"
	"sort"
	"sync"
)

// Registry is a minimal, thread-safe extension registry shared across
// db drivers, git host providers, runtime detectors, log parsers, and share tunnels.
type Registry[T any] struct {
	mu    sync.RWMutex
	items map[string]T
}

// New constructs an empty Registry.
func New[T any]() *Registry[T] {
	return &Registry[T]{items: make(map[string]T)}
}

// Register adds or replaces a provider by unique key.
func (r *Registry[T]) Register(key string, item T) error {
	if key == "" {
		return fmt.Errorf("registry key cannot be empty")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[key] = item
	return nil
}

// Get retrieves a registered provider by key.
func (r *Registry[T]) Get(key string) (T, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.items[key]
	return v, ok
}

// Keys returns all registered provider keys in sorted order.
func (r *Registry[T]) Keys() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	keys := make([]string, 0, len(r.items))
	for k := range r.items {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
