package provider

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
)

type flakyRelease struct {
	AdmissionStore
	failures int32
	calls    atomic.Int32
	want     store.ProviderSessionRequest
	badReq   atomic.Bool
	notAllow bool
}

func (f *flakyRelease) ProviderSession(_ context.Context, action string, r store.ProviderSessionRequest) (store.ProviderSessionDecision, error) {
	if action != "release" {
		return store.ProviderSessionDecision{}, errors.New("unexpected action")
	}
	if r != f.want {
		f.badReq.Store(true)
	}
	if f.calls.Add(1) <= f.failures {
		return store.ProviderSessionDecision{}, errors.New("fixture release timeout")
	}
	return store.ProviderSessionDecision{Allowed: !f.notAllow}, nil
}

func newReleaseLease(provider string, a AdmissionStore) *AdmissionLease {
	c := New(config.Config{Public: config.Public{Network: "mainnet"}})
	c.Admission = a
	ctx, cancel := context.WithCancel(context.Background())
	return &AdmissionLease{client: c, request: store.ProviderSessionRequest{Port: store.AdmissionPort{Provider: provider}}, ctx: ctx, cancel: cancel, deadline: time.Now().Add(time.Minute)}
}

func TestFailedUTxORPCReleaseIsRetriedUntilItLands(t *testing.T) {
	old := releaseRetryDelays
	releaseRetryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond}
	defer func() { releaseRetryDelays = old }()
	a := &flakyRelease{failures: 3}
	l := newReleaseLease("utxorpc", a)
	a.want = l.request
	l.OnExpireChecked(func() error { return nil })
	if err := l.Close(); !errors.Is(err, ErrAdmissionUnavailable) {
		t.Fatal("first failure must still be reported", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for a.calls.Load() < 4 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if got := a.calls.Load(); got != 4 {
		t.Fatal("retries did not stop after the release landed", got)
	}
	if a.badReq.Load() {
		t.Fatal("retry used a different owner or token")
	}
}

func TestNotAllowedReleaseStopsRetries(t *testing.T) {
	old := releaseRetryDelays
	releaseRetryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	defer func() { releaseRetryDelays = old }()
	a := &flakyRelease{failures: 1, notAllow: true}
	l := newReleaseLease("utxorpc", a)
	a.want = l.request
	l.OnExpireChecked(func() error { return nil })
	_ = l.Close()
	time.Sleep(100 * time.Millisecond)
	if got := a.calls.Load(); got != 2 {
		t.Fatal("a superseded owner/token must end the retries", got)
	}
}

func TestFailedOgmiosReleaseIsNotRetriedByTheLease(t *testing.T) {
	old := releaseRetryDelays
	releaseRetryDelays = []time.Duration{time.Millisecond}
	defer func() { releaseRetryDelays = old }()
	a := &flakyRelease{failures: 100}
	l := newReleaseLease("ogmios", a)
	l.OnExpireChecked(func() error { return nil })
	_ = l.Close()
	time.Sleep(50 * time.Millisecond)
	if got := a.calls.Load(); got != 1 {
		t.Fatal("ogmios recovery owns this path", got)
	}
}

func TestUnconfirmedUTxORPCCloseIsNeverReleasedByRetry(t *testing.T) {
	a := &flakyRelease{}
	l := newReleaseLease("utxorpc", a)
	l.OnExpireChecked(func() error { return errors.New("not terminated") })
	_ = l.Close()
	time.Sleep(20 * time.Millisecond)
	if a.calls.Load() != 0 {
		t.Fatal("released a lease whose transport termination is unconfirmed")
	}
}

type takeThenRejectAdmission struct {
	AdmissionStore
	releases atomic.Int32
}

func (a *takeThenRejectAdmission) ProviderSession(_ context.Context, action string, _ store.ProviderSessionRequest) (store.ProviderSessionDecision, error) {
	switch action {
	case "take":
		return store.ProviderSessionDecision{Allowed: true, Token: 7, UsableFor: time.Second}, nil
	case "release":
		if a.releases.Add(1) == 1 {
			return store.ProviderSessionDecision{}, errors.New("fixture release timeout")
		}
		return store.ProviderSessionDecision{Allowed: true}, nil
	}
	return store.ProviderSessionDecision{Allowed: true}, nil
}
func (a *takeThenRejectAdmission) ReserveProviderRequest(context.Context, store.AdmissionPort, int16, int) (store.AdmissionDecision, error) {
	return store.AdmissionDecision{}, errors.New("fixture request admission failure")
}

func TestUTxORPCReleaseAfterRejectedRequestAdmissionIsRetried(t *testing.T) {
	old := releaseRetryDelays
	releaseRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { releaseRetryDelays = old }()
	a := &takeThenRejectAdmission{}
	c := New(config.Config{Public: config.Public{Network: "mainnet"}, UTxORPCURL: "https://example.invalid"})
	c.Admission = a
	if _, err := c.AcquireProviderSession(context.Background(), "utxorpc"); !errors.Is(err, ErrAdmissionUnavailable) {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for a.releases.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if a.releases.Load() != 2 {
		t.Fatal("lost release after a rejected request admission was not retried", a.releases.Load())
	}
}
