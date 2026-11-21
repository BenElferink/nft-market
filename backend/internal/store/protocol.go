package store

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
)

// ProtocolRollupScope is the operations.home_rollups row holding the public
// protocol facts for Cardano. One row exists per chain.
const ProtocolRollupScope = "protocol:cardano"

// Advisory lock keys. The facts lock serializes every writer of the row; the
// liquidity lock admits one heavy aggregate computation cluster-wide.
const (
	protocolFactsLock     int64 = 714903601
	protocolLiquidityLock int64 = 714903602
)

const (
	protocolRollupSchemaVersion = 1
	// ProtocolHeartbeatMax mirrors the console: a source worker whose process
	// observation is older than this is not trusted to have a current head.
	ProtocolHeartbeatMax = 45 * time.Second
	// ProtocolTipFreshness mirrors the console's two minute node-head bound. A
	// head observed longer ago is stale: the API withholds lag for it and the
	// history never samples it.
	ProtocolTipFreshness = 2 * time.Minute
	// ProtocolTipFutureSkew tolerates small clock differences between the
	// chain-source worker and the reader before a head counts as invalid.
	ProtocolTipFutureSkew = 5 * time.Second
	protocolQueryTimeout  = 30 * time.Second
	maxJSSafeSlot         = 9007199254740991
	// ProtocolHistoryInterval is the minimum spacing of history samples,
	// ProtocolHistoryMaxSamples the cap and ProtocolHistoryWindow the age limit.
	ProtocolHistoryInterval   = 5 * time.Minute
	ProtocolHistoryMaxSamples = 288
	ProtocolHistoryWindow     = 24 * time.Hour
)

var protocolBlockHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ErrProtocolRollupInvalid reports a stored row this build cannot interpret.
var ErrProtocolRollupInvalid = errors.New("protocol rollup row is invalid")

// ProtocolSalesWindow is one trailing-window sales aggregate. Volume is an exact
// base-10 integer string.
type ProtocolSalesWindow struct {
	Count          int64  `json:"count"`
	VolumeLovelace string `json:"volumeLovelace"`
}

// ProtocolVenueLiquidity is the indexed liquidity of one venue.
type ProtocolVenueLiquidity struct {
	ListingCount int64                          `json:"listingCount"`
	Sales        map[string]ProtocolSalesWindow `json:"sales"`
}

// ProtocolWindows are the trailing sales windows reported by the protocol read.
var ProtocolWindows = []struct {
	Key  string
	Days int
}{{"1d", 1}, {"7d", 7}, {"30d", 30}}

// ProtocolRollupTip is the validated node head the native chain source
// published. ObservedAt is when the source worker observed it.
type ProtocolRollupTip struct {
	Slot       int64     `json:"slot"`
	BlockHash  string    `json:"blockHash"`
	ObservedAt time.Time `json:"observedAt"`
}

// ProtocolRollupLiquidity keeps the last good aggregate with its computation time.
type ProtocolRollupLiquidity struct {
	ComputedAt time.Time                         `json:"computedAt"`
	Venues     map[string]ProtocolVenueLiquidity `json:"venues"`
}

// ProtocolHistorySample is one point of the chain-tip history. Either slot is
// null when it was unknown at sampling time; unknown is never stored as zero.
type ProtocolHistorySample struct {
	At          time.Time `json:"at"`
	CoveredSlot *int64    `json:"coveredSlot"`
	TipSlot     *int64    `json:"tipSlot"`
}

// ProtocolRollup is the versioned document stored in operations.home_rollups.
// Every field other than the version, network and update time may be null:
// unknown is never stored as zero.
type ProtocolRollup struct {
	SchemaVersion int                      `json:"schemaVersion"`
	Network       string                   `json:"network"`
	Tip           *ProtocolRollupTip       `json:"tip"`
	CoveredSlot   *int64                   `json:"coveredSlot"`
	Liquidity     *ProtocolRollupLiquidity `json:"liquidity"`
	UpdatedAt     time.Time                `json:"updatedAt"`
	// History is optional: rows written before it existed decode with none.
	History []ProtocolHistorySample `json:"history,omitempty"`
}

// ValidProtocolTip applies the console's node-head validation to a stored tip.
func ValidProtocolTip(t *ProtocolRollupTip) bool {
	return t != nil && t.Slot >= 0 && t.Slot <= maxJSSafeSlot && protocolBlockHash.MatchString(t.BlockHash) && !t.ObservedAt.IsZero()
}

// ReadProtocolRollup returns the stored row, or nil when none exists yet. A row
// this build cannot decode returns ErrProtocolRollupInvalid.
func (db *DB) ReadProtocolRollup(ctx context.Context) (*ProtocolRollup, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return readProtocolRollup(ctx, db.Pool, false)
}

func readProtocolRollup(ctx context.Context, q Querier, lock bool) (*ProtocolRollup, error) {
	sql := `SELECT body FROM home_rollups WHERE scope=$1`
	if lock {
		sql += ` FOR UPDATE`
	}
	var raw []byte
	err := q.QueryRow(ctx, sql, ProtocolRollupScope).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var row ProtocolRollup
	if json.Unmarshal(raw, &row) != nil || row.SchemaVersion != protocolRollupSchemaVersion {
		return nil, ErrProtocolRollupInvalid
	}
	return &row, nil
}

func writeProtocolRollup(ctx context.Context, q Querier, row ProtocolRollup) error {
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO home_rollups(scope,body) VALUES($1,$2::jsonb) ON CONFLICT(scope) DO UPDATE SET body=EXCLUDED.body`, ProtocolRollupScope, string(raw))
	return err
}

// MergeProtocolFacts folds fresh node-head and cursor facts into the stored
// row. A nil or invalid tip leaves the stored tip in place so an unhealthy
// source ages into "stale" instead of vanishing, and a tip observed earlier than
// the stored one never replaces it. The covered slot is always the fresh read
// (nil when the cursor does not exist). Liquidity is carried over untouched.
func MergeProtocolFacts(existing *ProtocolRollup, network string, tip *ProtocolRollupTip, covered *int64, now time.Time) ProtocolRollup {
	row := ProtocolRollup{SchemaVersion: protocolRollupSchemaVersion, Network: network}
	if existing != nil && existing.Network == network {
		row = *existing
		row.SchemaVersion = protocolRollupSchemaVersion
		if !ValidProtocolTip(row.Tip) {
			row.Tip = nil
		}
	} else {
		existing = nil
	}
	if ValidProtocolTip(tip) && (row.Tip == nil || !tip.ObservedAt.Before(row.Tip.ObservedAt)) {
		t := *tip
		row.Tip = &t
	}
	row.CoveredSlot = covered
	row.UpdatedAt = now.UTC()
	var sampleTip *int64
	// Only a head observed within ProtocolTipFreshness is sampled: a worker whose
	// heartbeat continues while its head is frozen must not read as lag.
	if age := now.Sub(tip.observedAtOrZero()); ValidProtocolTip(tip) && row.Tip != nil && row.Tip.Slot == tip.Slot && row.Tip.ObservedAt.Equal(tip.ObservedAt) && age >= -ProtocolTipFutureSkew && age <= ProtocolTipFreshness {
		slot := tip.Slot
		sampleTip = &slot
	}
	row.History = appendProtocolHistory(row.History, ProtocolHistorySample{At: now.UTC(), CoveredSlot: covered, TipSlot: sampleTip})
	return row
}

func (t *ProtocolRollupTip) observedAtOrZero() time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.ObservedAt
}

// appendProtocolHistory keeps the history bounded and ordered by At. A sample is
// added only when none exists or the newest is at least ProtocolHistoryInterval
// older than the new one, so a skewed clock (a sample at or before the newest)
// can neither reorder nor duplicate. Samples dated more than one interval after
// the new one (a replica whose clock ran ahead) are dropped so they cannot block
// appends forever. Samples older than ProtocolHistoryWindow
// before the new sample are dropped, and at most ProtocolHistoryMaxSamples of
// the newest remain.
func appendProtocolHistory(history []ProtocolHistorySample, sample ProtocolHistorySample) []ProtocolHistorySample {
	out := make([]ProtocolHistorySample, 0, len(history)+1)
	cutoff := sample.At.Add(-ProtocolHistoryWindow)
	for _, h := range history {
		if h.At.IsZero() || h.At.Before(cutoff) || h.At.After(sample.At.Add(ProtocolHistoryInterval)) || (len(out) > 0 && h.At.Before(out[len(out)-1].At)) {
			continue
		}
		out = append(out, h)
	}
	if len(out) == 0 || sample.At.Sub(out[len(out)-1].At) >= ProtocolHistoryInterval {
		out = append(out, sample)
	}
	if len(out) > ProtocolHistoryMaxSamples {
		out = out[len(out)-ProtocolHistoryMaxSamples:]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// readNodeTip ports the console's node-head read and validation: the latest
// process observation of a worker that currently holds the chain-source lease,
// with a known schema, an in-range slot, a well-formed hash, no observation
// from the future and a heartbeat no older than ProtocolHeartbeatMax. It
// returns nil when no trustworthy head exists.
func readNodeTip(ctx context.Context, q Querier, network string) (*ProtocolRollupTip, error) {
	var heartbeat time.Time
	var ageSeconds float64
	var raw, version []byte
	err := q.QueryRow(ctx, `SELECT p.observed_at,EXTRACT(EPOCH FROM clock_timestamp()-p.observed_at),p.metrics->'chainTip',p.metrics->'schemaVersion'
 FROM operations.worker_processes p JOIN operations.worker_leases l
 ON l.name='chain-source:'||p.network AND l.owner=p.process_id AND l.lease_until>clock_timestamp()
 WHERE p.network=$1 ORDER BY p.observed_at DESC LIMIT 1`, network).Scan(&heartbeat, &ageSeconds, &raw, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var tip ProtocolRollupTip
	var fields struct {
		Slot       *int64    `json:"slot"`
		BlockHash  string    `json:"blockHash"`
		ObservedAt time.Time `json:"observedAt"`
	}
	if string(version) != "1" || json.Unmarshal(raw, &fields) != nil || fields.Slot == nil {
		return nil, nil
	}
	tip = ProtocolRollupTip{Slot: *fields.Slot, BlockHash: fields.BlockHash, ObservedAt: fields.ObservedAt.UTC()}
	if !ValidProtocolTip(&tip) || tip.ObservedAt.After(heartbeat.Add(time.Second)) || ageSeconds > ProtocolHeartbeatMax.Seconds() || ageSeconds < -5 {
		return nil, nil
	}
	return &tip, nil
}

// RefreshProtocolFacts updates the node head and covered slot in the rollup row.
// It is an idempotent upsert serialized across broker replicas by an advisory
// lock; both facts are read inside the lock so a slower writer can only
// re-publish current values.
func (db *DB) RefreshProtocolFacts(ctx context.Context, network string, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return db.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, protocolFactsLock); err != nil {
			return err
		}
		existing, err := readProtocolRollup(ctx, tx, true)
		if errors.Is(err, ErrProtocolRollupInvalid) {
			existing, err = nil, nil
		}
		if err != nil {
			return err
		}
		tip, err := readNodeTip(ctx, tx, network)
		if err != nil {
			return err
		}
		var covered *int64
		var slot int64
		switch err = tx.QueryRow(ctx, `SELECT covered_slot FROM operations.chain_history_cursor WHERE chain='cardano'`).Scan(&slot); {
		case err == nil:
			covered = &slot
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		return writeProtocolRollup(ctx, tx, MergeProtocolFacts(existing, network, tip, covered, now))
	})
}

// RefreshProtocolLiquidity recomputes the per-venue aggregates when the stored
// ones are older than minInterval. At most one computation runs cluster-wide:
// the transaction-scoped advisory lock is try-only (a losing replica skips), and
// the age is re-checked under it. A computedAt ahead of this clock (another
// broker's skew) counts as fresh, so no work is done. A failed computation leaves the last good
// aggregate and its computedAt in place. It reports whether it wrote.
func (db *DB) RefreshProtocolLiquidity(ctx context.Context, network string, minInterval time.Duration, now time.Time) (bool, error) {
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(context.Background())
	var held bool
	if err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, protocolLiquidityLock).Scan(&held); err != nil || !held {
		return false, err
	}
	current, err := readProtocolRollup(ctx, tx, false)
	if err != nil && !errors.Is(err, ErrProtocolRollupInvalid) {
		return false, err
	}
	if current != nil && current.Network == network && current.Liquidity != nil && now.Sub(current.Liquidity.ComputedAt) < minInterval {
		return false, nil
	}
	venues, err := ProtocolLiquidityFrom(ctx, tx)
	if err != nil {
		return false, err
	}
	writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err = tx.Exec(writeCtx, `SELECT pg_advisory_xact_lock($1)`, protocolFactsLock); err != nil {
		return false, err
	}
	existing, err := readProtocolRollup(writeCtx, tx, true)
	if errors.Is(err, ErrProtocolRollupInvalid) {
		existing, err = nil, nil
	}
	if err != nil {
		return false, err
	}
	row := ProtocolRollup{SchemaVersion: protocolRollupSchemaVersion, Network: network, UpdatedAt: now.UTC()}
	if existing != nil && existing.Network == network {
		row = *existing
		row.SchemaVersion = protocolRollupSchemaVersion
	}
	if row.Liquidity != nil && row.Liquidity.ComputedAt.After(now) {
		return false, nil
	}
	row.Liquidity = &ProtocolRollupLiquidity{ComputedAt: now.UTC(), Venues: venues}
	if err = writeProtocolRollup(writeCtx, tx, row); err != nil {
		return false, err
	}
	return true, tx.Commit(writeCtx)
}

// ProtocolLiquidity groups indexed listings and sales by the venue recorded on
// the document body. See ProtocolLiquidityFrom.
func (db *DB) ProtocolLiquidity(ctx context.Context) (map[string]ProtocolVenueLiquidity, error) {
	return ProtocolLiquidityFrom(ctx, db.Pool)
}

// ProtocolLiquidityFrom groups indexed listings and sales by venue. Listings are
// every current row of catalogue.listings, exactly as the home rollup's
// listingCount counts them; sales are every catalogue.sales row, as its volume
// does. An order-scoped sale carries one price for the whole order, so the
// per-asset market_sale_assets projection (which repeats that price per member)
// is not used. Rows without a venue are not attributable and are omitted.
// Volume is summed as numeric, never float. Window bounds truncate to whole
// milliseconds, which compares identically to the home rollup's numeric bound.
// The sales scan is one pass over the sales_chain_sold range of the widest
// window; the listings count is a grouped scan of the table, which is why it
// runs in the broker rollup and never on the request path. Each query has its
// own timeout.
func ProtocolLiquidityFrom(ctx context.Context, q Querier) (map[string]ProtocolVenueLiquidity, error) {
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
	listings, cancel := context.WithTimeout(ctx, protocolQueryTimeout)
	defer cancel()
	rows, err := q.Query(listings, `SELECT body->>'venue',count(*) FROM listings WHERE chain='cardano' AND body->>'venue' IS NOT NULL GROUP BY 1`)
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
	sales, cancelSales := context.WithTimeout(ctx, protocolQueryTimeout)
	defer cancelSales()
	rows, err = q.Query(sales, `WITH bounds AS(SELECT floor(EXTRACT(EPOCH FROM now()-interval '1 day')*1000)::bigint AS d1,floor(EXTRACT(EPOCH FROM now()-interval '7 days')*1000)::bigint AS d7,floor(EXTRACT(EPOCH FROM now()-interval '30 days')*1000)::bigint AS d30)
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
