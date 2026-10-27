package loadqualification

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/api"
)

var testPolicy = fmt.Sprintf("%056x", 101)
var validRow = `{"id":"load-001","chain":"cardano","name":"LoadAsset001","image":"","collectionPolicyId":"` + testPolicy + `","priceLovelace":"9007199254740993","venue":"jpg-v2","seller":"local-owner","asset":{"unit":"` + testPolicy + `0001","policyId":"` + testPolicy + `","assetName":"0001","quantity":"1"},"utxo":{"txHash":"` + strings.Repeat("7", 64) + `","index":1}}`
var validPage = `{"items":[` + validRow + `]}`

func testRequest(path string) request {
	return request{path: path, expected: []fixtureIdentity{{ID: "load-001", Venue: "jpg-v2", Seller: "local-owner", Policy: testPolicy, Unit: testPolicy + "0001", AssetName: "0001", Quantity: "1", Name: "LoadAsset001", Price: "9007199254740993", OutputIndex: 1}}}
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
				fmt.Fprint(w, `[`+validRow+`]`)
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

func TestLargeBudgetStillStopsAt320WithTwoRequests(t *testing.T) {
	var calls, active, peak atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		n := active.Add(1)
		for {
			previous := peak.Load()
			if previous >= n || peak.CompareAndSwap(previous, n) {
				break
			}
		}
		defer active.Add(-1)
		time.Sleep(time.Millisecond)
		fmt.Fprint(w, validPage)
	}))
	defer s.Close()
	tr := testTraffic(s)
	tr.maximum = LargeRequests
	requests := make([]request, LargeRequests+5)
	for i := range requests {
		requests[i] = testRequest("/listings/page")
	}
	phase := tr.phase(context.Background(), &api.Server{}, "large-over-budget", requests)
	if calls.Load() != 320 || peak.Load() > 2 || phase.Errors != 5 || tr.used.Load() != 320 {
		t.Fatal("larger mode exceeded selected hard budget")
	}
	tr = testTraffic(s)
	tr.maximum = LargeRequests + 1
	if tr.one(context.Background(), testRequest("/listings/page")).valid || tr.used.Load() != 0 || calls.Load() != 320 {
		t.Fatal("arbitrary request limit reached network")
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

func TestFullAssetAndEconomicsCannotBeReplacedByAnotherFixture(t *testing.T) {
	for _, field := range []string{"chain", "name", "image", "collectionPolicyId", "asset", "utxo"} {
		t.Run("missing-"+field, func(t *testing.T) {
			var row map[string]any
			json.Unmarshal([]byte(validRow), &row)
			delete(row, field)
			raw, _ := json.Marshal(map[string]any{"items": []any{row}})
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(raw) }))
			defer s.Close()
			if testTraffic(s).one(context.Background(), testRequest("/listings/page")).valid {
				t.Fatal("missing identity/economic field accepted")
			}
		})
	}
	for _, field := range []string{"unit", "policyId", "assetName", "quantity"} {
		t.Run("wrong-asset-"+field, func(t *testing.T) {
			var row map[string]any
			json.Unmarshal([]byte(validRow), &row)
			row["asset"].(map[string]any)[field] = "2"
			raw, _ := json.Marshal(map[string]any{"items": []any{row}})
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(raw) }))
			defer s.Close()
			if testTraffic(s).one(context.Background(), testRequest("/listings/page")).valid {
				t.Fatal("changed asset field accepted")
			}
		})
	}
}

func TestSparseEmptyIsExplicitAndMissingPageRemainsUnknown(t *testing.T) {
	for _, body := range []string{`{"items":[]}`, `{"items":null}`, `{}`, `null`} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		tr := testTraffic(s)
		v := request{path: "/listings/page", expected: []fixtureIdentity{}}
		if got := tr.one(context.Background(), v).valid; got != (body == `{"items":[]}`) {
			t.Fatal("empty selector promoted absent page into known empty")
		}
		v.expected = nil
		if tr.one(context.Background(), v).valid {
			t.Fatal("unconfigured expectation accepted")
		}
		s.Close()
	}
}
