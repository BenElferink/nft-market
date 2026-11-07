package provider

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type publicWorkKey struct{}
type publicWork struct {
	left       atomic.Int64
	remoteGate chan struct{}
}

// Public work cannot consume an unbounded number of upstream calls by rotating
// addresses/hashes. Internal indexer contexts keep their existing scheduling.
func WithPublicBudget(ctx context.Context) context.Context {
	return WithPublicBudgetLimit(ctx, 64)
}

// WithPublicBudgetLimit transfers a bounded public request allowance into a
// broker operation. It never creates more work than the original request held.
func WithPublicBudgetLimit(ctx context.Context, limit int64) context.Context {
	work := &publicWork{remoteGate: make(chan struct{}, 1)}
	work.remoteGate <- struct{}{}
	work.left.Store(max(0, min(64, limit)))
	return context.WithValue(ctx, publicWorkKey{}, work)
}

func PublicBudgetRemaining(ctx context.Context) int64 {
	work, _ := ctx.Value(publicWorkKey{}).(*publicWork)
	if work == nil {
		return 64
	}
	return max(0, work.left.Load())
}

// ReserveRemoteBudget reserves the remaining request allowance atomically.
// Concurrent operations wait with cancellation rather than multiplying budget
// or rejecting supported parallel datum hydration. The caller must finish the
// reservation, including with zero unused work on an ambiguous transport error.
func ReserveRemoteBudget(ctx context.Context) (int64, func(int64)) {
	work, _ := ctx.Value(publicWorkKey{}).(*publicWork)
	if work == nil {
		return 64, func(int64) {}
	}
	select {
	case <-ctx.Done():
		return 0, func(int64) {}
	case <-work.remoteGate:
	}
	reserved := max(0, work.left.Swap(0))
	var once sync.Once
	return reserved, func(unused int64) {
		once.Do(func() {
			work.left.Add(max(0, min(reserved, unused)))
			work.remoteGate <- struct{}{}
		})
	}
}

var ErrPublicBudget = errors.New("public provider work budget exhausted")

type publicBudget struct {
	mu          sync.Mutex
	minute      int64
	calls, paid int
	active      atomic.Int32
}

func (b *publicBudget) take(ctx context.Context, paid bool) error {
	work, _ := ctx.Value(publicWorkKey{}).(*publicWork)
	if work == nil {
		return nil
	}
	weight := int64(1)
	if paid {
		weight = 4
	}
	if work.left.Add(-weight) < 0 {
		return ErrPublicBudget
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	minute := time.Now().Unix() / 60
	if minute != b.minute {
		b.minute = minute
		b.calls = 0
		b.paid = 0
	}
	if b.calls+int(weight) > 600 || (paid && b.paid >= 30) {
		return ErrPublicBudget
	}
	b.calls += int(weight)
	if paid {
		b.paid++
	}
	return nil
}

type cachedLookup struct {
	done  chan struct{}
	value any
	err   error
	until time.Time
	bytes int
}
type lookupCache struct {
	mu      sync.Mutex
	entries map[string]*cachedLookup
	bytes   int
}

func (cache *lookupCache) get(ctx context.Context, key string, load func() (any, int, error)) (any, error) {
	cache.mu.Lock()
	if cache.entries == nil {
		cache.entries = map[string]*cachedLookup{}
	}
	now := time.Now()
	if entry := cache.entries[key]; entry != nil {
		select {
		case <-entry.done:
			if now.Before(entry.until) {
				cache.mu.Unlock()
				return entry.value, entry.err
			}
			delete(cache.entries, key)
			cache.bytes -= entry.bytes
		default:
			cache.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-entry.done:
				return entry.value, entry.err
			}
		}
	}
	for k, entry := range cache.entries {
		if len(cache.entries) < 256 && cache.bytes < 8*1024*1024 {
			break
		}
		select {
		case <-entry.done:
			delete(cache.entries, k)
			cache.bytes -= entry.bytes
		default:
		}
	}
	if len(cache.entries) >= 256 {
		cache.mu.Unlock()
		return nil, ErrPublicBudget
	}
	entry := &cachedLookup{done: make(chan struct{})}
	cache.entries[key] = entry
	cache.mu.Unlock()
	value, size, err := load()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	entry.value, entry.err, entry.bytes = value, err, size
	var status HTTPError
	missing := errors.Is(err, ErrDatumUnavailable) || (errors.As(err, &status) && status.Status == http.StatusNotFound)
	if err == nil && size <= 200000 && cache.bytes+size <= 8*1024*1024 {
		entry.until = time.Now().Add(5 * time.Minute)
		cache.bytes += size
	} else if missing && ctx.Value(publicWorkKey{}) != nil {
		entry.until = time.Now().Add(5 * time.Second)
		entry.bytes = 0
	} else {
		delete(cache.entries, key)
		entry.bytes = 0
	}
	close(entry.done)
	return value, err
}
