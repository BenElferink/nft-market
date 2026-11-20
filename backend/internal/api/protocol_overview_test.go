package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
)

func i64(n int64) *int64 { return &n }
func str(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func TestProtocolTipStatusAndSlotMath(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name                                        string
		obs                                         *protocolTipObservation
		covered                                     *int64
		status, observed, stable, coveredWant, dist string
		observedAt                                  string
	}{
		{"ok", &protocolTipObservation{10000, now.Add(-time.Second)}, i64(5000), "ok", "10000", "7840", "5000", "2840", now.Add(-time.Second).Format(time.RFC3339Nano)},
		{"covered ahead of stable clamps distance at zero", &protocolTipObservation{10000, now}, i64(9000), "ok", "10000", "7840", "9000", "0", now.Format(time.RFC3339Nano)},
		{"young chain clamps stable target at zero", &protocolTipObservation{100, now}, i64(0), "ok", "100", "0", "0", "0", now.Format(time.RFC3339Nano)},
		{"covered unknown stays null", &protocolTipObservation{10000, now}, nil, "ok", "10000", "7840", "<nil>", "<nil>", now.Format(time.RFC3339Nano)},
		{"exactly two minutes is still ok", &protocolTipObservation{10000, now.Add(-2 * time.Minute)}, i64(1), "ok", "10000", "7840", "1", "7839", now.Add(-2 * time.Minute).Format(time.RFC3339Nano)},
		{"older than two minutes is stale and withholds lag", &protocolTipObservation{10000, now.Add(-2*time.Minute - time.Second)}, i64(1), "stale", "10000", "<nil>", "1", "<nil>", now.Add(-2*time.Minute - time.Second).Format(time.RFC3339Nano)},
		{"future beyond skew is unavailable", &protocolTipObservation{10000, now.Add(6 * time.Second)}, i64(1), "unavailable", "<nil>", "<nil>", "1", "<nil>", "<nil>"},
		{"small future skew tolerated", &protocolTipObservation{10000, now.Add(4 * time.Second)}, i64(1), "ok", "10000", "7840", "1", "7839", now.Add(4 * time.Second).Format(time.RFC3339Nano)},
		{"missing is unavailable", nil, i64(7), "unavailable", "<nil>", "<nil>", "7", "<nil>", "<nil>"},
		{"negative slot is unavailable", &protocolTipObservation{-1, now}, nil, "unavailable", "<nil>", "<nil>", "<nil>", "<nil>", "<nil>"},
		{"zero time is unavailable", &protocolTipObservation{5, time.Time{}}, nil, "unavailable", "<nil>", "<nil>", "<nil>", "<nil>", "<nil>"},
		{"out of range slot is unavailable", &protocolTipObservation{maxJSSafeSlot + 1, now}, nil, "unavailable", "<nil>", "<nil>", "<nil>", "<nil>", "<nil>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := deriveProtocolTip(tc.obs, tc.covered, now)
			if got.Status != tc.status || str(got.ObservedSlot) != tc.observed || str(got.StableTargetSlot) != tc.stable || str(got.CoveredSlot) != tc.coveredWant || str(got.DistanceSlots) != tc.dist || str(got.ObservedAt) != tc.observedAt || got.StabilitySlots != 2160 {
				t.Fatalf("unexpected tip %+v", got)
			}
		})
	}
}

func TestProtocolVenuesFollowRegistryAndActivation(t *testing.T) {
	profiles := registry.MarketProfilesList()
	byVenue := func(rows []protocolVenue) map[string]protocolVenue {
		m := map[string]protocolVenue{}
		for _, r := range rows {
			m[r.Venue] = r
		}
		return m
	}
	rows := deriveProtocolVenues("mainnet", profiles, false, nil, false)
	if len(rows) != len(protocolVenues) {
		t.Fatalf("every Venue enum value must be present: %d", len(rows))
	}
	v := byVenue(rows)
	for _, disabled := range []string{"tokhun", "crashr"} {
		if v[disabled].Status != "disabled" || len(v[disabled].Actions) != 0 || len(v[disabled].Profiles) == 0 {
			t.Fatalf("%s must be disabled but still list its profile: %+v", disabled, v[disabled])
		}
	}
	if v["aggro"].Status != "pending" || len(v["aggro"].Profiles) != 0 || len(v["aggro"].Actions) != 0 {
		t.Fatalf("aggro must be pending without trading availability: %+v", v["aggro"])
	}
	if got := byVenue(deriveProtocolVenues("mainnet", profiles, true, nil, false))["aggro"].Status; got != "active" {
		t.Fatalf("aggro active when trading is available: %s", got)
	}
	on := byVenue(deriveProtocolVenues("mainnet", profiles, true, nil, false))
	if on["wayup"].Status != "active" || on["jpg-v2"].Status != "active" || on["tokhun"].Status != "disabled" || on["crashr"].Status != "disabled" {
		t.Fatalf("status with trading on: wayup=%s tokhun=%s crashr=%s", on["wayup"].Status, on["tokhun"].Status, on["crashr"].Status)
	}
	// Third-party venues are pending until trading is available.
	if v["wayup"].Status != "pending" || !reflect.DeepEqual(v["wayup"].Actions, []string{"buy", "unlist", "migrate"}) {
		t.Fatalf("wayup: %+v", v["wayup"])
	}
	// Non-order roles are listed but contribute no actions: jpg-v3 has an ask and a fee collector.
	jpg3 := v["jpg-v3"]
	if jpg3.Status != "pending" || !reflect.DeepEqual(jpg3.Actions, []string{"buy", "unlist", "migrate"}) || len(jpg3.Profiles) != 2 {
		t.Fatalf("jpg-v3: %+v", jpg3)
	}
	for _, p := range jpg3.Profiles {
		if p.Role == "fee" && len(p.Actions) != 0 {
			t.Fatalf("fee role carries actions: %+v", p)
		}
	}
	// Union across a venue's profiles, in canonical order.
	if got := v["jpg-v2"].Actions; !reflect.DeepEqual(got, []string{"buy", "unlist", "migrate", "acceptOffer", "cancelOffer"}) {
		t.Fatalf("jpg-v2 union: %v", got)
	}
	if got := v["cnftio"].Actions; !reflect.DeepEqual(got, []string{"buy", "unlist", "acceptOffer", "cancelOffer", "settleAuction"}) {
		t.Fatalf("cnftio union: %v", got)
	}
	// A venue with no profile at all (and a network without any registry profile) is still reported.
	rows = deriveProtocolVenues("preprod", profiles, false, nil, false)
	for _, r := range rows {
		if r.Venue != "aggro" && (r.Status != "disabled" || len(r.Profiles) != 0) {
			t.Fatalf("no profiles apply to preprod: %+v", r)
		}
	}
	for _, r := range deriveProtocolVenues("mainnet", profiles, false, nil, false) {
		if r.Liquidity != nil {
			t.Fatalf("failed aggregate must be null for %s", r.Venue)
		}
	}
}

func TestProtocolVenueListMatchesOpenAPIVenueEnum(t *testing.T) {
	enum, _ := object(object(object(contract["components"])["schemas"])["Venue"])["enum"].([]any)
	var want []string
	for _, v := range enum {
		want = append(want, v.(string))
	}
	if !reflect.DeepEqual(want, protocolVenues) {
		t.Fatalf("protocolVenues %v differ from the OpenAPI Venue enum %v", protocolVenues, want)
	}
}

func TestProtocolLiquidityKeepsKnownZeroDistinctFromUnknown(t *testing.T) {
	liquidity := map[string]store.ProtocolVenueLiquidity{"wayup": {ListingCount: 3, Sales: map[string]store.ProtocolSalesWindow{
		"1d": {Count: 1, VolumeLovelace: "9007199254740993"}, "7d": {Count: 2, VolumeLovelace: "9007199254740995"}, "30d": {Count: 5, VolumeLovelace: "90071992547409930000"}}}}
	rows := deriveProtocolVenues("mainnet", registry.MarketProfilesList(), false, liquidity, true)
	for _, r := range rows {
		if r.Liquidity == nil {
			t.Fatalf("successful aggregate must not be null: %s", r.Venue)
		}
		switch r.Venue {
		case "wayup":
			if r.Liquidity.ListingCount != 3 || r.Liquidity.Sales["1d"].VolumeLovelace != "9007199254740993" || r.Liquidity.Sales["30d"].VolumeLovelace != "90071992547409930000" {
				t.Fatalf("wayup liquidity: %+v", r.Liquidity)
			}
		default:
			if r.Liquidity.ListingCount != 0 || r.Liquidity.Sales["7d"] != (protocolSales{0, "0"}) {
				t.Fatalf("known-empty venue: %+v", r.Liquidity)
			}
		}
	}
}

type fakeProtocolSources struct {
	tipValue  *protocolTipObservation
	tipErr    error
	covered   *int64
	coveredEr error
	liq       map[string]store.ProtocolVenueLiquidity
	liqErr    error
	trading   bool
	calls     atomic.Int32
}

func (f *fakeProtocolSources) tip(context.Context) (*protocolTipObservation, error) {
	f.calls.Add(1)
	return f.tipValue, f.tipErr
}
func (f *fakeProtocolSources) coveredSlot(context.Context) (*int64, error) {
	return f.covered, f.coveredEr
}
func (f *fakeProtocolSources) liquidity(context.Context) (map[string]store.ProtocolVenueLiquidity, error) {
	return f.liq, f.liqErr
}
func (f *fakeProtocolSources) tradingAvailable(context.Context) bool { return f.trading }

func TestProtocolPartialFailuresNeverBecomeZeroAndTotalFailureIsAnError(t *testing.T) {
	now := time.Now()
	good := func() *fakeProtocolSources {
		return &fakeProtocolSources{tipValue: &protocolTipObservation{50000, now}, covered: i64(40000), liq: map[string]store.ProtocolVenueLiquidity{}}
	}
	build := func(f *fakeProtocolSources) protocolChain {
		snap, err := collectProtocol(context.Background(), f)
		if err != nil {
			t.Fatal(err)
		}
		return buildProtocolOverview("mainnet", snap, time.Now()).Chains[0]
	}
	ok := build(good())
	if ok.Tip.Status != "ok" || str(ok.Tip.DistanceSlots) != "7840" || ok.Venues[0].Liquidity == nil {
		t.Fatalf("healthy read: %+v", ok.Tip)
	}
	f := good()
	f.tipValue, f.tipErr = nil, errors.New("raw upstream reason with secrets")
	down := build(f)
	if down.Tip.Status != "unavailable" || down.Tip.ObservedSlot != nil || down.Tip.StableTargetSlot != nil || down.Tip.DistanceSlots != nil || len(down.Venues) != len(protocolVenues) || down.Venues[1].Liquidity == nil {
		t.Fatalf("failed tip must be unavailable with venues intact: %+v", down)
	}
	f = good()
	f.liq, f.liqErr = nil, errors.New("database down")
	noLiquidity := build(f)
	for _, v := range noLiquidity.Venues {
		if v.Liquidity != nil {
			t.Fatalf("failed aggregate must be null for every venue: %+v", v)
		}
	}
	if noLiquidity.Tip.Status != "ok" {
		t.Fatalf("tip must survive a failed aggregate: %+v", noLiquidity.Tip)
	}
	f = good()
	f.covered, f.coveredEr = nil, errors.New("cursor read failed")
	noCursor := build(f)
	if noCursor.Tip.CoveredSlot != nil || noCursor.Tip.DistanceSlots != nil || noCursor.Tip.Status != "ok" {
		t.Fatalf("failed cursor read: %+v", noCursor.Tip)
	}
	all := &fakeProtocolSources{tipErr: errors.New("a"), coveredEr: errors.New("b"), liqErr: errors.New("c")}
	if _, err := collectProtocol(context.Background(), all); err == nil {
		t.Fatal("total failure must be an API error")
	} else {
		var public publicError
		if !errors.As(err, &public) || public.Status != 503 || public.Message != "Protocol facts are temporarily unavailable." {
			t.Fatalf("total failure must be the generic 503: %v", err)
		}
	}
}

func TestProtocolResponseMatchesContractAndExposesOnlyPublicFacts(t *testing.T) {
	now := time.Now()
	f := &fakeProtocolSources{tipValue: &protocolTipObservation{123456789, now}, covered: i64(123000000), liq: map[string]store.ProtocolVenueLiquidity{
		"aggro": {ListingCount: 2, Sales: map[string]store.ProtocolSalesWindow{"1d": {Count: 1, VolumeLovelace: "5000000"}, "7d": {Count: 3, VolumeLovelace: "15000000"}, "30d": {Count: 9, VolumeLovelace: "45000000"}}}}}
	snap, err := collectProtocol(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	overview := buildProtocolOverview("mainnet", snap, time.Now())
	projected, err := projectResponse("GET /protocol", overview)
	if err != nil {
		t.Fatalf("response violates the OpenAPI contract: %v", err)
	}
	raw, err := json.Marshal(projected)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		GeneratedAt string `json:"generatedAt"`
		Chains      []struct {
			Chain   string           `json:"chain"`
			Network string           `json:"network"`
			Tip     map[string]any   `json:"tip"`
			Venues  []map[string]any `json:"venues"`
		} `json:"chains"`
	}
	if err = json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if _, err = time.Parse(time.RFC3339, wire.GeneratedAt); err != nil || len(wire.Chains) != 1 || wire.Chains[0].Chain != "cardano" || wire.Chains[0].Network != "mainnet" || len(wire.Chains[0].Venues) != len(protocolVenues) {
		t.Fatalf("unexpected wire shape: %s", raw)
	}
	tip := wire.Chains[0].Tip
	if tip["status"] != "ok" || tip["observedSlot"] != "123456789" || tip["stableTargetSlot"] != "123454629" || tip["coveredSlot"] != "123000000" || tip["distanceSlots"] != "454629" || tip["stabilitySlots"] != float64(2160) {
		t.Fatalf("tip wire: %v", tip)
	}
	for _, forbidden := range []string{"processId", "owner", "lease", "queue", "admission", "error", "reason"} {
		if strings.Contains(strings.ToLower(string(raw)), strings.ToLower(forbidden)) {
			t.Fatalf("response exposes %q: %s", forbidden, raw)
		}
	}
	// Failed reads still satisfy the contract with explicit nulls.
	f = &fakeProtocolSources{tipErr: errors.New("x"), coveredEr: errors.New("z"), liqErr: errors.New("y")}
	snap, err = collectProtocol(context.Background(), f)
	if err == nil {
		t.Fatalf("expected total failure, got %+v", snap)
	}
	f.coveredEr = nil
	snap, err = collectProtocol(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	projected, err = projectResponse("GET /protocol", buildProtocolOverview("mainnet", snap, time.Now()))
	if err != nil {
		t.Fatalf("degraded response violates the contract: %v", err)
	}
	raw, _ = json.Marshal(projected)
	if !strings.Contains(string(raw), `"liquidity":null`) || !strings.Contains(string(raw), `"status":"unavailable"`) || !strings.Contains(string(raw), `"observedSlot":null`) {
		t.Fatalf("unknown values must be explicit nulls: %s", raw)
	}
}

func TestProtocolRouteHasAnonymousCachePolicy(t *testing.T) {
	r := httptest.NewRequest("GET", "https://api.example/protocol", nil)
	r.Pattern = "GET /protocol"
	if anonymousReadTTL(r) != 5*time.Second {
		t.Fatal("GET /protocol must be cached for the market TTL")
	}
	r.Header.Set("Cookie", "session=private")
	if anonymousReadTTL(r) != 0 {
		t.Fatal("credentialed reads must bypass the shared cache")
	}
	if projectedSchema := object(object(object(object(object(object(contract["paths"])["/protocol"])["get"])["responses"])["200"])["content"]); projectedSchema == nil {
		t.Fatal("OpenAPI path missing")
	}
}

func TestProtocolMemoComputesOncePerTTLAndNeverCachesErrors(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC).UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()) }
	var memo protocolMemo
	var computes atomic.Int32
	release := make(chan struct{})
	compute := func(context.Context) (*protocolSnapshot, error) {
		computes.Add(1)
		<-release
		return &protocolSnapshot{generatedAt: now()}, nil
	}
	var wg sync.WaitGroup
	results := make([]*protocolSnapshot, 20)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, err := memo.get(context.Background(), now, compute)
			if err != nil {
				t.Error(err)
			}
			results[i] = v
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if computes.Load() != 1 {
		t.Fatalf("concurrent callers must share one computation, got %d", computes.Load())
	}
	for _, r := range results {
		if r != results[0] {
			t.Fatal("callers received different snapshots")
		}
	}
	clock.Add(int64(protocolMemoTTL - time.Second))
	if _, err := memo.get(context.Background(), now, compute); err != nil || computes.Load() != 1 {
		t.Fatalf("fresh memo must be reused: %v %d", err, computes.Load())
	}
	clock.Add(int64(2 * time.Second))
	if _, err := memo.get(context.Background(), now, compute); err != nil || computes.Load() != 2 {
		t.Fatalf("expired memo must recompute once: %v %d", err, computes.Load())
	}
	// A failure is returned and not retained; the next call retries.
	clock.Add(int64(protocolMemoTTL + time.Second))
	failures := 0
	fail := func(context.Context) (*protocolSnapshot, error) { failures++; return nil, unavailable("down") }
	if _, err := memo.get(context.Background(), now, fail); err == nil {
		t.Fatal("failure must surface")
	}
	if _, err := memo.get(context.Background(), now, fail); err == nil || failures != 2 {
		t.Fatalf("errors must not be memoized: %d", failures)
	}
}

func TestProtocolMemoCanceledLeaderDoesNotFailWaiters(t *testing.T) {
	var memo protocolMemo
	started, release := make(chan struct{}), make(chan struct{})
	compute := func(ctx context.Context) (*protocolSnapshot, error) {
		close(started)
		<-release
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return &protocolSnapshot{generatedAt: time.Now()}, nil
	}
	leaderCtx, cancel := context.WithCancel(context.Background())
	leaderDone := make(chan error, 1)
	go func() { _, err := memo.get(leaderCtx, time.Now, compute); leaderDone <- err }()
	<-started
	waiter := make(chan error, 1)
	go func() { _, err := memo.get(context.Background(), time.Now, compute); waiter <- err }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-leaderDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("leader should observe its own cancellation: %v", err)
	}
	close(release)
	if err := <-waiter; err != nil {
		t.Fatalf("waiter failed because the leader left: %v", err)
	}
}

func TestProtocolMemoRecoversFromPanickingComputation(t *testing.T) {
	var memo protocolMemo
	_, err := memo.get(context.Background(), time.Now, func(context.Context) (*protocolSnapshot, error) { panic("boom") })
	if err == nil {
		t.Fatal("panic must become an error")
	}
	if _, err = memo.get(context.Background(), time.Now, func(context.Context) (*protocolSnapshot, error) { return &protocolSnapshot{}, nil }); err != nil {
		t.Fatalf("flight must be released after a panic: %v", err)
	}
}

func TestProtocolHandlerReturnsMemoizedDocumentThroughWrap(t *testing.T) {
	f := &fakeProtocolSources{tipValue: &protocolTipObservation{1000000, time.Now()}, covered: i64(10), liq: map[string]store.ProtocolVenueLiquidity{}}
	var memo protocolMemo
	op := func(r *http.Request) (any, error) {
		snap, err := memo.get(r.Context(), time.Now, func(ctx context.Context) (*protocolSnapshot, error) { return collectProtocol(ctx, f) })
		if err != nil {
			return nil, err
		}
		return buildProtocolOverview("mainnet", snap, time.Now()), nil
	}
	s := Server{}
	for i := 0; i < 3; i++ {
		r := httptest.NewRequest("GET", "https://api.example/protocol", nil)
		r.Pattern = "GET /protocol"
		w := httptest.NewRecorder()
		s.wrap(op, 0)(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"venue":"tokhun"`) || w.Header().Get("Cache-Control") != "public, max-age=0, s-maxage=5, must-revalidate" {
			t.Fatalf("status=%d cache=%q body=%s", w.Code, w.Header().Get("Cache-Control"), w.Body.String())
		}
	}
	if f.calls.Load() != 1 {
		t.Fatalf("tip must be read at most once per memo window, got %d", f.calls.Load())
	}
}
