package api

import (
	"container/list"
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/media"
	"github.com/benelferink/nft-market/backend/internal/nftcdn"
	"github.com/benelferink/nft-market/backend/internal/store"
)

const (
	assetMediaPrefix   = "/ipfs/asset/"
	assetMediaOrigin   = "https://aggro.pro"
	assetGateEntries   = 50000
	assetGateTTL       = 10 * time.Minute
	assetLookupTimeout = 2 * time.Second
)

// AssetGate is the catalogue lookup behind /ipfs/asset. The API database pool
// holds two connections, so verdicts, including negative ones, are cached.
type AssetGate func(ctx context.Context, unit string) (store.AssetImage, error)

// assetImage serves catalogued NFT images through the server-side nftcdn
// signer. The browser only ever sees this API; signed upstream URLs, the key
// and the upstream host never reach a response, header, log or error.
func (s *Server) assetImage(proxy *media.AssetProxy) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
		if s.hotlinkBlocked(w, r, true) || !s.admitMedia(w, r) {
			return
		}
		unit := strings.ToLower(r.PathValue("unit"))
		variant := r.PathValue("variant")
		if !cardano.Unit.MatchString(unit) || !nftcdn.ValidVariant(variant) {
			mediaStatus(w, r, 404)
			return
		}
		if _, ok := nftcdn.Fingerprint(unit); !ok { // CIP-68 reference tokens
			mediaStatus(w, r, 404)
			return
		}
		if crawlerBlocked(w, r) {
			return
		}
		if s.NFTCDN == nil {
			mediaStatus(w, r, 503)
			return
		}
		verdict, err := s.assetVerdict(r.Context(), unit)
		if err != nil {
			mediaStatus(w, r, 503)
			return
		}
		if !verdict.Listed {
			mediaStatus(w, r, 404)
			return
		}
		upstream, ok := s.NFTCDN.AssetURL(unit, variant, verdict.GIF)
		if !ok {
			mediaStatus(w, r, 404)
			return
		}
		proxy.Serve(w, r, upstream)
	}
}

// assetVerdict answers from the cache or one deduplicated lookup. Cold units
// are coalesced per unit, serialized to one database query at a time, and each
// lookup has its own 2 second budget independent of any single client.
func (s *Server) assetVerdict(ctx context.Context, unit string) (store.AssetImage, error) {
	return s.cachedAssetLookup(&s.assetGate, "i:"+unit, unit, func() AssetGate {
		if s.AssetGate != nil {
			return s.AssetGate
		}
		if s.DB == nil {
			return nil
		}
		return s.DB.AssetImageGate
	})
}

// cachedAssetLookup is the shared cache, singleflight and serialization behind
// both asset routes. key separates the flight groups; cache separates verdicts.
func (s *Server) cachedAssetLookup(cache *assetGateCache, key, unit string, pick func() AssetGate) (store.AssetImage, error) {
	if v, ok := cache.get(unit); ok {
		return v, nil
	}
	result, err, _ := s.assetFlight.Do(key, func() (any, error) {
		if v, ok := cache.get(unit); ok {
			return v, nil
		}
		lookupCtx, cancel := context.WithTimeout(context.Background(), assetLookupTimeout)
		defer cancel()
		s.assetSemOnce.Do(func() { s.assetSem = make(chan struct{}, 1) })
		select {
		case s.assetSem <- struct{}{}:
			defer func() { <-s.assetSem }()
		case <-lookupCtx.Done():
			return nil, lookupCtx.Err()
		}
		lookup := pick()
		if lookup == nil {
			return nil, context.Canceled
		}
		v, err := lookup(lookupCtx, unit)
		if err != nil {
			return nil, err // never cached
		}
		cache.put(unit, v)
		return v, nil
	})
	if err != nil {
		return store.AssetImage{}, err
	}
	return result.(store.AssetImage), nil
}

// mediaStatus writes a bodiless-cache plain-text status for media routes.
func mediaStatus(w http.ResponseWriter, r *http.Request, status int) {
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("CDN-Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(http.StatusText(status) + "\n"))
	}
}

// assetGateCache is a fixed-size LRU with a hard TTL. The zero value is ready.
type assetGateCache struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	order   *list.List
	now     func() time.Time
}

type assetGateEntry struct {
	unit    string
	value   store.AssetImage
	expires time.Time
}

func (c *assetGateCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *assetGateCache) get(unit string) (store.AssetImage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[unit]
	if !ok {
		return store.AssetImage{}, false
	}
	e := el.Value.(*assetGateEntry)
	if !c.clock().Before(e.expires) {
		c.order.Remove(el)
		delete(c.entries, unit)
		return store.AssetImage{}, false
	}
	c.order.MoveToFront(el)
	return e.value, true
}

func (c *assetGateCache) put(unit string, value store.AssetImage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries, c.order = map[string]*list.Element{}, list.New()
	}
	expires := c.clock().Add(assetGateTTL)
	if el, ok := c.entries[unit]; ok {
		*el.Value.(*assetGateEntry) = assetGateEntry{unit, value, expires}
		c.order.MoveToFront(el)
		return
	}
	c.entries[unit] = c.order.PushFront(&assetGateEntry{unit, value, expires})
	for c.order.Len() > assetGateEntries {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.entries, oldest.Value.(*assetGateEntry).unit)
	}
}
