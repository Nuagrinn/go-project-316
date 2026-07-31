package crawler

import (
	"context"
	"sync"
)

type cachedResult[T any] struct {
	mu     sync.Mutex
	values map[string]T
	calls  map[string]*cacheCall[T]
}

type cacheCall[T any] struct {
	done  chan struct{}
	value T
}

func newCachedResult[T any]() *cachedResult[T] {
	return &cachedResult[T]{
		values: make(map[string]T),
		calls:  make(map[string]*cacheCall[T]),
	}
}

func (cache *cachedResult[T]) Get(ctx context.Context, key string, load func() T) (T, bool) {
	var zero T

	cache.mu.Lock()
	if value, ok := cache.values[key]; ok {
		cache.mu.Unlock()

		return value, true
	}
	if call, ok := cache.calls[key]; ok {
		cache.mu.Unlock()

		select {
		case <-ctx.Done():
			return zero, false
		case <-call.done:
			return call.value, true
		}
	}

	call := &cacheCall[T]{done: make(chan struct{})}
	cache.calls[key] = call
	cache.mu.Unlock()

	value := load()

	cache.mu.Lock()
	call.value = value
	cache.values[key] = value
	delete(cache.calls, key)
	close(call.done)
	cache.mu.Unlock()

	return value, true
}
