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
	row     *store.ProtocolRollup
	rowErr  error
	trading bool
	panics  bool
	calls   atomic.Int32
}

func (f *fakeProtocolSources) rollup(context.Context) (*store.ProtocolRollup, error) {
	f.calls.Add(1)
	if f.panics {
		panic("boom")
	}
	return f.row, f.rowErr
}
func (f *fakeProtocolSources) tradingAvailable(context.Context) bool { return f.trading }

const testHash = "00000000000000000000000000000000000000000000000000000000000000ab"

func rollupRow(now time.Time, tipSlot int64, tipAge time.Duration, covered *int64, liq map[string]store.ProtocolVenueLiquidity, liqAge time.Duration) *store.ProtocolRollup {
	row := &store.ProtocolRollup{SchemaVersion: 1, Network: "mainnet", CoveredSlot: covered, UpdatedAt: now}
	if tipSlot >= 0 {
		row.Tip = &store.ProtocolRollupTip{Slot: tipSlot, BlockHash: testHash, ObservedAt: now.Add(-tipAge)}
	}
	if liq != nil {
		row.Liquidity = &store.ProtocolRollupLiquidity{ComputedAt: now.Add(-liqAge), Venues: liq}
	}
	return row
}

func TestProtocolMissingAndInvalidRowsBecomeUnknownNeverZero(t *testing.T) {
	now := time.Now()
	build := func(f *fakeProtocolSources) protocolChain {
		snap, err := collectProtocol(context.Background(), f, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		return buildProtocolOverview("mainnet", snap, time.Now()).Chains[0]
	}
	healthy := build(&fakeProtocolSources{row: rollupRow(now, 50000, time.Second, i64(40000), map[string]store.ProtocolVenueLiquidity{}, time.Second)})
	if healthy.Tip.Status != "ok" || str(healthy.Tip.DistanceSlots) != "7840" || healthy.Venues[0].Liquidity == nil {
		t.Fatalf("healthy: %+v", healthy.Tip)
	}
	for name, f := range map[string]*fakeProtocolSources{
		"absent row":        {},
		"invalid row":       {rowErr: store.ErrProtocolRollupInvalid},
		"other network":     {row: &store.ProtocolRollup{SchemaVersion: 1, Network: "preprod", Tip: &store.ProtocolRollupTip{Slot: 5, BlockHash: testHash, ObservedAt: now}}},
		"tip without hash":  {row: &store.ProtocolRollup{SchemaVersion: 1, Network: "mainnet", Tip: &store.ProtocolRollupTip{Slot: 5, ObservedAt: now}}},
		"tip negative slot": {row: &store.ProtocolRollup{SchemaVersion: 1, Network: "mainnet", Tip: &store.ProtocolRollupTip{Slot: -1, BlockHash: testHash, ObservedAt: now}}},
	} {
		c := build(f)
		if c.Tip.Status != "unavailable" || c.Tip.ObservedSlot != nil || c.Tip.StableTargetSlot != nil || c.Tip.DistanceSlots != nil || len(c.Venues) != len(protocolVenues) {
			t.Fatalf("%s: %+v", name, c.Tip)
		}
		for _, v := range c.Venues {
			if v.Liquidity != nil {
				t.Fatalf("%s: liquidity must be null: %+v", name, v)
			}
		}
	}
	// Tip stored, no liquidity yet: tip still served, liquidity null.
	c := build(&fakeProtocolSources{row: rollupRow(now, 50000, time.Second, nil, nil, 0)})
	if c.Tip.Status != "ok" || c.Tip.CoveredSlot != nil || c.Tip.DistanceSlots != nil || c.Venues[0].Liquidity != nil {
		t.Fatalf("partial row: %+v", c.Tip)
	}
	// An old tip ages into stale from stored observation time alone.
	c = build(&fakeProtocolSources{row: rollupRow(now, 50000, 3*time.Minute, i64(1), map[string]store.ProtocolVenueLiquidity{}, time.Second)})
	if c.Tip.Status != "stale" || c.Tip.StableTargetSlot != nil || c.Tip.ObservedSlot == nil {
		t.Fatalf("stale: %+v", c.Tip)
	}
	// An aggregate one cadence (10 min) old, plus a missed refresh, is still shown.
	c = build(&fakeProtocolSources{row: rollupRow(now, 50000, time.Second, i64(1), map[string]store.ProtocolVenueLiquidity{}, 11*time.Minute)})
	if c.Venues[0].Liquidity == nil {
		t.Fatalf("liquidity within the 30 minute cutoff must be served: %+v", c.Venues[0])
	}
	// A last-good aggregate older than thirty minutes is unknown.
	c = build(&fakeProtocolSources{row: rollupRow(now, 50000, time.Second, i64(1), map[string]store.ProtocolVenueLiquidity{}, 31*time.Minute)})
	if c.Venues[0].Liquidity != nil || c.Tip.Status != "ok" {
		t.Fatalf("expired liquidity: %+v", c.Venues[0])
	}
	// The database being unavailable is the normal API error.
	if _, err := collectProtocol(context.Background(), &fakeProtocolSources{rowErr: errors.New("db down")}, "mainnet"); err == nil {
		t.Fatal("row read failure must be an API error")
	} else {
		var public publicError
		if !errors.As(err, &public) || public.Status != 503 || public.Message != "Protocol facts are temporarily unavailable." {
			t.Fatalf("generic 503 expected: %v", err)
		}
	}
}

func TestProtocolSourcePanicsAreContained(t *testing.T) {
	_, err := collectProtocol(context.Background(), &fakeProtocolSources{panics: true}, "mainnet")
	if err == nil {
		t.Fatal("a panicking source must surface as an error, not crash")
	}
}

func TestProtocolResponseMatchesContractAndExposesOnlyPublicFacts(t *testing.T) {
	now := time.Now()
	liq := map[string]store.ProtocolVenueLiquidity{
		"aggro": {ListingCount: 2, Sales: map[string]store.ProtocolSalesWindow{"1d": {Count: 1, VolumeLovelace: "5000000"}, "7d": {Count: 3, VolumeLovelace: "15000000"}, "30d": {Count: 9, VolumeLovelace: "45000000"}}}}
	snap, err := collectProtocol(context.Background(), &fakeProtocolSources{row: rollupRow(now, 123456789, time.Second, i64(123000000), liq, time.Second)}, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	projected, err := projectResponse("GET /protocol", buildProtocolOverview("mainnet", snap, time.Now()))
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
	for _, forbidden := range []string{"processId", "owner", "lease", "queue", "admission", "error", "reason", "blockHash"} {
		if strings.Contains(strings.ToLower(string(raw)), strings.ToLower(forbidden)) {
			t.Fatalf("response exposes %q: %s", forbidden, raw)
		}
	}
	snap, err = collectProtocol(context.Background(), &fakeProtocolSources{}, "mainnet")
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

func TestProtocolMemoWedgedComputationDoesNotBlockLaterRequests(t *testing.T) {
	var memo protocolMemo
	block := make(chan struct{})
	defer close(block)
	wedged := func(context.Context) (*protocolSnapshot, error) { <-block; return &protocolSnapshot{}, nil }
	start := time.Now()
	if _, err := memo.get(context.Background(), time.Now, wedged); err == nil {
		t.Fatal("a wedged computation must fail the waiter")
	}
	if elapsed := time.Since(start); elapsed < protocolComputeTimeout || elapsed > protocolComputeTimeout+protocolWaitMargin+2*time.Second {
		t.Fatalf("waiter gave up after %v", elapsed)
	}
	// The next request starts a fresh computation instead of joining the wedge.
	if snap, err := memo.get(context.Background(), time.Now, func(context.Context) (*protocolSnapshot, error) {
		return &protocolSnapshot{generatedAt: time.Now()}, nil
	}); err != nil || snap == nil {
		t.Fatalf("later request blocked by the wedged flight: %v", err)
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
	f := &fakeProtocolSources{row: rollupRow(time.Now(), 1000000, time.Second, i64(10), map[string]store.ProtocolVenueLiquidity{}, time.Second)}
	var memo protocolMemo
	op := func(r *http.Request) (any, error) {
		snap, err := memo.get(r.Context(), time.Now, func(ctx context.Context) (*protocolSnapshot, error) { return collectProtocol(ctx, f, "mainnet") })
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
		t.Fatalf("the row must be read at most once per memo window, got %d", f.calls.Load())
	}
}

func TestProtocolHistoryDerivesStableAndDistancePerSampleWithNulls(t *testing.T) {
	at := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	got := deriveProtocolHistory([]store.ProtocolHistorySample{
		{At: at, TipSlot: i64(10000), CoveredSlot: i64(5000)},
		{At: at.Add(5 * time.Minute), TipSlot: i64(10000), CoveredSlot: i64(9000)}, // covered ahead clamps
		{At: at.Add(10 * time.Minute), TipSlot: i64(100), CoveredSlot: i64(0)},     // young chain
		{At: at.Add(15 * time.Minute), TipSlot: nil, CoveredSlot: i64(42)},
		{At: at.Add(20 * time.Minute), TipSlot: i64(10000), CoveredSlot: nil},
		{At: at.Add(25 * time.Minute)},
	})
	want := [][5]string{
		{at.Format(time.RFC3339Nano), "10000", "5000", "7840", "2840"},
		{at.Add(5 * time.Minute).Format(time.RFC3339Nano), "10000", "9000", "7840", "0"},
		{at.Add(10 * time.Minute).Format(time.RFC3339Nano), "100", "0", "0", "0"},
		{at.Add(15 * time.Minute).Format(time.RFC3339Nano), "<nil>", "42", "<nil>", "<nil>"},
		{at.Add(20 * time.Minute).Format(time.RFC3339Nano), "10000", "<nil>", "7840", "<nil>"},
		{at.Add(25 * time.Minute).Format(time.RFC3339Nano), "<nil>", "<nil>", "<nil>", "<nil>"},
	}
	if len(got) != len(want) {
		t.Fatalf("len %d", len(got))
	}
	for i, w := range want {
		g := got[i]
		if g.At != w[0] || str(g.ObservedSlot) != w[1] || str(g.CoveredSlot) != w[2] || str(g.StableTargetSlot) != w[3] || str(g.DistanceSlots) != w[4] {
			t.Fatalf("sample %d: %+v", i, g)
		}
	}
	if empty := deriveProtocolHistory(nil); empty == nil || len(empty) != 0 {
		t.Fatal("no history must be an empty array")
	}
	many := make([]store.ProtocolHistorySample, 300)
	for i := range many {
		many[i] = store.ProtocolHistorySample{At: at.Add(time.Duration(i) * time.Minute)}
	}
	if capped := deriveProtocolHistory(many); len(capped) != 288 || capped[0].At != many[12].At.Format(time.RFC3339Nano) {
		t.Fatalf("cap keeps the newest 288: %d", len(capped))
	}
}

func TestProtocolHistoryAppearsOnTheWireAndDefaultsToEmpty(t *testing.T) {
	now := time.Now()
	row := rollupRow(now, 10000, time.Second, i64(5000), nil, time.Second)
	row.History = []store.ProtocolHistorySample{{At: now.Add(-time.Hour), TipSlot: i64(9000), CoveredSlot: i64(4000)}}
	snap, err := collectProtocol(context.Background(), &fakeProtocolSources{row: row}, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	projected, err := projectResponse("GET /protocol", buildProtocolOverview("mainnet", snap, time.Now()))
	if err != nil {
		t.Fatalf("history violates the contract: %v", err)
	}
	raw, _ := json.Marshal(projected)
	if !strings.Contains(string(raw), `"history":[{"at":`) || !strings.Contains(string(raw), `"distanceSlots":"2840"`) || strings.Contains(strings.ToLower(string(raw)), "blockhash") {
		t.Fatalf("history wire: %s", raw)
	}
	snap, _ = collectProtocol(context.Background(), &fakeProtocolSources{}, "mainnet")
	projected, err = projectResponse("GET /protocol", buildProtocolOverview("mainnet", snap, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(projected)
	if !strings.Contains(string(raw), `"history":[]`) {
		t.Fatalf("empty history: %s", raw)
	}
}
