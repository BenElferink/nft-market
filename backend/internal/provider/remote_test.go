package provider

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
)

type remoteFixture struct {
	Remote
	calls int
	raw   string
}

func (f *remoteFixture) Submit(_ context.Context, raw string) (string, error) {
	f.calls++
	f.raw = raw
	return strings.Repeat("a", 64), nil
}
func (f *remoteFixture) Evaluate(_ context.Context, raw string) ([]Evaluation, error) {
	f.calls++
	f.raw = raw
	return []Evaluation{}, nil
}
func (f *remoteFixture) TransactionMatches(_ context.Context, hash string) ([]Match, error) {
	f.calls++
	return []Match{}, nil
}
func (f *remoteFixture) CanonicalPoint(_ context.Context, p Point) (bool, error) {
	f.calls++
	return false, nil
}

type remotePanicTransport struct{}

func (remotePanicTransport) RoundTrip(*http.Request) (*http.Response, error) {
	panic("unexpected upstream transport")
}

func TestRemoteFacadeCannotOpenGenericProviderTransport(t *testing.T) {
	f := &remoteFixture{}
	c := New(config.Config{OgmiosURL: "https://provider.invalid", OgmiosKey: "not-used", KupoURL: "https://kupo.invalid"})
	c.Remote = f
	c.HTTP.Transport = remotePanicTransport{}
	if err := c.Request(context.Background(), "GET", "https://provider.invalid", "", nil, new(any), 100); !errors.Is(err, ErrRemoteOperation) {
		t.Fatal(err)
	}
	if err := c.RPC(context.Background(), "queryLedgerState/tip", nil, new(any)); !errors.Is(err, ErrRemoteOperation) {
		t.Fatal(err)
	}
	if _, err := c.Connect(context.Background()); !errors.Is(err, ErrRemoteOperation) {
		t.Fatal(err)
	}
	for _, q := range []struct {
		pattern string
		query   url.Values
	}{{"*", nil}, {"*@" + strings.Repeat("a", 64), url.Values{"unspent": {""}}}} {
		if _, err := c.Matches(context.Background(), q.pattern, q.query); !errors.Is(err, ErrRemoteOperation) {
			t.Fatal(err)
		}
	}
	if _, err := c.Matches(context.Background(), "*@"+strings.Repeat("a", 64), nil); err != nil || f.calls != 1 {
		t.Fatal(f.calls, err)
	}
	if value, err := c.CanonicalPoint(context.Background(), Point{Slot: 1, Hash: strings.Repeat("a", 64)}); value || err != nil {
		t.Fatal(value, err)
	}
}
func TestRemoteSubmitRequiresLocalActivationAndPreservesEnvelope(t *testing.T) {
	f := &remoteFixture{}
	c := New(config.Config{})
	c.Remote = f
	if _, err := c.Submit(context.Background(), "8100"); !errors.Is(err, config.ErrMarketInactive) || f.calls != 0 {
		t.Fatal("inactive remote submit", f.calls, err)
	}
	if _, err := c.Evaluate(context.Background(), "9f1800ff"); err != nil || f.calls != 1 || f.raw != "9f1800ff" {
		t.Fatal("evaluation changed", f.raw, err)
	}
	c.Config.Activation.MarketIsLive = true
	if _, err := c.Submit(context.Background(), "9f1800ff"); err != nil || f.calls != 2 || f.raw != "9f1800ff" {
		t.Fatal(f.raw, err)
	}
}
func TestRemoteFiatReadsHaveExactUncredentialedBounds(t *testing.T) {
	endpoint := "https://api.coinbase.com/v2/prices/ADA-USD/spot"
	if !remoteFiatRead("GET", endpoint, "", nil, 10000) {
		t.Fatal("fixed fiat read denied")
	}
	for _, tc := range []struct {
		method, url, key string
		body             any
		bound            int64
	}{{"POST", endpoint, "", nil, 10000}, {"GET", endpoint + "?other=x", "", nil, 10000}, {"GET", "https://api.coinbase.com/v2/exchange-rates?currency=ADA", "", nil, 10000}, {"GET", endpoint, "secret", nil, 10000}, {"GET", endpoint, "", map[string]string{}, 10000}, {"GET", endpoint, "", nil, 10001}, {"GET", endpoint, "", nil, 0}, {"GET", "https://api.coinbase.com.evil.invalid/v2/prices/ADA-USD/spot", "", nil, 10000}} {
		if remoteFiatRead(tc.method, tc.url, tc.key, tc.body, tc.bound) {
			t.Fatal("expanded local fiat capability", tc)
		}
	}
}
func TestRemotePublicBudgetReservationsCannotMultiply(t *testing.T) {
	ctx := WithPublicBudget(context.Background())
	all, refund := ReserveRemoteBudget(ctx)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	concurrent, finish := ReserveRemoteBudget(canceled)
	if all != 64 || concurrent != 0 {
		t.Fatal(all, concurrent)
	}
	finish(64) // Cannot refund an allowance that was never owned.
	if PublicBudgetRemaining(ctx) != 0 {
		t.Fatal("unowned refund")
	}
	refund(60)
	next, returned := ReserveRemoteBudget(ctx)
	if next != 60 {
		t.Fatal("spent work refunded", next)
	}
	returned(1000)
	if PublicBudgetRemaining(ctx) != 60 {
		t.Fatal("broker inflated budget")
	}
}
