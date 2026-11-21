package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestProtocolLiquidityGroupsListingsAndSalesByVenueWithExactVolume(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p := strings.Repeat("a", 56)
	now := time.Now().UnixMilli()
	hour := int64(time.Hour / time.Millisecond)
	listing := func(id, venue string, n int) {
		t.Helper()
		unit := p + fmt.Sprintf("%02x", n)
		d := Document{"id": id, "chain": "cardano", "venue": venue, "seller": "owner", "priceLovelace": "5000000", "listedAtMs": now,
			"collectionPolicyId": p, "asset": Document{"unit": unit, "policyId": p, "assetName": fmt.Sprintf("%02x", n), "quantity": "1"}, "utxo": Document{"txHash": strings.Repeat("e", 64), "index": n}}
		if venue == "" {
			delete(d, "venue")
		}
		if err := UpsertListing(ctx, db.Pool, d, "protocol"); err != nil {
			t.Fatal(err)
		}
	}
	listing("l1", "aggro", 1)
	listing("l2", "aggro", 2)
	listing("l3", "jpg-v2", 3)
	listing("l4", "", 4) // unattributable rows are omitted, never counted as a venue
	sale := func(id, venue, price string, ago int64) {
		t.Helper()
		unit := p + "01"
		d := Document{"id": id, "chain": "cardano", "asset": Document{"unit": unit, "policyId": p, "assetName": "01", "quantity": "1"}, "collectionPolicyId": p,
			"priceLovelace": price, "soldAtMs": now - ago, "name": id}
		if venue != "" {
			d["venue"] = venue
		}
		if err := UpsertSale(ctx, db.Pool, d); err != nil {
			t.Fatal(err)
		}
	}
	// Values beyond float64 precision prove exact integer arithmetic.
	sale("s1", "aggro", "9007199254740993", hour)      // 1d, 7d, 30d
	sale("s2", "aggro", "9007199254740993", 3*24*hour) // 7d, 30d
	sale("s3", "aggro", "1", 20*24*hour)               // 30d only
	sale("s4", "aggro", "999", 31*24*hour)             // outside every window
	sale("s5", "wayup", "2500000", 2*hour)             // 1d
	sale("s6", "", "777", hour)                        // no venue: omitted
	got, err := db.ProtocolLiquidity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	aggro := got["aggro"]
	if aggro.ListingCount != 2 || aggro.Sales["1d"] != (ProtocolSalesWindow{1, "9007199254740993"}) ||
		aggro.Sales["7d"] != (ProtocolSalesWindow{2, "18014398509481986"}) || aggro.Sales["30d"] != (ProtocolSalesWindow{3, "18014398509481987"}) {
		t.Fatalf("aggro: %+v", aggro)
	}
	if got["jpg-v2"].ListingCount != 1 || got["jpg-v2"].Sales["30d"] != (ProtocolSalesWindow{0, "0"}) {
		t.Fatalf("jpg-v2: %+v", got["jpg-v2"])
	}
	if got["wayup"].ListingCount != 0 || got["wayup"].Sales["1d"] != (ProtocolSalesWindow{1, "2500000"}) || got["wayup"].Sales["30d"] != (ProtocolSalesWindow{1, "2500000"}) {
		t.Fatalf("wayup: %+v", got["wayup"])
	}
	if _, ok := got[""]; ok || len(got) != 3 {
		t.Fatalf("unattributable rows leaked: %+v", got)
	}
	// Volume semantics equal the home rollup: the 1d aggregate over all venues is
	// the same sum RefreshHome stores as volume24hLovelace.
	var home string
	if err = db.Pool.QueryRow(ctx, `SELECT COALESCE(sum(price_lovelace::numeric),0)::text FROM sales WHERE sold_at_ms>EXTRACT(EPOCH FROM now()-interval '1 day')*1000`).Scan(&home); err != nil {
		t.Fatal(err)
	}
	// s6 has no venue, so it is in the home total but in no venue bucket.
	if home != "9007199257241770" {
		t.Fatalf("home 24h volume fixture drifted: %s", home)
	}
}

const rollupHash = "00000000000000000000000000000000000000000000000000000000000000cd"

// seedSource inserts a chain-source worker observation. heartbeatAge is how old
// the process row is; the lease is live unless leaseLive is false.
func seedSource(t *testing.T, db *DB, owner string, slot int64, hash string, observedAt time.Time, heartbeatAge time.Duration, leaseLive bool, version int) {
	t.Helper()
	ctx := context.Background()
	metrics := fmt.Sprintf(`{"schemaVersion":%d,"chainTip":{"slot":%d,"blockHash":%q,"observedAt":%q}}`, version, slot, hash, observedAt.UTC().Format(time.RFC3339Nano))
	if _, err := db.Pool.Exec(ctx, `DELETE FROM operations.worker_processes`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `DELETE FROM operations.worker_leases`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO operations.worker_processes(process_id,network,observed_at,metrics) VALUES($1,'mainnet',clock_timestamp()-make_interval(secs=>$2::float8),$3::jsonb)`, owner, heartbeatAge.Seconds(), metrics); err != nil {
		t.Fatal(err)
	}
	until := "clock_timestamp()+interval '1 minute'"
	if !leaseLive {
		until = "clock_timestamp()-interval '1 minute'"
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO operations.worker_leases(name,owner,fence,lease_until) VALUES('chain-source:mainnet',$1,1,`+until+`)`, owner); err != nil {
		t.Fatal(err)
	}
}

func TestProtocolRollupFactsValidateTheNodeHeadLikeTheConsole(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	now := time.Now()
	read := func() *ProtocolRollup {
		t.Helper()
		if err := db.RefreshProtocolFacts(ctx, "mainnet", time.Now()); err != nil {
			t.Fatal(err)
		}
		row, err := db.ReadProtocolRollup(ctx)
		if err != nil || row == nil {
			t.Fatalf("row: %v %v", row, err)
		}
		return row
	}
	// No source and no cursor yet: a row exists with nothing known.
	row := read()
	if row.Tip != nil || row.CoveredSlot != nil || row.Liquidity != nil || row.Network != "mainnet" || row.SchemaVersion != 1 {
		t.Fatalf("empty facts: %+v", row)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',4,120,$1,'watch',100,1)`, strings.Repeat("b", 64)); err != nil {
		t.Fatal(err)
	}
	seedSource(t, db, "p1", 5000, rollupHash, now.Add(-3*time.Second), 2*time.Second, true, 1)
	row = read()
	if row.Tip == nil || row.Tip.Slot != 5000 || row.Tip.BlockHash != rollupHash || row.CoveredSlot == nil || *row.CoveredSlot != 100 {
		t.Fatalf("valid head: %+v", row)
	}
	good := row.Tip.ObservedAt
	// Each invalid head leaves the stored observation in place (it ages to stale).
	for name, seed := range map[string]func(){
		"bad hash":          func() { seedSource(t, db, "p1", 6000, "XYZ", now, time.Second, true, 1) },
		"heartbeat too old": func() { seedSource(t, db, "p1", 6000, rollupHash, now, 46*time.Second, true, 1) },
		"future observed":   func() { seedSource(t, db, "p1", 6000, rollupHash, now.Add(time.Minute), time.Second, true, 1) },
		"lease not live":    func() { seedSource(t, db, "p1", 6000, rollupHash, now, time.Second, false, 1) },
		"unknown schema":    func() { seedSource(t, db, "p1", 6000, rollupHash, now, time.Second, true, 2) },
		"negative slot":     func() { seedSource(t, db, "p1", -1, rollupHash, now, time.Second, true, 1) },
	} {
		seed()
		if got := read(); got.Tip == nil || got.Tip.Slot != 5000 || !got.Tip.ObservedAt.Equal(good) {
			t.Fatalf("%s replaced the stored head: %+v", name, got.Tip)
		}
	}
	// An older observation never replaces a newer stored tip.
	seedSource(t, db, "p1", 4000, rollupHash, now.Add(-10*time.Second), time.Second, true, 1)
	if got := read(); got.Tip.Slot != 5000 {
		t.Fatalf("older tip overwrote newer: %+v", got.Tip)
	}
	// A newer valid one does.
	seedSource(t, db, "p1", 7000, rollupHash, now, time.Second, true, 1)
	if got := read(); got.Tip.Slot != 7000 {
		t.Fatalf("newer tip not stored: %+v", got.Tip)
	}
	// Covered slot follows the cursor, and liquidity written earlier survives a facts refresh.
	if _, err := db.Pool.Exec(ctx, `UPDATE chain_history_cursor SET covered_slot=250 WHERE chain='cardano'`); err != nil {
		t.Fatal(err)
	}
	if wrote, err := db.RefreshProtocolLiquidity(ctx, "mainnet", time.Minute, time.Now()); err != nil || !wrote {
		t.Fatalf("liquidity: %v %v", wrote, err)
	}
	if got := read(); *got.CoveredSlot != 250 || got.Liquidity == nil || got.Tip.Slot != 7000 {
		t.Fatalf("facts refresh lost data: %+v", got)
	}
}

func TestProtocolRollupLiquiditySingleWriterAndLastGoodRetention(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p := strings.Repeat("a", 56)
	if err := UpsertListing(ctx, db.Pool, Document{"id": "l1", "chain": "cardano", "venue": "aggro", "seller": "o", "priceLovelace": "5", "listedAtMs": int64(1),
		"collectionPolicyId": p, "asset": Document{"unit": p + "01", "policyId": p, "assetName": "01", "quantity": "1"}, "utxo": Document{"txHash": strings.Repeat("e", 64), "index": 1}}, "r"); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	if wrote, err := db.RefreshProtocolLiquidity(ctx, "mainnet", time.Minute, t0); err != nil || !wrote {
		t.Fatalf("first computation: %v %v", wrote, err)
	}
	row, _ := db.ReadProtocolRollup(ctx)
	if row == nil || row.Liquidity == nil || row.Liquidity.Venues["aggro"].ListingCount != 1 || row.Tip != nil {
		t.Fatalf("row after first computation: %+v", row)
	}
	// Within the interval nothing recomputes, even from another replica.
	if wrote, err := db.RefreshProtocolLiquidity(ctx, "mainnet", time.Minute, t0.Add(30*time.Second)); err != nil || wrote {
		t.Fatalf("fresh aggregate recomputed: %v %v", wrote, err)
	}
	// Another replica holding the liquidity lock makes this one skip without waiting.
	holder, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = holder.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, protocolLiquidityLock); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	wrote, err := db.RefreshProtocolLiquidity(ctx, "mainnet", time.Minute, t0.Add(2*time.Minute))
	holder.Rollback(ctx)
	if err != nil || wrote || time.Since(start) > 2*time.Second {
		t.Fatalf("lock holder not respected: %v %v %v", wrote, err, time.Since(start))
	}
	// A failed refresh keeps the last good aggregate and its computedAt.
	if _, err = db.Pool.Exec(ctx, `ALTER TABLE catalogue.listings RENAME TO listings_gone`); err != nil {
		t.Fatal(err)
	}
	_, err = db.RefreshProtocolLiquidity(ctx, "mainnet", time.Minute, t0.Add(3*time.Minute))
	if _, e := db.Pool.Exec(ctx, `ALTER TABLE catalogue.listings_gone RENAME TO listings`); e != nil {
		t.Fatal(e)
	}
	if err == nil {
		t.Fatal("expected the refresh to fail")
	}
	row, _ = db.ReadProtocolRollup(ctx)
	if row.Liquidity == nil || row.Liquidity.Venues["aggro"].ListingCount != 1 || row.Liquidity.ComputedAt.After(t0.Add(time.Second)) {
		t.Fatalf("last good aggregate lost: %+v", row.Liquidity)
	}
	// A computedAt ahead of this clock (another broker's skew) counts as fresh:
	// no aggregate is computed. Renaming the table would fail any computation.
	if _, err = db.Pool.Exec(ctx, `ALTER TABLE catalogue.listings RENAME TO listings_gone`); err != nil {
		t.Fatal(err)
	}
	wrote, err = db.RefreshProtocolLiquidity(ctx, "mainnet", time.Minute, t0.Add(-time.Hour))
	if _, e := db.Pool.Exec(ctx, `ALTER TABLE catalogue.listings_gone RENAME TO listings`); e != nil {
		t.Fatal(e)
	}
	if err != nil || wrote {
		t.Fatalf("future computedAt must skip before any work: %v %v", wrote, err)
	}
	// An older computation never replaces a newer aggregate.
	if wrote, err = db.RefreshProtocolLiquidity(ctx, "mainnet", time.Second, t0.Add(-time.Hour)); err != nil || wrote {
		t.Fatalf("older writer overwrote: %v %v", wrote, err)
	}
}

func TestProtocolRollupInvalidRowIsReportedAndRepaired(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO operations.home_rollups(scope,body) VALUES($1,'{"schemaVersion":9}'::jsonb)`, ProtocolRollupScope); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ReadProtocolRollup(ctx); err != ErrProtocolRollupInvalid {
		t.Fatalf("invalid row: %v", err)
	}
	if err := db.RefreshProtocolFacts(ctx, "mainnet", time.Now()); err != nil {
		t.Fatal(err)
	}
	if row, err := db.ReadProtocolRollup(ctx); err != nil || row == nil {
		t.Fatalf("not repaired: %v %v", row, err)
	}
}

func TestMergeProtocolFactsKeepsNewerTipAndResetsOnNetworkChange(t *testing.T) {
	now := time.Now()
	tip := func(slot int64, at time.Time) *ProtocolRollupTip {
		return &ProtocolRollupTip{Slot: slot, BlockHash: rollupHash, ObservedAt: at}
	}
	covered := int64(7)
	first := MergeProtocolFacts(nil, "mainnet", tip(10, now), &covered, now)
	older := MergeProtocolFacts(&first, "mainnet", tip(9, now.Add(-time.Second)), nil, now)
	if older.Tip.Slot != 10 || older.CoveredSlot != nil {
		t.Fatalf("older tip / covered: %+v", older)
	}
	if got := MergeProtocolFacts(&first, "mainnet", tip(10, now.Add(time.Second)), &covered, now); got.Tip.ObservedAt.Before(now.Add(time.Second)) {
		t.Fatal("equal-or-newer observation must update")
	}
	if got := MergeProtocolFacts(&first, "preprod", nil, nil, now); got.Tip != nil || got.Network != "preprod" {
		t.Fatalf("network change must not carry facts: %+v", got)
	}
	if ValidProtocolTip(&ProtocolRollupTip{Slot: maxJSSafeSlot + 1, BlockHash: rollupHash, ObservedAt: now}) || ValidProtocolTip(&ProtocolRollupTip{Slot: 1, BlockHash: "ab", ObservedAt: now}) || ValidProtocolTip(nil) {
		t.Fatal("invalid tips accepted")
	}
}

func TestMergeProtocolFactsHistoryCadenceCapWindowAndSkew(t *testing.T) {
	base := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	tip := func(slot int64, at time.Time) *ProtocolRollupTip {
		return &ProtocolRollupTip{Slot: slot, BlockHash: rollupHash, ObservedAt: at}
	}
	covered := int64(7)
	row := MergeProtocolFacts(nil, "mainnet", tip(100, base), &covered, base)
	if len(row.History) != 1 || row.History[0].TipSlot == nil || *row.History[0].TipSlot != 100 || *row.History[0].CoveredSlot != 7 || !row.History[0].At.Equal(base) {
		t.Fatalf("first sample: %+v", row.History)
	}
	// Under five minutes: no sample. At exactly five: one.
	row = MergeProtocolFacts(&row, "mainnet", tip(101, base.Add(time.Minute)), &covered, base.Add(5*time.Minute-time.Nanosecond))
	if len(row.History) != 1 {
		t.Fatalf("sampled too early: %+v", row.History)
	}
	row = MergeProtocolFacts(&row, "mainnet", tip(102, base.Add(5*time.Minute)), &covered, base.Add(5*time.Minute))
	if len(row.History) != 2 || *row.History[1].TipSlot != 102 {
		t.Fatalf("missing five minute sample: %+v", row.History)
	}
	// A skewed clock behind the newest sample neither reorders nor duplicates.
	row = MergeProtocolFacts(&row, "mainnet", nil, &covered, base.Add(time.Minute))
	if len(row.History) != 2 || !row.History[0].At.Equal(base) || !row.History[1].At.Equal(base.Add(5*time.Minute)) {
		t.Fatalf("skewed clock changed history: %+v", row.History)
	}
	// Unknown facts are stored as null, never zero (the tip is not fresh here).
	row = MergeProtocolFacts(&row, "mainnet", nil, nil, base.Add(10*time.Minute))
	last := row.History[len(row.History)-1]
	if len(row.History) != 3 || last.TipSlot != nil || last.CoveredSlot != nil {
		t.Fatalf("null facts: %+v", row.History)
	}
	// 24 h window and 288 cap: 400 samples five minutes apart keep only the newest 288.
	var long ProtocolRollup
	for i := 0; i < 400; i++ {
		long = MergeProtocolFacts(&long, "mainnet", nil, &covered, base.Add(time.Duration(i)*5*time.Minute))
	}
	if len(long.History) != ProtocolHistoryMaxSamples {
		t.Fatalf("cap: %d", len(long.History))
	}
	for i := 1; i < len(long.History); i++ {
		if !long.History[i].At.After(long.History[i-1].At) {
			t.Fatal("history not strictly ordered")
		}
	}
	// A gap longer than the window drops everything older than 24 h.
	old := MergeProtocolFacts(nil, "mainnet", nil, &covered, base)
	later := base.Add(25 * time.Hour)
	old = MergeProtocolFacts(&old, "mainnet", nil, &covered, later)
	if len(old.History) != 1 || !old.History[0].At.Equal(later) {
		t.Fatalf("window: %+v", old.History)
	}
}

func TestProtocolRollupHistoryPersistsAndLegacyRowsStillRead(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	// Legacy row: no history key at all.
	if _, err := db.Pool.Exec(ctx, `INSERT INTO home_rollups(scope,body) VALUES($1,$2::jsonb)`, ProtocolRollupScope,
		`{"schemaVersion":1,"network":"mainnet","tip":null,"coveredSlot":5,"liquidity":null,"updatedAt":"2026-11-20T12:00:00Z"}`); err != nil {
		t.Fatal(err)
	}
	row, err := db.ReadProtocolRollup(ctx)
	if err != nil || row == nil || row.History != nil || *row.CoveredSlot != 5 {
		t.Fatalf("legacy row: %+v %v", row, err)
	}
	// The next locked facts write adds the first sample; an immediate second one adds none.
	for i := 0; i < 2; i++ {
		if err = db.RefreshProtocolFacts(ctx, "mainnet", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	row, err = db.ReadProtocolRollup(ctx)
	if err != nil || len(row.History) != 1 || row.History[0].TipSlot != nil || row.History[0].CoveredSlot != nil {
		t.Fatalf("history after refresh: %+v %v", row.History, err)
	}
}

func TestMergeProtocolFactsHistorySkipsStaleTipsAndPrunesFutureSamples(t *testing.T) {
	base := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	covered := int64(7)
	// A head observed over two minutes ago is stored but never sampled.
	stale := &ProtocolRollupTip{Slot: 100, BlockHash: rollupHash, ObservedAt: base.Add(-ProtocolTipFreshness - time.Second)}
	row := MergeProtocolFacts(nil, "mainnet", stale, &covered, base)
	if row.Tip == nil || len(row.History) != 1 || row.History[0].TipSlot != nil || *row.History[0].CoveredSlot != 7 {
		t.Fatalf("stale head sampled: %+v", row.History)
	}
	// Exactly at the bound is fresh; a head from the future is not sampled.
	edge := &ProtocolRollupTip{Slot: 101, BlockHash: rollupHash, ObservedAt: base.Add(5*time.Minute - ProtocolTipFreshness)}
	row = MergeProtocolFacts(&row, "mainnet", edge, &covered, base.Add(5*time.Minute))
	if len(row.History) != 2 || row.History[1].TipSlot == nil || *row.History[1].TipSlot != 101 {
		t.Fatalf("fresh head at the bound: %+v", row.History)
	}
	future := &ProtocolRollupTip{Slot: 102, BlockHash: rollupHash, ObservedAt: base.Add(11 * time.Minute)}
	row = MergeProtocolFacts(&row, "mainnet", future, &covered, base.Add(10*time.Minute))
	if len(row.History) != 3 || row.History[2].TipSlot != nil {
		t.Fatalf("future head sampled: %+v", row.History)
	}
	// A sample from a clock running ahead is pruned instead of freezing appends.
	ahead := ProtocolRollup{SchemaVersion: 1, Network: "mainnet", History: []ProtocolHistorySample{{At: base}, {At: base.Add(48 * time.Hour)}}}
	got := MergeProtocolFacts(&ahead, "mainnet", nil, &covered, base.Add(10*time.Minute))
	if len(got.History) != 2 || !got.History[0].At.Equal(base) || !got.History[1].At.Equal(base.Add(10*time.Minute)) {
		t.Fatalf("future sample blocked history: %+v", got.History)
	}
}
