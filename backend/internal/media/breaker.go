package media

import (
	"log/slog"
	"net/http"
	"sync"
	"time"
)

const (
	breakerThreshold = 20
	breakerWindow    = 30 // seconds; one ring bucket per second
	breakerOpenFor   = 30 * time.Second
)

type breakerBucket struct {
	sec                int64
	attempts, failures int
}

// breaker protects one upstream from a shared outage. Over a rolling 30 second
// window (30 one-second ring buckets, so memory is constant under any load) it
// counts every call that reached the upstream and the subset that failed in a
// way that says the whole upstream is unhealthy (see failureClass). It opens
// for breakerOpenFor only when the window holds at least breakerThreshold such
// failures AND they are at least half of all attempts, so a few dead objects
// among healthy traffic can never black out the route. While open, requests are
// rejected without contacting the upstream; afterwards it simply re-closes with
// a clean window (no half-open probe). The zero value is ready; now is
// injectable for tests.
type breaker struct {
	now func() time.Time
	// route labels a breaker that guards one route of an upstream apart from
	// the rest ("files"); it adds route=<label> to log lines. A files breaker
	// does not count 403: sub-paths are client-chosen, so a 403 there says
	// nothing about our key.
	route string

	mu        sync.Mutex
	buckets   [breakerWindow]breakerBucket
	openUntil time.Time
}

func (b *breaker) clock() time.Time {
	if b.now != nil {
		return b.now()
	}
	return time.Now()
}

// allow reports whether a request may reach the upstream.
func (b *breaker) allow(name string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.openUntil.IsZero() {
		return true
	}
	if b.clock().Before(b.openUntil) {
		return false
	}
	b.openUntil = time.Time{}
	b.buckets = [breakerWindow]breakerBucket{}
	slog.Warn("media upstream breaker closed", b.attrs(name, "state", "closed")...)
	return true
}

// record notes one attempt that reached the upstream (counted marks a breaker
// failure) and returns the breaker state afterwards.
func (b *breaker) record(name string, counted bool) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.openUntil.IsZero() {
		return "open" // late result of a request admitted before it opened
	}
	now := b.clock()
	sec := now.Unix()
	cell := &b.buckets[((sec%breakerWindow)+breakerWindow)%breakerWindow]
	if cell.sec != sec {
		*cell = breakerBucket{sec: sec}
	}
	cell.attempts++
	if !counted {
		return "closed"
	}
	cell.failures++
	attempts, failures := 0, 0
	for _, c := range b.buckets {
		if c.sec > sec-breakerWindow && c.sec <= sec {
			attempts += c.attempts
			failures += c.failures
		}
	}
	if failures < breakerThreshold || failures*2 < attempts {
		return "closed"
	}
	b.openUntil = now.Add(breakerOpenFor)
	b.buckets = [breakerWindow]breakerBucket{}
	slog.Warn("media upstream breaker opened", b.attrs(name, "state", "open")...)
	return "open"
}

// attrs builds a log attribute list: the upstream, the route label when set, then kv.
func (b *breaker) attrs(name string, kv ...any) []any {
	out := []any{"upstream", name}
	if b.route != "" {
		out = append(out, "route", b.route)
	}
	return append(out, kv...)
}

func (b *breaker) state() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.openUntil.IsZero() && b.clock().Before(b.openUntil) {
		return "open"
	}
	return "closed"
}

// failureClass maps an upstream outcome to a fixed, non-identifying label and
// whether it counts toward the breaker. Only signals of a shared upstream
// problem count: 429, 502, 503 and connection-level network errors, plus 403
// from the signed nftcdn upstream (a 403 there means our key or signature is
// broken for everything; from Pinata it can be per-object). Timeouts, 504,
// early body failures, 404 and client cancellations are per-object or
// per-client and never count, so one dead CID cannot trip the breaker.
func failureClass(name, kind string, status int) (class string, counted bool) {
	switch kind {
	case "timeout", "body":
		return kind, false
	case "network":
		return kind, true
	case "status":
		switch {
		case status == http.StatusTooManyRequests:
			return "429", true
		case status == http.StatusForbidden:
			return "403", name == "asset"
		case status >= 500:
			return "5xx", status == http.StatusBadGateway || status == http.StatusServiceUnavailable
		}
	}
	return "other", false
}

// observe records the outcome of one upstream fetch. err is nil for a success;
// notFound marks an upstream 404 (an attempt, never a failure); cancelled marks
// a client whose context ended, which is logged but is neither an attempt nor a
// failure. The log line has a fixed message and only constant labels, the
// integer upstream status and the fixed failure kind: never a URL, CID, unit,
// query, token, header, key or error text.
func (b *breaker) observe(name string, res upstreamResult, err error, cancelled bool) {
	switch {
	case err == nil || err == errUpstreamNotFound:
		b.record(name, false)
	case cancelled:
		slog.Info("media upstream failure", b.attrs(name, "class", "cancel", "state", b.state(), "kind", res.upstreamFailureKind, "status", res.upstreamStatus)...)
	default:
		class, counted := failureClass(name, res.upstreamFailureKind, res.upstreamStatus)
		if class == "403" && b.route == "files" {
			counted = false
		}
		state := b.record(name, counted)
		slog.Warn("media upstream failure", b.attrs(name, "class", class, "state", state, "kind", res.upstreamFailureKind, "status", res.upstreamStatus)...)
	}
}
