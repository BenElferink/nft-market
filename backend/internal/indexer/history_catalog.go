package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// Catalog resync reads an exact ledger prefix, never current Kupo/Koios supply.
// Batches are bounded by unit key, so a dense mint slot cannot overflow them.
func (e *Engine) historyPolicyWindow(ctx context.Context, j *queue.Job, w Work) error {
	if !cardano.Policy.MatchString(w.Policy) {
		return errors.New("invalid history catalog policy")
	}
	if _, err := e.historyPoint(ctx); err != nil {
		return err
	}
	tip, err := e.Provider.Tip(ctx)
	if err != nil {
		return err
	}
	status := e.nativePolicyStatus(ctx, w.Policy)
	return e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		// Match discovery and metadata repair before taking cursor/collection
		// locks, so metadata and its completeness gate cannot straddle repair.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
			return err
		}
		var covered int64
		if err := tx.QueryRow(ctx, `SELECT covered_slot FROM chain_history_cursor WHERE chain='cardano' FOR SHARE`).Scan(&covered); err != nil {
			return err
		}
		var epoch int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(catalog_epoch,0) FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, w.Policy).Scan(&epoch); err != nil {
			return err
		}
		if w.Epoch != 0 && w.Epoch != epoch {
			return nil
		}
		rows, err := tx.Query(ctx, `SELECT unit FROM chain_history_assets WHERE policy_id=$1 AND unit>$2 ORDER BY unit LIMIT 251`, w.Policy, w.Unit)
		if err != nil {
			return err
		}
		units := []string{}
		for rows.Next() {
			var unit string
			if err = rows.Scan(&unit); err != nil {
				rows.Close()
				return err
			}
			units = append(units, unit)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		more := len(units) > 250
		if more {
			units = units[:250]
		}
		for _, unit := range units {
			if err = e.projectHistoryAsset(ctx, tx, unit); err != nil {
				return err
			}
		}
		if more {
			next := Work{Kind: "policy-window", Policy: w.Policy, Epoch: epoch, Unit: units[len(units)-1]}
			_, err = queue.Enqueue(ctx, tx, "chain-indexer-policy", next, "history-policy:"+j.ID, 0)
			return err
		}
		// Only a caught-up prefix proves absence of old provider-derived assets.
		caughtUp := covered >= tip-StabilitySlots
		if caughtUp {
			if _, err = tx.Exec(ctx, `DELETE FROM assets a WHERE chain='cardano' AND policy_id=$1 AND NOT EXISTS(SELECT FROM chain_history_assets h WHERE h.unit=a.unit AND h.quantity>0)`, w.Policy); err != nil {
				return err
			}
		}
		if caughtUp {
			if _, err = tx.Exec(ctx, `UPDATE index_sync_failures SET retryable=false,resolved_at=$3 WHERE chain='cardano' AND pipeline='chain' AND policy_id=$1 AND entity_type='policy_window' AND reason='policy_window_parked' AND resolved_at IS NULL AND (body->'window'->>'createdBefore')::bigint BETWEEN 1 AND $2`, w.Policy, covered, time.Now().UnixMilli()); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `UPDATE collections SET catalog_gap_parked=EXISTS(SELECT FROM index_sync_failures WHERE chain='cardano' AND policy_id=$1 AND entity_type='policy_window' AND retryable AND resolved_at IS NULL),body=body||jsonb_build_object('catalogGapParked',EXISTS(SELECT FROM index_sync_failures WHERE chain='cardano' AND policy_id=$1 AND entity_type='policy_window' AND retryable AND resolved_at IS NULL)) WHERE chain='cardano' AND policy_id=$1`, w.Policy); err != nil {
				return err
			}
		}
		// The global history lock is held: facets go to the refresh job.
		if err = store.RefreshLockedCollectionWithoutFacets(ctx, tx, w.Policy); err != nil {
			return err
		}
		if err = e.scheduleCollectionRefresh(ctx, tx, w.Policy); err != nil {
			return err
		}
		var complete bool
		if err = tx.QueryRow(ctx, `SELECT $2::boolean AND NOT EXISTS(SELECT FROM chain_metadata_repair WHERE state<>'complete') AND NOT EXISTS(SELECT FROM assets WHERE chain='cardano' AND policy_id=$1 AND complete IS DISTINCT FROM true) AND NOT EXISTS(SELECT FROM index_sync_failures WHERE chain='cardano' AND policy_id=$1 AND retryable AND resolved_at IS NULL) AND NOT EXISTS(SELECT FROM work_windows WHERE pipeline='chain' AND entity_key=$1 AND epoch=$3 AND completed_at IS NULL)`, w.Policy, caughtUp, epoch).Scan(&complete); err != nil {
			return err
		}
		if status != nil {
			if err = savePolicyStatus(ctx, tx, w.Policy, status); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE collections SET catalog_cursor_slot=$2,assets_complete=$3,catalog_window=NULL,last_synced_at=$4,sync_status=CASE WHEN (NOT $3 AND sync_status IN ('queued','processing')) OR body->>'marketSyncStatus' IN ('queued','processing') THEN 'processing' ELSE NULL END,body=(body-ARRAY['catalogWindow','syncStatus'])||CASE WHEN (NOT $3 AND sync_status IN ('queued','processing')) OR body->>'marketSyncStatus' IN ('queued','processing') THEN '{"syncStatus":"processing"}'::jsonb ELSE '{}'::jsonb END||jsonb_build_object('catalogCursorSlot',$2::bigint,'assetsComplete',$3::boolean,'lastSyncedAt',$4::text) WHERE chain='cardano' AND policy_id=$1`, w.Policy, covered, complete, time.Now().UTC().Format(time.RFC3339))
		if err != nil {
			return err
		}
		return e.releasePolicy(ctx, tx, w.Policy)
	})
}

// Retained queue payloads from the old source still finish their durable item
// receipts, but their optimistic provider snapshots cannot overwrite history.
func (e *Engine) syncHistoryAsset(ctx context.Context, j *queue.Job, w Work) error {
	if !cardano.Unit.MatchString(w.Unit) || w.Policy != w.Unit[:56] {
		return errors.New("invalid history asset work")
	}
	return e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		// Keep the same fence and lock order as historyPolicyWindow: retained
		// asset receipts must not overwrite a finished repair with stale fields.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
			return err
		}
		var covered int64
		if err := tx.QueryRow(ctx, `SELECT covered_slot FROM chain_history_cursor WHERE chain='cardano' FOR SHARE`).Scan(&covered); err != nil {
			return err
		}
		var epoch int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(catalog_epoch,0) FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, w.Policy).Scan(&epoch); err != nil {
			return err
		}
		if epoch == w.Epoch {
			if err := e.projectHistoryAsset(ctx, tx, w.Unit); err != nil {
				return err
			}

		}
		if w.Window != "" {
			done, err := queue.CompleteWindow(ctx, tx, w.Window, w.Item)
			if err != nil {
				return err
			}
			if done {
				var raw []byte
				if err = tx.QueryRow(ctx, `SELECT body FROM work_windows WHERE id=$1`, w.Window).Scan(&raw); err != nil {
					return err
				}
				var parent Work
				if err = json.Unmarshal(raw, &parent); err != nil {
					return err
				}
				if parent.Kind == "policy-window" && epoch == w.Epoch {
					// Old range completion is not local history coverage. Release its
					// scheduling marker; the history-backed policy scan establishes coverage.
					if _, err = tx.Exec(ctx, `UPDATE collections SET catalog_window=NULL,body=body-'catalogWindow' WHERE chain='cardano' AND policy_id=$1`, w.Policy); err != nil {
						return err
					}
				}
			}
		}
		// Completing obsolete receipts does not authorize mutation of the current
		// catalog generation or its policy shard lease.
		if epoch != w.Epoch {
			return nil
		}
		// The collection row is locked above: artwork stays exact now (a burn
		// may have deleted the latest-mint row), aggregation is deferred.
		if err := e.refreshLockedPolicyArtwork(ctx, tx, w.Policy); err != nil {
			return err
		}
		return e.releasePolicy(ctx, tx, w.Policy)
	})
}
