package indexer

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

var legacyMarketTransportFailures = []string{
	"upstream connection failed (timeout)",
	"upstream response read failed",
	"upstream connection failed (transport)",
}

// The source change may repair previously exhausted provider work. Retry each
// original failure through the new source once, with ordinary bounded retry
// limits thereafter. A resolved queue failure means durable handoff, matching
// Queue.Recover; it does not assert that the new work has completed.
func (e *Engine) retryHistoryFailures(ctx context.Context, tx pgx.Tx, pipeline string) error {
	var covered int64
	if err := tx.QueryRow(ctx, `SELECT covered_slot FROM chain_history_cursor WHERE chain='cardano'`).Scan(&covered); err != nil {
		if err == pgx.ErrNoRows {
			return nil
		}
		return err
	}
	rows, err := tx.Query(ctx, `SELECT f.job_id::text,f.queue,f.payload,COALESCE(j.last_error,'') FROM queue_failures f JOIN indexer_jobs j ON j.id=f.job_id WHERE f.resolved_at IS NULL AND j.created_at<(SELECT started_at FROM chain_history_cursor WHERE chain='cardano') AND (
 (f.payload->>'kind' IN ('policy-window','market-window') AND (j.last_error LIKE '%Kupo checkpoint%' OR j.last_error LIKE '%Kupo indexed checkpoint%')) OR
 (f.payload->>'kind'='market-window' AND j.last_error=ANY($2::text[])) OR
 (f.payload->>'kind'='sync-asset' AND EXISTS(SELECT FROM chain_history_assets WHERE unit=f.payload->>'unit')) OR
 (f.payload->>'kind' IN ('scan-output','spend-tx') AND EXISTS(SELECT FROM chain_history_outputs WHERE outref=(f.payload->'match'->>'transaction_id')||'#'||(f.payload->'match'->>'output_index')))
 ) AND COALESCE(f.payload->>'source','')<>'ogmios' AND (($1='chain' AND f.queue IN ('chain-indexer-policy','chain-indexer-asset')) OR ($1='market' AND f.queue IN ('market-indexer','market-indexer-item'))) ORDER BY f.failed_at LIMIT 20 FOR UPDATE OF f SKIP LOCKED`, pipeline, legacyMarketTransportFailures)
	if err != nil {
		return err
	}
	type candidate struct {
		id, name, message string
		work              Work
	}
	pending := []candidate{}
	for rows.Next() {
		var c candidate
		var bytes []byte
		if err = rows.Scan(&c.id, &c.name, &bytes, &c.message); err != nil {
			rows.Close()
			return err
		}
		if err = json.Unmarshal(bytes, &c.work); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, c := range pending {
		w := c.work
		switch w.Kind {
		case "sync-asset":
			var exists bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM chain_history_assets WHERE unit=$1)`, w.Unit).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				continue
			}
		case "policy-window", "market-window":
			if !strings.Contains(c.message, "Kupo checkpoint") && !strings.Contains(c.message, "Kupo indexed checkpoint") && !(w.Kind == "market-window" && slices.Contains(legacyMarketTransportFailures, c.message)) {
				continue
			}
		case "scan-output", "spend-tx":
			if w.Match == nil {
				continue
			}
			var current provider.Match
			err = tx.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, w.Match.UTxO().Ref.String()).Scan(&current)
			if err == pgx.ErrNoRows {
				continue
			}
			if err != nil {
				return err
			}
			if current.Created == nil || current.Created.Slot > covered {
				continue
			}
			if w.Kind == "spend-tx" && (current.Spent == nil || current.Spent.TxHash != w.TxHash || current.Spent.Slot > covered) {
				continue
			}
			w.Match = &current

		default:
			continue
		}
		w.Source = "ogmios"
		if _, err = queue.Enqueue(ctx, tx, c.name, w, "history-source-retry:"+c.id, 0); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE queue_failures SET resolved_at=now() WHERE job_id=$1::uuid`, c.id); err != nil {
			return err
		}
	}
	return nil
}
func (e *Engine) resolveHistoryAssetFailure(ctx context.Context, q store.Querier, unit string) error {
	_, err := q.Exec(ctx, `UPDATE index_sync_failures SET retryable=false,resolved_at=$2 WHERE chain='cardano' AND pipeline='chain' AND entity_type='asset' AND entity_key=$1 AND reason='persist_failed'`, unit, time.Now().UnixMilli())
	return err
}
