package provider

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/config"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAdmissionIdentityIsSharedAcrossEquivalentURLsAndWorkloads(t *testing.T) {
	var want string
	for i, raw := range []string{"wss://PRIVATE.fixture", "https://private.fixture:443/", "WSS://private.fixture:443/rpc", "https://private.fixture/v1/"} {
		c := New(config.Config{Public: config.Public{Network: "mainnet"}, OgmiosURL: raw, OgmiosKey: "secret-key-that-must-not-enter-identity"})
		c.Workload = []string{"api", "chain-indexer", "fee-authorizer", "market-indexer"}[i]
		p, e := c.admissionPort("ogmios")
		if e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			want = p.ID
		}
		if p.ID != want || len(p.ID) != 64 || strings.Contains(p.ID, "private") || strings.Contains(p.ID, "secret") {
			t.Fatal("equivalent consumer multiplied or exposed quota identity", p)
		}
	}
	// Network disagreement keeps the same physical identity, so SQL rejects the
	// mismatch rather than opening an independent budget for the same endpoint.
	c := New(config.Config{Public: config.Public{Network: "preview"}, OgmiosURL: "https://private.fixture:443"})
	p, e := c.admissionPort("ogmios")
	if e != nil || p.ID != want {
		t.Fatal("network field multiplied physical port identity", p, e)
	}
	c.Config.OgmiosURL = "http://private.fixture:80"
	p, e = c.admissionPort("ogmios")
	if e != nil || p.ID == want {
		t.Fatal("different physical TCP port was conflated", p, e)
	}
}

func TestQueriedMatchesRequiresSharedAdmissionBeforeIO(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.Write([]byte(`[]`)) }))
	defer server.Close()
	c := New(config.Config{KupoURL: server.URL, ProviderAdmission: config.ProviderAdmission{Required: true}})
	for _, query := range []url.Values{{"unspent": {""}}, {"order": {"oldest_first"}, "created_after": {"100"}, "created_before": {"200"}}, {"spent_after": {"12"}}, {}} {
		_, err := c.Matches(context.Background(), "*", query)
		if !errors.Is(err, ErrAdmissionUnavailable) {
			t.Fatalf("queried matches bypassed required admission: %v", err)
		}
	}
	if requests.Load() != 0 {
		t.Fatalf("queried matches made %d unadmitted upstream calls", requests.Load())
	}
}

func TestRuntimeFiltersDoNotWeakenConfiguredIdentityValidation(t *testing.T) {
	c := New(config.Config{KupoURL: "https://fixture.invalid:443/base"})
	runtime, _ := url.Parse("https://FIXTURE.invalid/matches/*?unspent&order=oldest_first")
	if got := c.requestProvider(runtime); got != "kupo" {
		t.Fatal("runtime filters multiplied physical origin", got)
	}
	if runtime.RawQuery == "" {
		t.Fatal("origin matching mutated the actual request filters")
	}
	for _, raw := range []string{"https://user:secret@fixture.invalid/base", "https://fixture.invalid/base?credential=secret", "https://fixture.invalid/base#secret"} {
		c.Config.KupoURL = raw
		if _, err := c.admissionPort("kupo"); !errors.Is(err, ErrAdmissionUnavailable) {
			t.Fatal("credential-bearing configured URL became eligible", err)
		}
	}
	c.Config.KupoURL = "https://fixture.invalid/base"
	for _, raw := range []string{"https://user:secret@fixture.invalid/matches/*?unspent", "https://fixture.invalid/matches/*?unspent#fragment"} {
		parsed, _ := url.Parse(raw)
		if got := c.requestProvider(parsed); got != "" {
			t.Fatal("forbidden runtime URL became an admitted origin", got)
		}
	}
}
