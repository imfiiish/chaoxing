package cx

import (
	"strings"
	"sync"
	"time"
)

// ttlCache is a tiny in-memory TTL cache with request coalescing. Concurrent
// callers asking for the same key share one in-flight load, which keeps the
// dashboard from firing several identical scrapes when a tab is opened twice.
type ttlCache struct {
	mu      sync.Mutex
	entries map[string]ttlEntry
	calls   map[string]*ttlCall
}

type ttlEntry struct {
	expires time.Time
	value   any
}

type ttlCall struct {
	done  chan struct{}
	value any
	err   error
}

func newTTLCache() *ttlCache {
	return &ttlCache{
		entries: map[string]ttlEntry{},
		calls:   map[string]*ttlCall{},
	}
}

// getOrLoad returns a cached value or loads it once. Errors are never cached.
func (c *ttlCache) getOrLoad(key string, ttl time.Duration, fn func() (any, error)) (any, error) {
	c.mu.Lock()
	if e, ok := c.entries[key]; ok && time.Now().Before(e.expires) {
		c.mu.Unlock()
		return e.value, nil
	}
	if call, ok := c.calls[key]; ok {
		c.mu.Unlock()
		<-call.done
		return call.value, call.err
	}
	call := &ttlCall{done: make(chan struct{})}
	c.calls[key] = call
	c.mu.Unlock()

	value, err := fn()

	c.mu.Lock()
	if err == nil {
		c.entries[key] = ttlEntry{expires: time.Now().Add(ttl), value: value}
	}
	call.value, call.err = value, err
	delete(c.calls, key)
	c.mu.Unlock()
	close(call.done)
	return value, err
}

// invalidate drops every entry whose key starts with prefix.
func (c *ttlCache) invalidate(prefix string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if prefix == "" {
		c.entries = map[string]ttlEntry{}
		return
	}
	for key := range c.entries {
		if strings.HasPrefix(key, prefix) {
			delete(c.entries, key)
		}
	}
}

// cacheDo is the typed wrapper around ttlCache.getOrLoad.
func cacheDo[T any](cache *ttlCache, key string, ttl time.Duration, fn func() (T, error)) (T, error) {
	var zero T
	if cache == nil {
		return fn()
	}
	value, err := cache.getOrLoad(key, ttl, func() (any, error) {
		return fn()
	})
	if err != nil {
		return zero, err
	}
	typed, ok := value.(T)
	if !ok {
		return zero, errCacheType
	}
	return typed, nil
}

var errCacheType = &cacheTypeError{}

type cacheTypeError struct{}

func (*cacheTypeError) Error() string { return "缓存类型不匹配" }
