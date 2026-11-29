package cx

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTTLCacheCoalescesConcurrentLoads(t *testing.T) {
	cache := newTTLCache()
	var calls atomic.Int32
	var wg sync.WaitGroup
	results := make([]int, 16)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			v, err := cacheDo(cache, "k", time.Minute, func() (int, error) {
				calls.Add(1)
				time.Sleep(20 * time.Millisecond)
				return 42, nil
			})
			if err != nil {
				t.Errorf("cacheDo: %v", err)
				return
			}
			results[i] = v
		}(i)
	}
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("loader ran %d times, want 1", got)
	}
	for i, v := range results {
		if v != 42 {
			t.Fatalf("results[%d] = %d, want 42", i, v)
		}
	}
}

func TestTTLCacheExpiresAndInvalidates(t *testing.T) {
	cache := newTTLCache()
	loads := 0
	load := func() (string, error) {
		loads++
		return "v", nil
	}
	if _, err := cacheDo(cache, "a:1", 30*time.Millisecond, load); err != nil {
		t.Fatal(err)
	}
	if _, err := cacheDo(cache, "a:1", 30*time.Millisecond, load); err != nil {
		t.Fatal(err)
	}
	if loads != 1 {
		t.Fatalf("cached value reloaded: %d", loads)
	}
	time.Sleep(40 * time.Millisecond)
	if _, err := cacheDo(cache, "a:1", time.Minute, load); err != nil {
		t.Fatal(err)
	}
	if loads != 2 {
		t.Fatalf("expired value was not reloaded: %d", loads)
	}
	cache.invalidate("a:")
	if _, err := cacheDo(cache, "a:1", time.Minute, load); err != nil {
		t.Fatal(err)
	}
	if loads != 3 {
		t.Fatalf("invalidate did not drop the entry: %d", loads)
	}
}
