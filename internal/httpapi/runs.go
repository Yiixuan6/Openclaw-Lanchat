package httpapi

import (
	"context"
	"sync"
)

type runRegistry struct {
	mu      sync.Mutex
	cancels map[string]context.CancelFunc
}

func newRunRegistry() *runRegistry {
	return &runRegistry{cancels: make(map[string]context.CancelFunc)}
}

func (registry *runRegistry) start(parent context.Context, key string) (context.Context, bool) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, exists := registry.cancels[key]; exists {
		return nil, false
	}
	ctx, cancel := context.WithCancel(parent)
	registry.cancels[key] = cancel
	return ctx, true
}

func (registry *runRegistry) finish(key string) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if cancel, exists := registry.cancels[key]; exists {
		cancel()
		delete(registry.cancels, key)
	}
}

func (registry *runRegistry) stop(key string) bool {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	cancel, exists := registry.cancels[key]
	if exists {
		cancel()
	}
	return exists
}

func (registry *runRegistry) active(key string) bool {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	_, exists := registry.cancels[key]
	return exists
}
