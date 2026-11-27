package provider

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
)

type AdmissionClass int16

const (
	AdmissionIngestion AdmissionClass = iota
	AdmissionTransaction
	AdmissionStartup
	AdmissionBatch
	AdmissionPublic
)

type admissionClassKey struct{}

func WithAdmissionClass(ctx context.Context, class AdmissionClass) context.Context {
	return context.WithValue(ctx, admissionClassKey{}, class)
}

type sessionWaitKey struct{}

// WithSessionWait caps how long AcquireProviderSession may queue for a shared
// session, both locally and as the SQL waiter's own expiry. Optional work (the
// native discovery prefetch) uses it so a slot still busy after a bounded wait
// is a skip, never a long place in the queue ahead of later required waiters.
// A cap can only shorten the configured wait.
func WithSessionWait(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, sessionWaitKey{}, d)
}

func admissionClass(ctx context.Context) AdmissionClass {
	if c, ok := ctx.Value(admissionClassKey{}).(AdmissionClass); ok && c >= AdmissionIngestion && c <= AdmissionPublic {
		return c
	}
	if ctx.Value(publicWorkKey{}) != nil {
		return AdmissionPublic
	}
	return AdmissionTransaction
}

var ErrAdmissionUnavailable = errors.New("shared provider admission unavailable")
var ErrAdmissionLeaseLost = errors.New("provider session turn ended; reconnect from committed progress")

// AdmissionError carries only a bounded retry delay, never provider identity or
// database text. Rejected durable requests are not automatically replayed.
type AdmissionError struct{ RetryAfter time.Duration }

// Admission failures belong to the shared port, so a schema/outage fallback
// must preserve them rather than turn capacity into a different provider call.
func isAdmissionFailure(err error) bool {
	var capacity AdmissionError
	return errors.As(err, &capacity) || errors.Is(err, ErrAdmissionUnavailable) || errors.Is(err, ErrAdmissionLeaseLost)
}

func (e AdmissionError) Error() string { return "provider capacity is temporarily unavailable" }
func (e AdmissionError) Unwrap() error { return HTTPError{http.StatusTooManyRequests} }
func (e AdmissionError) RetryAfterSeconds() int {
	return max(1, min(60, int((e.RetryAfter+time.Second-1)/time.Second)))
}

type AdmissionStore interface {
	ReserveProviderRequest(context.Context, store.AdmissionPort, int16, int) (store.AdmissionDecision, error)
	ProviderSession(context.Context, string, store.ProviderSessionRequest) (store.ProviderSessionDecision, error)
	RecordProviderMetric(context.Context, store.AdmissionPort, string, int) error
	ProviderCooldown(context.Context, store.AdmissionPort, time.Duration) error
}

// Stream accounting is an optional capability so unrelated admission clients
// retain their interface. Native ingestion requires it and fails closed when absent.
type streamFrameStore interface {
	RecordProviderStreamFrame(context.Context, store.ProviderSessionRequest) (bool, error)
}

// Outcomes carry fixed categories and the current owner/token, never provider
// endpoints, credentials or upstream error bodies.
type sessionOutcomeStore interface {
	ProviderSessionOutcome(context.Context, store.ProviderSessionRequest, string) error
}

// AdmissionRetryDelay identifies dependency failures that should defer durable
// work without spending its poison-job retry budget. It does not authorize
// replaying a transaction whose submission outcome is unknown.
func AdmissionRetryDelay(err error) (time.Duration, bool) {
	var capacity AdmissionError
	if errors.As(err, &capacity) {
		return max(time.Second, min(5*time.Minute, capacity.RetryAfter)), true
	}
	if errors.Is(err, ErrAdmissionUnavailable) || errors.Is(err, ErrAdmissionLeaseLost) {
		return 30 * time.Second, true
	}
	return 0, false
}

func (c *Client) ConfigureAdmission(db *store.DB) {
	if db == nil {
		c.Admission = nil
		return
	}
	c.Admission = db
}
func (c *Client) admissionPort(name string) (store.AdmissionPort, error) {
	raw := ""
	switch name {
	case "ogmios":
		raw = c.Config.OgmiosURL
	case "kupo":
		raw = c.Config.KupoURL
	case "utxorpc":
		raw = c.Config.UTxORPCURL
	default:
		return store.AdmissionPort{}, ErrAdmissionUnavailable
	}
	origin, err := canonicalProviderOrigin(raw)
	if err != nil {
		return store.AdmissionPort{}, err
	}
	network := c.Config.Public.Network
	if network == "" {
		network = "mainnet"
	}
	sum := sha256.Sum256([]byte(name + "|" + origin))
	return store.AdmissionPort{Network: network, Provider: name, ID: hex.EncodeToString(sum[:])}, nil
}
func (c *Client) admissionRequired() bool { return c.Config.ProviderAdmission.Required }

// Provider quotas belong to the observed host/port, not a spelling of its
// scheme/path or a credential. HTTP/WS variants and explicit default ports
// share one opaque identity; paths never create a second quota on that port.
func canonicalProviderOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", ErrAdmissionUnavailable
	}
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	switch scheme {
	case "wss", "https":
		if port == "" {
			port = "443"
		}
	case "ws", "http":
		if port == "" {
			port = "80"
		}
	default:
		return "", ErrAdmissionUnavailable
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port), nil
}
func (c *Client) requestProvider(u *url.URL) string {
	// Runtime filters select data within the configured physical port. They do
	// not create another quota identity; configured URLs remain strictly queryless.
	requestOrigin := *u
	requestOrigin.RawQuery = ""
	requestOrigin.ForceQuery = false
	origin, err := canonicalProviderOrigin(requestOrigin.String())
	if err != nil {
		return ""
	}
	for _, item := range []struct{ name, raw string }{{"kupo", c.Config.KupoURL}, {"utxorpc", c.Config.UTxORPCURL}} {
		configured, e := canonicalProviderOrigin(item.raw)
		if e == nil && configured == origin {
			return item.name
		}
	}
	return ""
}

// flexibleRequestStore reserves Kupo and UTxO RPC requests on the Flexible
// plan's window table (#365).
type flexibleRequestStore interface {
	ReserveFlexibleProviderRequest(context.Context, store.AdmissionPort, int16, int) (store.AdmissionDecision, error)
}

// AcquireAdmission reserves one attempted unary request/stream open. Failed I/O
// is not refunded. The caller must never infer a billable unit from this count.
func (c *Client) AcquireAdmission(ctx context.Context, name string) (func(), error) {
	if c.Admission == nil {
		if c.admissionRequired() {
			return nil, ErrAdmissionUnavailable
		}
		return func() {}, nil
	}
	p, err := c.admissionPort(name)
	if err != nil {
		return nil, err
	}
	policy := c.Config.ProviderAdmission.Defaults()
	limit, ceiling := policy.KupoRPS, 5
	if name == "utxorpc" {
		limit = policy.UTxORPCRPS
	}
	if policy.Plan == "flexible" {
		ceiling = config.FlexibleRequestsPerSecond
	}
	if limit < 1 || limit > ceiling {
		return nil, ErrAdmissionUnavailable
	}
	reserve := c.Admission.ReserveProviderRequest
	if policy.Plan == "flexible" {
		flexible, ok := c.Admission.(flexibleRequestStore)
		if !ok {
			return nil, ErrAdmissionUnavailable
		}
		reserve = flexible.ReserveFlexibleProviderRequest
	}
	wait := c.Config.ProviderAdmission.Defaults().QueueWait
	if admissionClass(ctx) >= AdmissionBatch {
		wait = 0
	}
	end := time.Now().Add(wait)
	for {
		opctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		d, e := reserve(opctx, p, int16(admissionClass(ctx)), limit)
		cancel()
		if e != nil {
			return nil, ErrAdmissionUnavailable
		}
		if d.Allowed {
			return func() {}, nil
		}
		if wait == 0 || time.Now().Add(d.RetryAfter).After(end) {
			return nil, AdmissionError{RetryAfter: d.RetryAfter}
		}
		timer := time.NewTimer(max(time.Millisecond, d.RetryAfter))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

type AdmissionLease struct {
	client           *Client
	request          store.ProviderSessionRequest
	deadline         time.Time
	ctx              context.Context
	cancel           context.CancelFunc
	once             sync.Once
	closeMu          sync.Mutex
	closeTransport   func() error
	closed           bool
	closeErr         error
	transportStarted bool
	recovering       bool
	established      bool
	failureRecorded  bool
}

// AcquireProviderSession admits one locally fenced candidate per port. Ogmios
// reconciles expired ownership through durable automatic recovery. This logical
// fence is not proof of remote physical closure. Durable replacement quotas
// bound logical recovery; provider retirement and accounting remain unknown.
func (c *Client) AcquireProviderSession(ctx context.Context, name string) (*AdmissionLease, error) {
	if c.Admission == nil {
		if c.admissionRequired() {
			return nil, ErrAdmissionUnavailable
		}
		return nil, nil
	}
	p, err := c.admissionPort(name)
	if err != nil {
		return nil, err
	}
	if name != "ogmios" && name != "utxorpc" {
		return nil, ErrAdmissionUnavailable
	}
	policy := c.Config.ProviderAdmission.Defaults()
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return nil, ErrAdmissionUnavailable
	}
	r := store.ProviderSessionRequest{Port: p, Owner: hex.EncodeToString(nonce[:]), Class: int16(admissionClass(ctx)), Wait: policy.QueueWait, Hold: policy.SessionHold, Grace: policy.ReconnectGrace}
	if n := policy.OgmiosConnections(); name == "ogmios" && n > 1 {
		r.Slots = int16(n)
	}
	if limit, ok := ctx.Value(sessionWaitKey{}).(time.Duration); ok && limit > 0 && limit < r.Wait {
		r.Wait = limit
	}
	if r.Wait <= 0 || r.Wait > 15*time.Second || r.Hold < 100*time.Millisecond || r.Hold > 8*time.Second || r.Grace < 2*time.Second || r.Grace > 5*time.Second {
		return nil, ErrAdmissionUnavailable
	}
	deadline := time.Now().Add(r.Wait)
	if parent, ok := ctx.Deadline(); ok && parent.Before(deadline) {
		deadline = parent
	}
	waitctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	admitted := false
	defer func() {
		if !admitted {
			cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			c.Admission.ProviderSession(cleanup, "cancel", r)
		}
	}()
	for {
		started := time.Now()
		opctx, opcancel := context.WithTimeout(waitctx, 2*time.Second)
		d, e := c.Admission.ProviderSession(opctx, "take", r)
		opcancel()
		if e != nil {
			if waitctx.Err() != nil {
				return nil, AdmissionError{RetryAfter: time.Second}
			}
			return nil, ErrAdmissionUnavailable
		}
		if d.Allowed {
			r.Token, r.Slot = d.Token, d.Slot
			if name == "utxorpc" {
				if _, err := c.AcquireAdmission(waitctx, name); err != nil {
					cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					_, releaseErr := c.Admission.ProviderSession(cleanup, "release", r)
					cancel()
					if releaseErr != nil && name != "ogmios" {
						// No transport exists yet, but a lost release would still block
						// the port for good: retry like a closed lease would.
						retry := &AdmissionLease{client: c, request: r}
						retry.logReleaseFailed(releaseErr)
						go retry.retryRelease(releaseRetryDelays)
					}
					return nil, err
				}
			}
			// Use time before SQL/network wait: local expiry is never later than the
			// database's usable deadline even when client/database clocks differ.
			leaseDeadline := started.Add(d.UsableFor)
			leaseCtx, leaseCancel := context.WithDeadline(ctx, leaseDeadline)
			lease := &AdmissionLease{client: c, request: r, deadline: leaseDeadline, ctx: leaseCtx, cancel: leaseCancel, recovering: d.Recovering}
			time.AfterFunc(max(0, time.Until(leaseDeadline)), func() { lease.Close() })
			admitted = true
			return lease, nil
		}
		timer := time.NewTimer(max(time.Millisecond, d.RetryAfter))
		select {
		case <-waitctx.Done():
			timer.Stop()
			return nil, AdmissionError{RetryAfter: max(time.Second, d.RetryAfter)}
		case <-timer.C:
		}
	}
}
func (l *AdmissionLease) Context() context.Context {
	if l == nil {
		return context.Background()
	}
	return l.ctx
}
func (l *AdmissionLease) Deadline() time.Time {
	if l == nil {
		return time.Time{}
	}
	return l.deadline
}

// beginTransport binds cleanup and reserves the dial under the same lock as
// Close. Cancellation while waiting locally must not fabricate a failed remote
// session, and an already closed lease must never start a new transport.
func (l *AdmissionLease) beginTransport(closeTransport func() error) error {
	l.closeMu.Lock()
	defer l.closeMu.Unlock()
	if l.closed || l.ctx.Err() != nil || !time.Now().Before(l.deadline) {
		return ErrAdmissionLeaseLost
	}
	l.transportStarted = true
	l.closeTransport = closeTransport
	return nil
}

// OnExpire is for an infallible close callback. Bind it before upstream I/O;
// use OnExpireChecked when physical termination can fail. It runs before the SQL slot is released.
func (l *AdmissionLease) OnExpire(closeTransport func()) {
	l.OnExpireChecked(func() error { closeTransport(); return nil })
}

// OnExpireChecked retains ownership after an unconfirmed local close. Ogmios
// later reconciles it through a new fenced candidate; generic/UTxORPC sessions
// still require orderly release or confirmed termination.
func (l *AdmissionLease) OnExpireChecked(closeTransport func() error) {
	if l == nil {
		return
	}
	l.closeMu.Lock()
	if l.closed {
		l.closeMu.Unlock()
		closeTransport()
		return
	}
	l.closeTransport = closeTransport
	l.transportStarted = true
	l.closeMu.Unlock()
}
func (l *AdmissionLease) Check(ctx context.Context) error {
	if l == nil {
		return nil
	}
	if l.ctx.Err() != nil || !time.Now().Before(l.deadline) {
		l.Close()
		return ErrAdmissionLeaseLost
	}
	opctx, cancel := context.WithTimeout(ctx, min(2*time.Second, time.Until(l.deadline)))
	defer cancel()
	d, err := l.client.Admission.ProviderSession(opctx, "check", l.request)
	if err != nil || !d.Allowed {
		l.Close()
		if err != nil {
			if !time.Now().Before(l.deadline) {
				return ErrAdmissionLeaseLost
			}
			return ErrAdmissionUnavailable
		}
		return ErrAdmissionLeaseLost
	}
	return nil
}
func (l *AdmissionLease) record(ctx context.Context, kind string) error {
	if l == nil {
		return nil
	}
	if err := l.Check(ctx); err != nil {
		return err
	}
	opctx, cancel := context.WithTimeout(ctx, min(2*time.Second, time.Until(l.deadline)))
	defer cancel()
	if err := l.client.Admission.RecordProviderMetric(opctx, l.request.Port, kind, 1); err != nil {
		l.Close()
		return ErrAdmissionUnavailable
	}
	return nil
}

// RecordStreamFrame retains the pre-read lease check in Next, then atomically
// checks ownership and records both counters after the received frame.
func (l *AdmissionLease) RecordStreamFrame(ctx context.Context) error {
	if l == nil {
		return nil
	}
	if l.ctx.Err() != nil || !time.Now().Before(l.deadline) {
		l.Close()
		return ErrAdmissionLeaseLost
	}
	recorder, ok := l.client.Admission.(streamFrameStore)
	if !ok {
		l.Close()
		return ErrAdmissionUnavailable
	}
	opctx, cancel := context.WithTimeout(ctx, min(2*time.Second, time.Until(l.deadline)))
	defer cancel()
	allowed, err := recorder.RecordProviderStreamFrame(opctx, l.request)
	if err != nil || !allowed {
		l.Close()
		if err != nil && time.Now().Before(l.deadline) {
			return ErrAdmissionUnavailable
		}
		return ErrAdmissionLeaseLost
	}
	return nil
}

func (l *AdmissionLease) RecordStreamEvent(ctx context.Context) error {
	return l.record(ctx, "stream_event")
}
func (l *AdmissionLease) RecordMessage(ctx context.Context) error { return l.record(ctx, "message") }
func (l *AdmissionLease) RecordCall(ctx context.Context) error    { return l.record(ctx, "call") }
func (l *AdmissionLease) outcome(kind string) error {
	if l == nil || l.request.Port.Provider != "ogmios" {
		return nil
	}
	if l.request.Flexible() {
		return l.flexibleFailure(kind)
	}
	reporter, ok := l.client.Admission.(sessionOutcomeStore)
	if !ok {
		if l.recovering {
			return ErrAdmissionUnavailable
		}
		return nil
	}
	if kind == "ready" {
		l.closeMu.Lock()
		defer l.closeMu.Unlock()
		if l.closed || l.ctx.Err() != nil || !time.Now().Before(l.deadline) {
			return ErrAdmissionLeaseLost
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := reporter.ProviderSessionOutcome(ctx, l.request, kind); err != nil {
		return ErrAdmissionUnavailable
	}
	if kind == "ready" {
		l.established = true
	} else {
		l.closeMu.Lock()
		l.failureRecorded = true
		l.closeMu.Unlock()
	}
	return nil
}

func (l *AdmissionLease) failed(kind string, cause error) error {
	if l == nil {
		return cause
	}
	_ = l.outcome(kind)
	return errors.Join(ErrAdmissionUnavailable, cause)
}

func (l *AdmissionLease) establishedSession() error {
	if l == nil {
		return nil
	}
	l.closeMu.Lock()
	defer l.closeMu.Unlock()
	if l.closed || l.ctx.Err() != nil || !time.Now().Before(l.deadline) {
		return ErrAdmissionLeaseLost
	}
	l.established = true
	return nil
}

func (l *AdmissionLease) Close() error {
	if l == nil {
		return nil
	}
	l.once.Do(func() {
		// Read before our own cancel below: only the caller can have canceled the
		// lease context yet. Expiry surfaces as DeadlineExceeded (or nil, when
		// the expiry timer wins), never Canceled.
		callerCanceled := l.callerCanceled()
		l.cancel()
		l.closeMu.Lock()
		l.closed = true
		closeTransport := l.closeTransport
		l.closeMu.Unlock()
		if closeTransport != nil {
			if e := closeTransport(); e != nil {
				l.closeErr = ErrAdmissionUnavailable
				_ = l.outcome("close_failed")
				return
			}
		}
		l.closeMu.Lock()
		// A caller that canceled its own unfinished session (shutdown, a
		// discarded pull, a dropped request) proves nothing about the provider:
		// the transport is already closed locally, so release it like an
		// established session instead of opening a recovery episode that spends
		// a replacement reservation (#364).
		unfinished := l.transportStarted && !l.established && !l.failureRecorded && !callerCanceled
		l.closeMu.Unlock()
		if unfinished {
			// Expiry can race a dial/proof failure. Persist the dependency failure
			// before releasing, even when the dial caller cannot report it first.
			if err := l.outcome("transport"); err != nil {
				// A missing failure write cannot turn into an untracked retry.
				// The next expired-owner candidate will reconcile this fence.
				l.closeErr = ErrAdmissionUnavailable
				return
			}
		}
		// A never-dialed healthy owner can release normally. If this was already
		// a recovery reservation, SQL still records abandonment and retains its
		// replacement charge and unresolved fence.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, e := l.client.Admission.ProviderSession(ctx, "release", l.request)
		if e != nil {
			l.closeErr = ErrAdmissionUnavailable
			_ = l.outcome("release_failed")
			// Generic/UTxO RPC owners have no automatic recovery: an unreleased
			// expired row blocks the port until an operator confirms termination.
			// The transport is already closed, and SQL release needs only the
			// exact owner and token, so keep retrying from this live process.
			if l.request.Port.Provider != "ogmios" {
				l.logReleaseFailed(e)
				go l.retryRelease(releaseRetryDelays)
			}
		}
	})
	return l.closeErr
}

// flexibleFailureBackoff is the paid plan's only defense against a hot
// reconnect loop: after a provider-side failure every process waits this long
// before its next Ogmios take, through the port's shared cooldown (#365).
const flexibleFailureBackoff = 2 * time.Second

// flexibleFailure records no recovery episode: on the paid plan a failed slot
// is simply released, and its spare connections absorb a lingering socket.
// A provider-side failure sets the short shared backoff; local close or
// release failures do not.
func (l *AdmissionLease) flexibleFailure(kind string) error {
	backoff := flexibleFailureBackoff
	switch kind {
	case "auth":
		// A rejected key does not recover by retrying: back off like a 429.
		backoff = 30 * time.Second
		fallthrough
	case "transport", "protocol":
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = l.client.admissionCooldown(ctx, "ogmios", backoff)
	}
	if kind != "ready" {
		l.closeMu.Lock()
		l.failureRecorded = true
		l.closeMu.Unlock()
	}
	return nil
}

// callerCanceled reports whether the caller explicitly canceled this ordinary
// (non-recovery) lease. A caller deadline is not cancellation: a dial that runs
// out the caller's time is still a transport failure. Recovery candidates keep
// their existing outcomes: their reservation is already charged and the episode
// stays open until a candidate proves ready.
func (l *AdmissionLease) callerCanceled() bool {
	return l != nil && !l.recovering && l.ctx != nil && errors.Is(l.ctx.Err(), context.Canceled)
}

// releaseRetryDelays bounds the background release retries (about three minutes in
// all). It is a variable only so tests can shorten it.
var releaseRetryDelays = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second}

// retryRelease repeats the SQL release of a lease whose transport is already
// closed. A decision of "not allowed" means the row no longer names this owner
// and token (released, replaced or confirmed by an operator): nothing is left to do.
func (l *AdmissionLease) retryRelease(delays []time.Duration) {
	for i, delay := range delays {
		time.Sleep(delay)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, err := l.client.Admission.ProviderSession(ctx, "release", l.request)
		cancel()
		if err == nil {
			// Attempt 1 was the failed release that started these retries.
			slog.Info("provider session release succeeded after retry", l.releaseLogFields(i+2)...)
			return
		}
	}
	slog.Error("provider session release abandoned", l.releaseLogFields(len(delays)+1)...)
}

// logReleaseFailed reports the first failed release at once, so a slot that
// is about to stay blocked is visible before the retries finish. The error is
// reduced to a fixed category: raw text may carry endpoint URLs.
func (l *AdmissionLease) logReleaseFailed(err error) {
	slog.Warn("provider session release failed", append(l.releaseLogFields(1), "error_category", releaseErrorCategory(err))...)
}

// releaseLogFields never carries the raw port: its ID is an opaque digest that
// names the blocked row, not the endpoint.
func (l *AdmissionLease) releaseLogFields(attempt int) []any {
	return []any{"provider", l.request.Port.Provider, "network", l.request.Port.Network, "port", l.request.Port.ID, "token", l.request.Token, "attempt", attempt}
}

func releaseErrorCategory(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	return "unavailable"
}

func (c *Client) admissionCooldown(ctx context.Context, name string, d time.Duration) error {
	if c.Admission == nil {
		return nil
	}
	p, err := c.admissionPort(name)
	if err != nil {
		return err
	}
	if err = c.Admission.ProviderCooldown(ctx, p, max(time.Second, min(time.Minute, d))); err != nil {
		return ErrAdmissionUnavailable
	}
	return nil
}
