package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// The owner endpoint answers with an owner, "no holder", or a typed unknown
// (reason "unavailable"), never a 5xx (#373). Results are shared for a short
// time and a recent result stands in when a fresh lookup fails.
const (
	ownerFresh         = 15 * time.Second
	ownerStaleIfError  = 10 * time.Minute
	ownerLookupTimeout = 15 * time.Second
	maxOwnerEntries    = 20000
)

type ownerEntry struct {
	doc store.Document
	at  time.Time
}

type ownerCache struct {
	mu      sync.Mutex
	entries map[string]ownerEntry
	now     func() time.Time
}

func (c *ownerCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *ownerCache) get(unit string, within time.Duration) (store.Document, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[unit]
	if !ok || c.clock().Sub(e.at) >= within {
		return nil, false
	}
	return e.doc, true
}

func (c *ownerCache) put(unit string, doc store.Document) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]ownerEntry)
	}
	now := c.clock()
	if len(c.entries) >= maxOwnerEntries {
		for k, e := range c.entries {
			if now.Sub(e.at) >= ownerStaleIfError || len(c.entries) >= maxOwnerEntries {
				delete(c.entries, k)
			}
			if len(c.entries) < maxOwnerEntries*9/10 {
				break
			}
		}
	}
	c.entries[unit] = ownerEntry{doc, now}
}

func ownerUnavailable() store.Document {
	return store.Document{"address": nil, "stakeAddress": nil, "reason": "unavailable"}
}

func (s *Server) owner(r *http.Request) (any, error) {
	u, err := assetUnit(r)
	if err != nil {
		return nil, err
	}
	if doc, ok := s.owners.get(u, ownerFresh); ok {
		return doc, nil
	}
	// One lookup per unit at a time, detached from any one caller so a client
	// leaving does not fail the others waiting on it.
	result := s.ownerFlight.DoChan(u, func() (doc any, err error) {
		// DoChan re-panics on a goroutine nothing recovers, which would stop the
		// API; a decoder panic on attacker-placed venue data becomes an error.
		defer func() {
			if recover() != nil {
				doc, err = nil, errors.New("owner lookup panicked")
			}
		}()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), ownerLookupTimeout)
		defer cancel()
		found, err := s.lookupOwner(ctx, u)
		if err == nil {
			s.owners.put(u, found)
		}
		return found, err
	})
	select {
	case res := <-result:
		if res.Err == nil {
			return res.Val.(store.Document), nil
		}
		if doc, ok := s.owners.get(u, ownerStaleIfError); ok {
			return doc, nil
		}
		slog.Warn("owner lookup unavailable", "unit", u, "error", res.Err)
		return ownerUnavailable(), nil
	case <-r.Context().Done():
		if doc, ok := s.owners.get(u, ownerStaleIfError); ok {
			return doc, nil
		}
		return ownerUnavailable(), nil
	}
}
