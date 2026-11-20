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

func TestProtocolCoveredSlotIsNullWithoutCursor(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	slot, err := db.ProtocolCoveredSlot(ctx)
	if err != nil || slot != nil {
		t.Fatalf("missing cursor must be unknown, not zero: %v %v", slot, err)
	}
	if _, err = db.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',4,120,$1,'watch',100,1)`, strings.Repeat("b", 64)); err != nil {
		t.Fatal(err)
	}
	if slot, err = db.ProtocolCoveredSlot(ctx); err != nil || slot == nil || *slot != 100 {
		t.Fatalf("covered slot: %v %v", slot, err)
	}
}
