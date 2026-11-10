package indexer

import (
	"context"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// ReplayCheck is an operator-only read, never an HTTP route. The orchestrator
// fences database connections and stops every writer before invoking it.
// The floor is a minimum coverage point, not a claim of an as-of snapshot.
func (e *Engine) ReplayCheck(ctx context.Context, floor int64) (store.Document, error) {
	if floor < 1 {
		return nil, errors.New("replay coverage slot must be positive")
	}
	if err := cardano.VerifyRelease(e.Provider.Config.Public.Release); err != nil {
		return nil, err
	}
	if err := e.Provider.Verify(ctx, e.ProofAddresses()); err != nil {
		return nil, err
	}
	// Admission uses this same bounded pool. Authenticate the captured point
	// before reserving its sole operator connection for the SQL snapshot.
	checkpoint, err := e.replayCheckpoint(ctx, e.DB.Pool, floor)
	if err != nil {
		return nil, err
	}
	slot, hash := checkpoint.slot, checkpoint.hash
	session, err := e.Provider.Connect(ctx)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	intersection, err := session.Call(ctx, "findIntersection", map[string]any{"points": []any{map[string]any{"slot": slot, "id": hash}}})
	if err != nil {
		return nil, err
	}
	point := mapOf(intersection["intersection"])
	if store.Number(point, "slot") != slot || store.String(point, "id") != hash {
		return nil, errors.New("replay checkpoint is not on the verified chain")
	}
	// The exact checkpoint is authenticated. Database verification can take
	// substantially longer and needs no further upstream connection.
	session.Close()
	tx, err := e.DB.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout='120s'"); err != nil {
		return nil, err
	}
	current, err := e.replayCheckpoint(ctx, tx, floor)
	if err != nil {
		return nil, err
	}
	if current != checkpoint {
		return nil, errors.New("replay checkpoint or coverage changed during authentication; stop writers and retry")
	}
	return replayDatabaseCheck(ctx, tx, e.Watch(), floor, slot, hash)
}

type replayCheckpoint struct {
	slot, covered int64
	hash, watch   string
}

func (e *Engine) replayCheckpoint(ctx context.Context, q store.Querier, floor int64) (replayCheckpoint, error) {
	var point replayCheckpoint
	if e.historyEnabled() {
		err := q.QueryRow(ctx, `SELECT slot,block_hash,covered_slot,watch_hash FROM chain_history_cursor WHERE chain='cardano'`).Scan(&point.slot, &point.hash, &point.covered, &point.watch)
		if err != nil || point.covered < floor || point.watch != e.historyWatchHash() || !cardano.Hash.MatchString(point.hash) {
			return point, errors.New("replay authenticated history coverage is incomplete")
		}
	} else if err := q.QueryRow(ctx, "SELECT slot,block_hash FROM block_cursors WHERE chain='cardano'").Scan(&point.slot, &point.hash); err != nil || point.slot < floor || !cardano.Hash.MatchString(point.hash) {
		return point, errors.New("replay chain coverage is incomplete")
	}
	return point, nil
}

func replayDatabaseCheck(ctx context.Context, q store.Querier, venues []Venue, floor, slot int64, hash string) (store.Document, error) {
	if len(venues) == 0 {
		return nil, errors.New("replay requires configured venue coverage")
	}
	for _, venue := range venues {
		var complete bool
		err := q.QueryRow(ctx, `SELECT COALESCE((body->>'createdSlot')::bigint,0)>=$2 AND COALESCE((body->>'spentSlot')::bigint,0)>=$2 FROM discover_addresses WHERE chain='cardano' AND address=$1`, venue.Address, floor).Scan(&complete)
		if err != nil || !complete {
			return nil, errors.New("replay venue created/spent coverage is incomplete")
		}
	}
	checks := []struct{ name, sql string }{
		{"unfinished metadata repair", `SELECT count(*) FROM chain_metadata_repair WHERE state<>'complete' AND $1>0`},
		{"unfinished historical windows", `SELECT count(*) FROM work_windows WHERE completed_at IS NULL AND start_slot<$1`},
		{"incomplete catalog", `SELECT count(*) FROM collections WHERE chain='cardano' AND (assets_complete IS DISTINCT FROM true OR COALESCE(catalog_gap_parked,false) OR (COALESCE(` + store.CollectionPolicyLockedSQL("body", "policy_locked") + `,false)=false AND COALESCE(catalog_cursor_slot,0)<$1))`},
		{"unresolved sync failures", `SELECT count(*) FROM index_sync_failures WHERE resolved_at IS NULL AND $1>0`},
		{"unresolved queue failures", `SELECT count(*) FROM queue_failures WHERE resolved_at IS NULL AND $1>0`},
		{"spent outputs in books", `SELECT count(*) FROM (SELECT id FROM listings UNION ALL SELECT id FROM offers) b JOIN spent_market_outputs s ON split_part(b.id,':',2)=s.outref WHERE $1>0`},
		{"incorrect volume totals", `SELECT count(*) FROM (SELECT chain,collection_policy_id AS policy_id,sum(price_lovelace::numeric) AS total FROM sales GROUP BY chain,collection_policy_id) s FULL JOIN market_volume_totals v USING(chain,policy_id) WHERE COALESCE(s.total,0)<>COALESCE(v.volume_lovelace,0) AND $1>0`},
	}
	for _, check := range checks {
		var count int64
		if err := q.QueryRow(ctx, check.sql, floor).Scan(&count); err != nil {
			return nil, err
		}
		if count != 0 {
			return nil, fmt.Errorf("replay has %s: %d", check.name, count)
		}
	}
	var assets, listings, offers, sales int64
	if err := q.QueryRow(ctx, `SELECT (SELECT count(*) FROM assets),(SELECT count(*) FROM listings),(SELECT count(*) FROM offers),(SELECT count(*) FROM sales)`).Scan(&assets, &listings, &offers, &sales); err != nil {
		return nil, err
	}
	return store.Document{"coverageSlot": floor, "chainSlot": slot, "chainHash": hash, "assets": assets, "listings": listings, "offers": offers, "sales": sales}, nil
}
