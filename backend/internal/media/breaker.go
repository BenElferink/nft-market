package media

import (
	"log/slog"
	"net/http"
	"sync"
	"time"
)

const (
	breakerThreshold = 20
	breakerWindow    = 30 * time.Second
	breakerOpenFor   = 30 * time.Second
)

// breaker trips after breakerThreshold counted upstream failures inside a
// rolling breakerWindow and then rejects every request for breakerOpenFor
// without contacting the upstream. When the open period ends it simply
// re-closes (no half-open probe: a still-failing upstream re-trips it after
// another 20 failures), which keeps it free of in-flight probe bookkeeping.
// The zero value is ready; now is injectable for tests.
type breaker struct {
	now func() time.Time

	mu        sync.Mutex
	failures  []time.Time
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
	b.openUntil, b.failures = time.Time{}, nil
	slog.Warn("media upstream breaker closed", "upstream", name, "state", "closed")
	return true
}

// failed records one counted failure and returns the breaker state afterwards.
func (b *breaker) failed(name string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.openUntil.IsZero() {
		return "open" // late result of a request admitted before it opened
	}
	now := b.clock()
	kept := b.failures[:0]
	for _, at := range b.failures {
		if now.Sub(at) < breakerWindow {
			kept = append(kept, at)
		}
	}
	b.failures = append(kept, now)
	if len(b.failures) < breakerThreshold {
		return "closed"
	}
	b.openUntil, b.failures = now.Add(breakerOpenFor), nil
	slog.Warn("media upstream breaker opened", "upstream", name, "state", "open")
	return "open"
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
// whether it counts toward the breaker. 404s and client cancellations never do.
func failureClass(kind string, status int) (class string, counted bool) {
	switch kind {
	case "timeout", "network", "body":
		return kind, true
	case "status":
		switch {
		case status == http.StatusTooManyRequests:
			return "429", true
		case status == http.StatusForbidden:
			return "403", true
		case status >= 500:
			return "5xx", true
		}
	}
	return "other", false
}

// recordFailure logs one sanitized line (fixed message; no URL, CID, unit,
// query, token, header or key) and feeds the breaker.
func (b *breaker) recordFailure(name, kind string, status int) {
	class, counted := failureClass(kind, status)
	state := b.state()
	if counted {
		state = b.failed(name)
	}
	slog.Warn("media upstream failure", "upstream", name, "class", class, "state", state)
}
