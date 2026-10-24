package loadqualification

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/api"
)

const validPage = `{"items":[{"id":"load-001","priceLovelace":"9007199254740993","venue":"jpg-v2","seller":"local-owner"}]}`

func testRequest(path string) request {
	return request{path: path, expected: []fixtureIdentity{{"load-001", "jpg-v2", "local-owner"}}}
}
func testTraffic(server *httptest.Server) *traffic {
	return &traffic{client: localHTTPClient(strings.TrimPrefix(server.URL, "http://")), base: server.URL}
}
func TestBodyBoundsAndRealRows(t *testing.T) {
	cases := []struct {
		body  string
		valid bool
	}{{validPage, true}, {`{"items":[]}`, false}, {`{"items":[{"id":"load-001","priceLovelace":9007199254740993}],"decoy":"9007199254740993"}`, false}, {`{"items":[{"id":"wrong","priceLovelace":"9007199254740993","venue":"jpg-v2","seller":"local-owner"}]}`, false}, {strings.Repeat("x", ResponseBytes+100), false}}
	for i, c := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, c.body) }))
			defer s.Close()
			v := testTraffic(s).one(context.Background(), testRequest("/listings/page"))
			if v.valid != c.valid || v.bytes > ResponseBytes+1 {
				t.Fatal("invalid fixture/body bound accepted", v)
			}
		})
	}
}
func TestCredentialAndWalletReadsRequireNoStore(t *testing.T) {
	for _, noStore := range []bool{false, true} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if noStore {
				w.Header().Set("Cache-Control", "no-store")
			}
			if r.URL.Path == "/wallet" {
				fmt.Fprint(w, `[{"id":"load-001","priceLovelace":"9007199254740993","venue":"jpg-v2","seller":"local-owner"}]`)
			} else {
				fmt.Fprint(w, validPage)
			}
		}))
		tr := testTraffic(s)
		for _, v := range []request{{path: "/listings/page", credential: 1, expected: testRequest("").expected}, {path: "/listings/page", credential: 2, expected: testRequest("").expected}, {path: "/wallet", wallet: true, expected: testRequest("").expected}} {
			if got := tr.one(context.Background(), v); got.valid != noStore {
				t.Fatal("private response cache policy ignored")
			}
		}
		s.Close()
	}
}
func TestNoRedirectProxyOrDifferentTarget(t *testing.T) {
	var reached atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1) }))
	defer other.Close()
	t.Setenv("HTTP_PROXY", other.URL)
	t.Setenv("HTTPS_PROXY", other.URL)
	t.Setenv("ALL_PROXY", other.URL)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL, 302) }))
	defer s.Close()
	tr := testTraffic(s)
	if got := tr.one(context.Background(), testRequest("/listings/page")); got.status != 302 || got.valid {
		t.Fatal("redirect followed")
	}
	if _, e := tr.client.Get(other.URL); e == nil {
		t.Fatal("allowed other loopback target")
	}
	if _, e := tr.client.Get("http://203.0.113.1:1234/"); e == nil {
		t.Fatal("allowed remote target")
	}
	if reached.Load() != 0 {
		t.Fatal("proxy/redirect leaked a request")
	}
}
func TestRequestsAndConcurrencyStayBounded(t *testing.T) {
	var calls, active, peak atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		n := active.Add(1)
		for {
			p := peak.Load()
			if p >= n || peak.CompareAndSwap(p, n) {
				break
			}
		}
		defer active.Add(-1)
		time.Sleep(time.Millisecond)
		fmt.Fprint(w, validPage)
	}))
	defer s.Close()
	tr := testTraffic(s)
	requests := make([]request, MaxRequests+10)
	for i := range requests {
		requests[i] = testRequest("/listings/page")
	}
	p := tr.phase(context.Background(), &api.Server{}, "over-budget", requests)
	if calls.Load() != MaxRequests || peak.Load() > Concurrency || p.Errors != 10 || tr.used.Load() != MaxRequests {
		t.Fatal("load bounds not enforced", calls.Load(), peak.Load(), p.Errors)
	}
	if p.CachedOnlyP95MS != nil || p.UncachedOnlyP95MS != nil {
		t.Fatal("unattributed latency called cached/uncached")
	}
}
func TestDeadlineStopsDispatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("canceled traffic reached network") }))
	defer s.Close()
	requests := make([]request, 100)
	for i := range requests {
		requests[i] = testRequest("/listings/page")
	}
	p := testTraffic(s).phase(ctx, &api.Server{}, "canceled", requests)
	if p.Attempted == p.Planned {
		t.Fatal("canceled run dispatched all work")
	}
}
func TestDefinedSmokeFitsHardBudgetAndMixesKeys(t *testing.T) {
	all := phases([]string{"local-fixture-a", "local-fixture-b"})
	count := 0
	names := map[string]bool{}
	for _, p := range all {
		count += len(p.requests)
		names[p.name] = true
	}
	if count != 141 || count > MaxRequests || len(names) != 7 {
		t.Fatal("default smoke no longer fits bounded diverse mix")
	}
}

func TestWrongButValidFixtureCannotSatisfyAnotherQuery(t *testing.T) {
	for _, change := range []struct{ from, to string }{{"load-001", "load-002"}, {"jpg-v2", "aggro"}, {"local-owner", "other-owner"}} {
		body := strings.ReplaceAll(validPage, change.from, change.to)
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		tr := testTraffic(s)
		if tr.one(context.Background(), testRequest("/listings/page")).valid {
			t.Fatal("wrong query/venue/wallet row accepted")
		}
		s.Close()
	}
}
