package store

import (
	"context"
	"time"
)

// ProtocolSalesWindow is one trailing-window sales aggregate. Volume is an exact
// base-10 integer string.
type ProtocolSalesWindow struct {
	Count          int64
	VolumeLovelace string
}

// ProtocolVenueLiquidity is the indexed liquidity of one venue.
type ProtocolVenueLiquidity struct {
	ListingCount int64
	Sales        map[string]ProtocolSalesWindow
}

// ProtocolWindows are the trailing sales windows reported by the protocol read.
var ProtocolWindows = []struct {
	Key  string
	Days int
}{{"1d", 1}, {"7d", 7}, {"30d", 30}}

// ProtocolLiquidity groups indexed listings and sales by the venue recorded on
// the document body. Listings are every current row of catalogue.listings and
// sales are every catalogue.sales row, exactly as the home rollup counts them:
// an order-scoped sale carries one price for the whole order, so the per-asset
// market_sale_assets projection (which repeats that price per member) is not
// used. Rows without a venue value are not attributable and are omitted.
// Volume is summed as numeric, never as float. The sales scan is one pass over
// the sales_chain_sold range for the widest window; no new index is needed.
func (db *DB) ProtocolLiquidity(ctx context.Context) (map[string]ProtocolVenueLiquidity, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out := map[string]ProtocolVenueLiquidity{}
	slot := func(venue string) ProtocolVenueLiquidity {
		v, ok := out[venue]
		if !ok {
			v.Sales = map[string]ProtocolSalesWindow{}
			for _, w := range ProtocolWindows {
				v.Sales[w.Key] = ProtocolSalesWindow{VolumeLovelace: "0"}
			}
		}
		return v
	}
	rows, err := db.Pool.Query(ctx, `SELECT body->>'venue',count(*) FROM listings WHERE chain='cardano' AND body->>'venue' IS NOT NULL GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var venue string
		var count int64
		if err = rows.Scan(&venue, &count); err != nil {
			rows.Close()
			return nil, err
		}
		v := slot(venue)
		v.ListingCount = count
		out[venue] = v
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows, err = db.Pool.Query(ctx, `WITH bounds AS(SELECT (EXTRACT(EPOCH FROM now()-interval '1 day')*1000)::bigint AS d1,(EXTRACT(EPOCH FROM now()-interval '7 days')*1000)::bigint AS d7,(EXTRACT(EPOCH FROM now()-interval '30 days')*1000)::bigint AS d30)
SELECT s.body->>'venue',
 count(*) FILTER(WHERE s.sold_at_ms>b.d1),COALESCE(sum(s.price_lovelace::numeric) FILTER(WHERE s.sold_at_ms>b.d1),0)::text,
 count(*) FILTER(WHERE s.sold_at_ms>b.d7),COALESCE(sum(s.price_lovelace::numeric) FILTER(WHERE s.sold_at_ms>b.d7),0)::text,
 count(*),COALESCE(sum(s.price_lovelace::numeric),0)::text
FROM sales s,bounds b WHERE s.chain='cardano' AND s.sold_at_ms>b.d30 AND s.body->>'venue' IS NOT NULL GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var venue, v1, v7, v30 string
		var c1, c7, c30 int64
		if err = rows.Scan(&venue, &c1, &v1, &c7, &v7, &c30, &v30); err != nil {
			return nil, err
		}
		v := slot(venue)
		v.Sales["1d"], v.Sales["7d"], v.Sales["30d"] = ProtocolSalesWindow{c1, v1}, ProtocolSalesWindow{c7, v7}, ProtocolSalesWindow{c30, v30}
		out[venue] = v
	}
	return out, rows.Err()
}

// ProtocolCoveredSlot returns the history prefix the indexer has covered, or
// nil when no history cursor exists yet (unknown, not zero).
func (db *DB) ProtocolCoveredSlot(ctx context.Context) (*int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rows, err := db.Pool.Query(ctx, `SELECT covered_slot FROM chain_history_cursor WHERE chain='cardano'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var slot int64
	if err = rows.Scan(&slot); err != nil {
		return nil, err
	}
	return &slot, rows.Err()
}
