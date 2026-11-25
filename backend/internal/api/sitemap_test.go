package api

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestSitemapRejectsInvalidRangesBeforeDatabase(t *testing.T) {
	s := Server{}
	for _, query := range []string{"", "through=asset:invalid", "through=asset:" + strings.Repeat("a", 57), "after=collection:" + strings.Repeat("a", 56) + "&through=asset:" + strings.Repeat("b", 56), "after=asset:" + strings.Repeat("b", 56) + "&through=asset:" + strings.Repeat("a", 56)} {
		if _, err := s.sitemapPage(httptest.NewRequest("GET", "/sitemap/page?"+query, nil)); err == nil {
			t.Fatalf("accepted %s", query)
		}
	}
}

func TestSitemapRangesAreCachedAndServedStaleWhenRefreshFails(t *testing.T) {
	var calls atomic.Int32
	fail := atomic.Bool{}
	s := Server{}
	s.sitemapCache.fetch = func(context.Context) ([]store.Document, error) {
		calls.Add(1)
		if fail.Load() {
			return nil, errors.New("deadline exceeded")
		}
		return []store.Document{{"after": "", "through": "asset:" + strings.Repeat("f", 56)}}, nil
	}
	get := func() (any, error) { return s.sitemapRanges(httptest.NewRequest("GET", "/sitemap/ranges", nil)) }
	if out, err := get(); err != nil || len(out.(store.Document)["ranges"].([]store.Document)) != 1 {
		t.Fatalf("cold: %v %v", out, err)
	}
	if _, err := get(); err != nil || calls.Load() != 1 {
		t.Fatalf("fresh cache recomputed: %d %v", calls.Load(), err)
	}
	fail.Store(true)
	s.sitemapCache.mu.Lock()
	s.sitemapCache.at = time.Now().Add(-time.Hour)
	s.sitemapCache.mu.Unlock()
	if out, err := get(); err != nil || len(out.(store.Document)["ranges"].([]store.Document)) != 1 {
		t.Fatalf("stale ranges not served: %v %v", out, err)
	}
	// A cold cache whose refresh fails is unavailable, never an empty index.
	cold := Server{}
	cold.sitemapCache.fetch = func(context.Context) ([]store.Document, error) { return nil, errors.New("down") }
	if _, err := cold.sitemapRanges(httptest.NewRequest("GET", "/sitemap/ranges", nil)); err == nil {
		t.Fatal("served an empty index after a failed refresh")
	}
}
