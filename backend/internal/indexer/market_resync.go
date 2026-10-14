package indexer

import (
	"context"
	"fmt"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// A signed resync generation is independent of the catalog epoch, which also
// changes during ordinary mint discovery. Lock its marker before every write,
// after provider reads, so superseded claims cannot mutate current state.
func (e *Engine) currentMarketWork(ctx context.Context, tx pgx.Tx, w Work) (bool, error) {
	// Older persisted datum-repair payloads kept their policy. They have no
	// window receipt and repair an immutable outref independently of resync.
	if w.Kind == "scan-output" && w.Window == "" && w.Item == "" {
		return true, nil
	}
	if w.Policy == "" && w.Kind != "market-window" {
		return true, nil
	}
	var state store.Document
	if w.Policy == "" {
		if err := tx.QueryRow(ctx, `SELECT body FROM discover_addresses WHERE chain='cardano' AND address=$1 FOR UPDATE`, w.Address).Scan(&state); err != nil {
			return false, err
		}
		return marketWindowSnapshotMatches(state, w), nil
	}
	var generation int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE((body->>'marketResyncEpoch')::bigint,0) FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, w.Policy).Scan(&generation); err != nil {
		return false, err
	}
	if generation != w.Epoch {
		return false, nil
	}
	if w.Kind == "sync-market-policy" {
		return true, nil
	}
	if err := tx.QueryRow(ctx, `SELECT body FROM market_resync_windows WHERE chain='cardano' AND policy_id=$1 AND address=$2 FOR UPDATE`, w.Policy, w.Address).Scan(&state); err != nil {
		if err == pgx.ErrNoRows {
			return false, nil
		}
		return false, err
	}
	if store.Number(state, "epoch") != w.Epoch {
		return false, nil
	}
	if w.Kind == "market-window" {
		return marketWindowSnapshotMatches(state, w), nil
	}
	if w.Window != "" && w.Kind != "market-window" && store.String(state, w.Stream+"Window") != w.Window {
		return false, nil
	}
	return true, nil
}

func marketWindowSnapshotMatches(state store.Document, w Work) bool {
	// A window query is optimistic: another valid claim can advance the same
	// generation while its HTTP request is in flight. Recheck under the lock.
	span := store.Number(state, w.Stream+"Span")
	if span <= 0 {
		span = WindowSpan
	}
	return w.Start > 0 && max(1, store.Number(state, w.Stream+"Slot")) == w.Start && store.String(state, w.Stream+"Window") == "" && span == w.querySpan && store.String(state, w.Stream+"Gap") == w.queryGap
}

func (e *Engine) commitMarket(ctx context.Context, j *queue.Job, w Work, fn func(pgx.Tx) error) error {
	return e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		current, err := e.currentMarketWork(ctx, tx, w)
		if err != nil {
			return err
		}
		if !current {
			return nil
		}
		return fn(tx)
	})
}

func (e *Engine) scheduleMarketResync(ctx context.Context, tx pgx.Tx, w Work, delay int, key string) error {
	if w.Policy == "" {
		if delay > 0 {
			key = "market-idle-wakeup"
		}
		_, err := queue.Enqueue(ctx, tx, "market-indexer", Work{Kind: "market-start", Continue: true}, "global:"+key, delay)
		return err
	}
	var state store.Document
	if err := tx.QueryRow(ctx, `SELECT body FROM market_resync_windows WHERE chain='cardano' AND policy_id=$1 AND address=$2`, w.Policy, w.Address).Scan(&state); err != nil {
		return err
	}
	created, spent, target := store.Number(state, "createdSlot"), store.Number(state, "spentSlot"), store.Number(state, "targetSlot")
	if created >= target && spent >= target {
		_, err := tx.Exec(ctx, `UPDATE collections SET sync_status=CASE WHEN assets_complete AND catalog_window IS NULL THEN NULL ELSE sync_status END,body=(CASE WHEN assets_complete AND catalog_window IS NULL THEN body-'syncStatus' ELSE body END)||'{"marketSyncStatus":"complete"}'::jsonb WHERE chain='cardano' AND policy_id=$1 AND NOT EXISTS(SELECT FROM market_resync_windows WHERE chain='cardano' AND policy_id=$1 AND COALESCE((body->>'epoch')::bigint,0)=$2 AND ((body->>'createdSlot')::bigint<(body->>'targetSlot')::bigint OR (body->>'spentSlot')::bigint<(body->>'targetSlot')::bigint))`, w.Policy, w.Epoch)
		return err
	}
	next := Work{Kind: "market-window", Policy: w.Policy, Address: w.Address, Venue: w.Venue, Epoch: w.Epoch, Stream: "created"}
	if created >= target || (spent < target && spent < created) {
		next.Stream = "spent"
	}
	_, err := queue.Enqueue(ctx, tx, "market-indexer", next, fmt.Sprintf("%s:%d:%s", key, w.Epoch, next.Stream), delay)
	return err
}
