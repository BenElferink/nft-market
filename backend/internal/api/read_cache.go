package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// cache-policy.json is also read by API codegen and the offline gateway renderer.
// Other JSON operations remain no-store. Public media/IPFS retain their separate
// bounded delivery policy in internal/media.
//
//go:embed cache-policy.json
var readCachePolicy []byte

// PublicReadCachePolicySHA256 identifies the exact embedded policy bytes used by
// API codegen and the offline gateway plan.
func PublicReadCachePolicySHA256() string {
	sum := sha256.Sum256(readCachePolicy)
	return hex.EncodeToString(sum[:])
}

var anonymousReadPolicies = func() map[string]time.Duration {
	var policy struct {
		SchemaVersion int `json:"schemaVersion"`
		Routes        []struct {
			Method   string `json:"method"`
			Path     string `json:"path"`
			TTL      int    `json:"ttlSeconds"`
			Category string `json:"category"`
		} `json:"routes"`
	}
	decoder := json.NewDecoder(bytes.NewReader(readCachePolicy))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&policy); err != nil || policy.SchemaVersion != 1 {
		panic("Invalid anonymous read cache policy")
	}
	result := make(map[string]time.Duration, len(policy.Routes))
	for _, route := range policy.Routes {
		key := route.Method + " " + route.Path
		if route.Method != "GET" || !strings.HasPrefix(route.Path, "/") || strings.ContainsAny(route.Path, "?* ") || result[key] != 0 ||
			!(route.Category == "market" && route.TTL == 5 || route.Category == "metadata" && route.TTL == 60) {
			panic("Invalid anonymous read cache route")
		}
		result[key] = time.Duration(route.TTL) * time.Second
	}
	return result
}()

func anonymousReadTTL(r *http.Request) time.Duration {
	if r.Method != http.MethodGet || r.ContentLength != 0 || len(r.Header.Values("Cookie")) > 0 || len(r.Header.Values("Authorization")) > 0 ||
		len(r.Header.Values("Range")) > 0 || len(r.Header.Values("If-Match")) > 0 || len(r.Header.Values("If-Unmodified-Since")) > 0 {
		return 0
	}
	// HTTP permits repeated list-valued fields. Header.Get sees only the first
	// field, so inspect every directive before considering a shared response.
	for _, field := range []string{"Cache-Control", "Pragma"} {
		for _, value := range r.Header.Values(field) {
			for _, directive := range strings.Split(value, ",") {
				name, _, _ := strings.Cut(strings.TrimSpace(directive), "=")
				if strings.EqualFold(name, "no-store") || strings.EqualFold(name, "no-cache") {
					return 0
				}
			}
		}
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	// The collection endpoint can fetch signing/ownership authority on demand.
	// Presence, including an empty value, deliberately bypasses shared storage.
	if err != nil || query.Has("ownership") || len(r.URL.RequestURI()) > 32768 {
		return 0
	}
	return anonymousReadPolicies[r.Pattern]
}

type operationResponse struct {
	status     int
	body       []byte
	retryAfter string
	header     http.Header
}

// headed lets an operation add response headers without changing its body
// shape; they are kept with a cached representation.
type headed struct {
	value  any
	header http.Header
}

func (s *Server) operationResponse(r *http.Request, fn operation) operationResponse {
	result, err := fn(r)
	if err != nil {
		status, message, retry := 503, "Service temporarily unavailable.", ""
		var p publicError
		var capacity provider.AdmissionError
		if errors.As(err, &capacity) {
			status, message, retry = 429, "Chain provider is busy; retry after the indicated delay.", strconv.Itoa(capacity.RetryAfterSeconds())
		} else if errors.As(err, &p) {
			status, message = p.Status, p.Message
		} else {
			slog.Error("API operation failed", "path", r.URL.Path, "error", err)
		}
		return operationResponse{status: status, body: append(store.JSON(store.Document{"error": message}), '\n'), retryAfter: retry}
	}
	var extra http.Header
	if h, ok := result.(headed); ok {
		result, extra = h.value, h.header
	}
	projected, err := projectResponse(r.Pattern, result)
	if err != nil {
		slog.Error("API response contract failed", "path", r.URL.Path, "error", err)
		return operationResponse{status: 503, body: []byte("{\"error\":\"Service data is temporarily unavailable.\"}\n")}
	}
	body, err := json.Marshal(projected)
	if err != nil {
		return operationResponse{status: 503, body: []byte("{\"error\":\"Service data is temporarily unavailable.\"}\n")}
	}
	return operationResponse{status: 200, body: append(body, '\n'), header: extra}
}

func writeOperationResponse(w http.ResponseWriter, response operationResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	for name, values := range response.header {
		w.Header()[name] = values
	}
	if response.retryAfter != "" {
		w.Header().Set("Retry-After", response.retryAfter)
	}
	w.WriteHeader(response.status)
	_, _ = w.Write(response.body)
}

const (
	maxReadCacheBytes      = 64 << 20
	maxReadCacheEntryBytes = 1 << 20
	maxReadCacheEntries    = 4096
	maxReadCacheFlights    = 64
	// readFlightTimeout bounds a shared load below the API's 25 s request deadline.
	readFlightTimeout = 20 * time.Second
	// readFlightSlotWait is how long a read waits for a load slot before 503.
	readFlightSlotWait = 5 * time.Second
	// A representation stays available for this long past its expiry, only to
	// answer when its reload fails or the cache is saturated (#373).
	marketStaleIfError   = 2 * time.Minute
	metadataStaleIfError = 10 * time.Minute
)

type readRepresentation struct {
	response         operationResponse
	compressed       []byte
	etag             string
	created, expires time.Time
	ttl              time.Duration
	used             uint64
}

func (r *readRepresentation) size() int { return len(r.response.body) + len(r.compressed) }

func (r *readRepresentation) staleUntil() time.Time {
	if r.response.status != 200 {
		return r.expires
	}
	if r.ttl <= 5*time.Second {
		return r.expires.Add(marketStaleIfError)
	}
	return r.expires.Add(metadataStaleIfError)
}

type readFlight struct {
	done      chan struct{}
	cancel    context.CancelFunc
	waiters   int
	abandoned bool
	value     *readRepresentation
}

type publicReadCache struct {
	mu                                                            sync.Mutex
	entries                                                       map[string]*readRepresentation
	flights                                                       map[string]*readFlight
	bytes                                                         int
	sequence                                                      uint64
	now                                                           func() time.Time // fixed before serving, overridden only by deterministic tests
	freed                                                         chan struct{}    // closed and replaced whenever a load slot frees
	slotWait                                                      time.Duration    // overrides readFlightSlotWait in tests
	hits, misses, coalesced, bypasses, rejected, loads, loadNanos atomic.Uint64
	stale                                                         atomic.Uint64
	lastLog                                                       atomic.Int64
}

// PublicReadCacheStats contains only aggregate counters, never cache keys, paths,
// queries, addresses or credentials. Native CDN metrics cover the gateway tier.
type PublicReadCacheStats struct {
	Hits             uint64 `json:"hits"`
	Misses           uint64 `json:"misses"`
	Coalesced        uint64 `json:"coalesced"`
	Bypasses         uint64 `json:"bypasses"`
	Rejected         uint64 `json:"rejected"`
	Loads            uint64 `json:"loads"`
	LoadMilliseconds uint64 `json:"loadMilliseconds"`
	Entries          int    `json:"entries"`
	Bytes            int    `json:"bytes"`
	InFlight         int    `json:"inFlight"`
	Stale            uint64 `json:"stale"`
}

func (s *Server) PublicReadCacheStats() PublicReadCacheStats {
	c := &s.readCache
	c.mu.Lock()
	entries, size, flights := len(c.entries), c.bytes, len(c.flights)
	c.mu.Unlock()
	return PublicReadCacheStats{c.hits.Load(), c.misses.Load(), c.coalesced.Load(), c.bypasses.Load(), c.rejected.Load(), c.loads.Load(), c.loadNanos.Load() / uint64(time.Millisecond), entries, size, flights, c.stale.Load()}
}
func (c *publicReadCache) time() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (s *Server) serveCachedRead(w http.ResponseWriter, r *http.Request, ttl time.Duration, fn operation) {
	c := &s.readCache
	// Exact escaped path and raw query retain duplicate/order semantics and every
	// filter/cursor. Network, host and Origin isolate immutable release targets
	// and CORS representations. Accept-Encoding is selected after coalescing.
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%t\x00%s\x00%s\x00%s", s.Config.Public.Network, r.TLS != nil, r.Host, r.URL.RequestURI(), r.Header.Get("Origin"))))
	key := hex.EncodeToString(sum[:])
	slotDeadline := c.time().Add(c.flightSlotWait())
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]*readRepresentation)
		c.flights = make(map[string]*readFlight)
	}
	var flight *readFlight
	for {
		now := c.time()
		if cached := c.entries[key]; cached != nil {
			if now.Before(cached.expires) {
				c.sequence++
				cached.used = c.sequence
				c.hits.Add(1)
				c.mu.Unlock()
				writeReadRepresentation(w, r, cached, now)
				s.logReadCacheStats(now)
				return
			}
			if !now.Before(cached.staleUntil()) {
				c.bytes -= cached.size()
				delete(c.entries, key)
			}
		}
		flight = c.flights[key]
		if flight != nil && !flight.abandoned {
			flight.waiters++
			c.coalesced.Add(1)
			break
		}
		if flight == nil && len(c.flights) < maxReadCacheFlights {
			// The flight is shared only while at least one request is waiting. A
			// canceled leader must not cancel other readers; all readers leaving
			// cancels the bounded SQL load. No work is retained merely to warm min0.
			// It ends before the request's own 25 s deadline so a slow load still
			// answers with its error (or a stale copy), never an empty response.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), readFlightTimeout)
			flight = &readFlight{done: make(chan struct{}), cancel: cancel, waiters: 1}
			c.flights[key] = flight
			c.misses.Add(1)
			go s.loadReadRepresentation(key, flight, r.Clone(ctx), ttl, fn)
			break
		}
		// Every load slot is busy (or this key's last flight was abandoned).
		// A stale copy answers at once; otherwise wait a bounded time for a slot
		// instead of refusing the read (#373).
		if stale := c.servableStale(key, now); stale != nil {
			c.mu.Unlock()
			writeReadRepresentation(w, r, stale, now)
			return
		}
		freed := c.released()
		c.mu.Unlock()
		wait := time.NewTimer(slotDeadline.Sub(c.time()))
		select {
		case <-freed:
			wait.Stop()
		case <-wait.C:
			c.rejected.Add(1)
			writeReadBusy(w)
			return
		case <-r.Context().Done():
			wait.Stop()
			writeReadBusy(w)
			return
		}
		c.mu.Lock()
	}
	c.mu.Unlock()
	select {
	case <-r.Context().Done():
		c.mu.Lock()
		flight.waiters--
		if flight.waiters == 0 {
			flight.abandoned = true
			flight.cancel()
		}
		stale := c.servableStale(key, c.time())
		c.mu.Unlock()
		// The client may still be waiting (the request deadline, not a
		// disconnect): always answer, never with an empty 200.
		if stale != nil {
			writeReadRepresentation(w, r, stale, c.time())
		} else {
			writeReadBusy(w)
		}
	case <-flight.done:
		value := flight.value
		if failedRead(value.response.status) {
			c.mu.Lock()
			stale := c.servableStale(key, c.time())
			c.mu.Unlock()
			if stale != nil {
				value = stale
			}
		}
		writeReadRepresentation(w, r, value, c.time())
		s.logReadCacheStats(c.time())
	}
}

// failedRead is a transient failure a stale copy may answer instead.
func failedRead(status int) bool { return status >= 500 || status == http.StatusTooManyRequests }

// servableStale returns the last good representation of key while it may still
// stand in for a failed or busy reload. The caller holds c.mu.
func (c *publicReadCache) servableStale(key string, now time.Time) *readRepresentation {
	cached := c.entries[key]
	if cached == nil || !now.Before(cached.staleUntil()) {
		return nil
	}
	c.stale.Add(1)
	return cached
}

// released returns a channel closed when a load slot frees. The caller holds c.mu.
func (c *publicReadCache) released() chan struct{} {
	if c.freed == nil {
		c.freed = make(chan struct{})
	}
	return c.freed
}

func (c *publicReadCache) flightSlotWait() time.Duration {
	if c.slotWait > 0 {
		return c.slotWait
	}
	return readFlightSlotWait
}

func writeReadBusy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "1")
	respond(w, 503, store.Document{"error": "Public reads are busy; retry shortly."})
}

// net/http recovers request-handler panics; shared loads run on their own
// goroutine and need the same containment to release all waiting requests.
func (s *Server) safeReadResponse(r *http.Request, fn operation) (response operationResponse) {
	defer func() {
		if recover() != nil {
			slog.Error("Public read operation panicked", "path", r.URL.Path)
			response = operationResponse{status: 503, body: []byte("{\"error\":\"Service data is temporarily unavailable.\"}\n")}
		}
	}()
	return s.operationResponse(r, fn)
}

func (s *Server) loadReadRepresentation(key string, flight *readFlight, r *http.Request, ttl time.Duration, fn operation) {
	c := &s.readCache
	started := c.time()
	response := s.safeReadResponse(r, fn)
	now := c.time()
	value := &readRepresentation{response: response, created: now, expires: now.Add(ttl), ttl: ttl}
	if response.status == 200 {
		sum := sha256.Sum256(response.body)
		value.etag = `W/"` + hex.EncodeToString(sum[:]) + `"`
		if len(response.body) >= 1024 && len(response.body) <= maxReadCacheEntryBytes {
			var out bytes.Buffer
			zw, _ := gzip.NewWriterLevel(&out, gzip.BestSpeed)
			_, _ = zw.Write(response.body)
			_ = zw.Close()
			if out.Len() < len(response.body) {
				value.compressed = out.Bytes()
			}
		}
	}
	c.loads.Add(1)
	if elapsed := now.Sub(started); elapsed > 0 {
		c.loadNanos.Add(uint64(elapsed))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if response.status == 200 && r.Context().Err() == nil && !flight.abandoned && value.size() <= maxReadCacheEntryBytes {
		c.sequence++
		value.used = c.sequence
		// Expired entries stay for stale-if-error, so replace this key's entry
		// explicitly: its bytes must not be counted twice.
		if previous := c.entries[key]; previous != nil {
			c.bytes -= previous.size()
			delete(c.entries, key)
		}
		for len(c.entries) >= maxReadCacheEntries || c.bytes+value.size() > maxReadCacheBytes {
			var victim string
			var oldest uint64 = ^uint64(0)
			for k, v := range c.entries {
				if v.used < oldest {
					victim, oldest = k, v.used
				}
			}
			if victim == "" {
				break
			}
			c.bytes -= c.entries[victim].size()
			delete(c.entries, victim)
		}
		c.entries[key] = value
		c.bytes += value.size()
	}
	flight.value = value
	delete(c.flights, key)
	if c.freed != nil {
		close(c.freed)
		c.freed = nil
	}
	close(flight.done)
	flight.cancel()
}

func writeReadRepresentation(w http.ResponseWriter, r *http.Request, value *readRepresentation, now time.Time) {
	if value.response.status != 200 {
		writeOperationResponse(w, value.response)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	for name, values := range value.response.header {
		w.Header()[name] = values
	}
	w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=0, s-maxage=%d, must-revalidate", int(value.ttl/time.Second)))
	// A local hit cannot restart a CDN object's freshness window.
	age := int64(now.Sub(value.created) / time.Second)
	if age < 0 {
		age = 0
	}
	w.Header().Set("Age", strconv.FormatInt(age, 10))
	w.Header().Set("Date", value.created.UTC().Format(http.TimeFormat))
	w.Header().Set("ETag", value.etag)
	w.Header().Set("Vary", "Origin, Accept-Encoding")
	if etagMatches(strings.Join(r.Header.Values("If-None-Match"), ","), value.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := value.response.body
	if len(value.compressed) > 0 && acceptsGzip(strings.Join(r.Header.Values("Accept-Encoding"), ",")) {
		body = value.compressed
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(200)
	_, _ = w.Write(body)
}
func etagMatches(raw, etag string) bool {
	for _, tag := range strings.Split(raw, ",") {
		tag = strings.TrimSpace(tag)
		if tag == "*" || strings.TrimPrefix(tag, "W/") == strings.TrimPrefix(etag, "W/") {
			return true
		}
	}
	return false
}
func acceptsGzip(raw string) bool {
	wildcard := false
	for _, part := range strings.Split(raw, ",") {
		pieces := strings.Split(part, ";")
		name := strings.ToLower(strings.TrimSpace(pieces[0]))
		q := 1.0
		for _, parameter := range pieces[1:] {
			key, value, ok := strings.Cut(strings.TrimSpace(parameter), "=")
			if strings.EqualFold(key, "q") {
				var err error
				q, err = strconv.ParseFloat(value, 64)
				if !ok || err != nil || q < 0 || q > 1 {
					q = 0
				}
			}
		}
		if name == "gzip" {
			return q > 0
		}
		if name == "*" {
			wildcard = q > 0
		}
	}
	return wildcard
}
func (s *Server) logReadCacheStats(now time.Time) {
	c := &s.readCache
	previous := c.lastLog.Load()
	if now.Unix()-previous < 60 || !c.lastLog.CompareAndSwap(previous, now.Unix()) {
		return
	}
	slog.Info("Public read cache aggregates", "metrics", s.PublicReadCacheStats())
}
