package api

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

var sitemapKey = regexp.MustCompile(`^(collection:[0-9a-f]{56}|asset:[0-9a-f]{56}([0-9a-f]{2}){0,32})$`)

// The ranges query scans every asset (about 16 s over 4M rows), so it is computed off
// the request path: one refresh at a time, kept for sitemapRangesFresh and served
// stale for up to sitemapRangesStale while a refresh runs or fails. Only a cold
// cache makes a request wait, and only until its own deadline.
const (
	sitemapRangesFresh   = 10 * time.Minute
	sitemapRangesStale   = 24 * time.Hour
	sitemapRangesTimeout = 2 * time.Minute
)

type sitemapRangeCache struct {
	mu      sync.Mutex
	rows    []store.Document
	at      time.Time
	loading chan struct{}
	// fetch replaces the database read in tests.
	fetch func(context.Context) ([]store.Document, error)
}

func (s *Server) sitemapRanges(r *http.Request) (any, error) {
	c := &s.sitemapCache
	c.mu.Lock()
	age := time.Since(c.at)
	if c.rows != nil && age < sitemapRangesFresh {
		rows := c.rows
		c.mu.Unlock()
		return store.Document{"ranges": rows}, nil
	}
	if c.loading == nil {
		c.loading = make(chan struct{})
		go s.refreshSitemapRanges(c.loading)
	}
	loading, rows := c.loading, c.rows
	c.mu.Unlock()
	if rows != nil && age < sitemapRangesStale {
		return store.Document{"ranges": rows}, nil
	}
	select {
	case <-loading:
	case <-r.Context().Done():
		return nil, unavailable("Sitemap ranges are being generated; retry shortly.")
	}
	c.mu.Lock()
	rows = c.rows
	c.mu.Unlock()
	if rows == nil {
		return nil, unavailable("Sitemap ranges are unavailable; retry shortly.")
	}
	return store.Document{"ranges": rows}, nil
}

func (s *Server) refreshSitemapRanges(done chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), sitemapRangesTimeout)
	defer cancel()
	c := &s.sitemapCache
	fetch := c.fetch
	if fetch == nil {
		fetch = s.DB.SitemapRanges
	}
	rows, err := fetch(ctx)
	c.mu.Lock()
	if err == nil {
		c.rows, c.at = rows, time.Now()
	}
	c.loading = nil
	c.mu.Unlock()
	close(done)
}

func (s *Server) sitemapPage(r *http.Request) (any, error) {
	after, through := r.URL.Query().Get("after"), r.URL.Query().Get("through")
	if (after != "" && (!sitemapKey.MatchString(after) || strings.SplitN(after, ":", 2)[0] != strings.SplitN(through, ":", 2)[0])) || !sitemapKey.MatchString(through) || after >= through {
		return nil, invalid("Invalid sitemap key range.")
	}
	rows, err := s.DB.SitemapPage(r.Context(), after, through)
	return store.Document{"entries": rows}, err
}
