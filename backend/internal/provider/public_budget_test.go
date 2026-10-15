package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

func TestPublicBudgetsBoundRandomMissesPaidFallbackAndFanout(t *testing.T) {
	var b publicBudget
	for i := 0; i < 30; i++ {
		if err := b.take(WithPublicBudget(context.Background()), true); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.take(WithPublicBudget(context.Background()), true); !errors.Is(err, ErrPublicBudget) {
		t.Fatal("paid requests unbounded", err)
	}
	b = publicBudget{}
	for i := 0; i < 600; i++ {
		if err := b.take(WithPublicBudget(context.Background()), false); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.take(WithPublicBudget(context.Background()), false); !errors.Is(err, ErrPublicBudget) {
		t.Fatal("rotating requests unbounded", err)
	}
	b = publicBudget{}
	ctx := WithPublicBudget(context.Background())
	for i := 0; i < 64; i++ {
		if err := b.take(ctx, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.take(ctx, false); !errors.Is(err, ErrPublicBudget) {
		t.Fatal("one request fanout unbounded", err)
	}
	if err := b.take(context.Background(), true); err != nil {
		t.Fatal("internal indexing throttled", err)
	}
}

func TestDatumCoalescesAndBrieflyCachesOnlyRealMisses(t *testing.T) {
	var calls atomic.Int32
	var fail atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		time.Sleep(10 * time.Millisecond)
		if fail.Load() {
			w.WriteHeader(503)
		} else {
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	c := New(config.Config{KupoURL: server.URL})
	hash := strings.Repeat("a", 64)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Datum(WithPublicBudget(context.Background()), hash); !errors.Is(err, ErrDatumUnavailable) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("duplicate lookups: %d", calls.Load())
	}
	c.lookupCache.mu.Lock()
	c.lookupCache.entries["datum:"+hash].until = time.Now().Add(-time.Second)
	c.lookupCache.mu.Unlock()
	fail.Store(true)
	for i := 0; i < 2; i++ {
		if _, err := c.Datum(context.Background(), hash); err == nil {
			t.Fatal("provider failure hidden")
		}
	}
	// 503s have bounded transport retries, but must never become a cached miss.
	if calls.Load() <= 2 {
		t.Fatal("transport failure cached as absence")
	}
}

func TestRawHoldingsAvoidDatumAndScriptHydration(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if !strings.HasPrefix(r.URL.Path, "/matches/") {
			t.Error("unexpected hydration", r.URL.Path)
		}
		rows := []map[string]any{}
		for i := 0; i < 200; i++ {
			rows = append(rows, map[string]any{"transaction_id": fmt.Sprintf("%064x", i+1), "output_index": 0, "address": "fixture", "datum_hash": strings.Repeat("b", 64), "datum_type": "inline", "script_hash": strings.Repeat("c", 56), "value": map[string]any{"coins": 2000000, "assets": map[string]int{}}})
		}
		json.NewEncoder(w).Encode(rows)
	}))
	defer server.Close()
	c := New(config.Config{KupoURL: server.URL})
	rows, err := c.RawUTxOs(WithPublicBudget(context.Background()), "fixture", "")
	if err != nil || len(rows) != 200 || calls.Load() != 1 {
		t.Fatalf("raw lookup: %d %d %v", len(rows), calls.Load(), err)
	}
}
