package provider

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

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
	limit := c.Config.ProviderAdmission.Defaults().KupoRPS
	if name == "utxorpc" {
		limit = c.Config.ProviderAdmission.Defaults().UTxORPCRPS
	}
	if limit < 1 || limit > 5 {
		return nil, ErrAdmissionUnavailable
	}
	wait := c.Config.ProviderAdmission.Defaults().QueueWait
	if admissionClass(ctx) >= AdmissionBatch {
		wait = 0
	}
	end := time.Now().Add(wait)
	for {
		opctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		d, e := c.Admission.ReserveProviderRequest(opctx, p, int16(admissionClass(ctx)), limit)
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
	client         *Client
	request        store.ProviderSessionRequest
	deadline       time.Time
	ctx            context.Context
	cancel         context.CancelFunc
	once           sync.Once
	closeMu        sync.Mutex
	closeTransport func() error
	closed         bool
	closeErr       error
}

// AcquireProviderSession admits exactly one locally fenced session per port.
// Free Ogmios has no overlap allowance: reconnect waits for physical close and
// orderly release plus quarantine. An expired unreleased holder stays blocked;
// owner-confirmed physical termination is required. A lease cannot prove an upstream
// peer closed after a frozen process/network partition; see provider-admission.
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
			r.Token = d.Token
			if name == "utxorpc" {
				if _, err := c.AcquireAdmission(waitctx, name); err != nil {
					cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					c.Admission.ProviderSession(cleanup, "release", r)
					cancel()
					return nil, err
				}
			}
			// Use time before SQL/network wait: local expiry is never later than the
			// database's usable deadline even when client/database clocks differ.
			leaseDeadline := started.Add(d.UsableFor)
			leaseCtx, leaseCancel := context.WithDeadline(ctx, leaseDeadline)
			lease := &AdmissionLease{client: c, request: r, deadline: leaseDeadline, ctx: leaseCtx, cancel: leaseCancel}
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

// OnExpire is for an infallible close callback. Bind it before upstream I/O;
// use OnExpireChecked when physical termination can fail. It runs before the SQL slot is released.
func (l *AdmissionLease) OnExpire(closeTransport func()) {
	l.OnExpireChecked(func() error { closeTransport(); return nil })
}

// OnExpireChecked retains ownership if physical termination cannot be proved.
// A failed child Wait/transport shutdown must never free a scarce upstream slot.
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
func (l *AdmissionLease) RecordStreamEvent(ctx context.Context) error {
	return l.record(ctx, "stream_event")
}
func (l *AdmissionLease) RecordMessage(ctx context.Context) error { return l.record(ctx, "message") }
func (l *AdmissionLease) RecordCall(ctx context.Context) error    { return l.record(ctx, "call") }
func (l *AdmissionLease) Close() error {
	if l == nil {
		return nil
	}
	l.once.Do(func() {
		l.cancel()
		l.closeMu.Lock()
		l.closed = true
		closeTransport := l.closeTransport
		l.closeMu.Unlock()
		if closeTransport != nil {
			if e := closeTransport(); e != nil {
				l.closeErr = ErrAdmissionUnavailable
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, e := l.client.Admission.ProviderSession(ctx, "release", l.request)
		if e != nil {
			l.closeErr = ErrAdmissionUnavailable
		}
	})
	return l.closeErr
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
