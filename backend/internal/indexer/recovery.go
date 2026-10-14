package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"time"
)

// Failure records gate catalog completeness independently of queue retries.
func (e *Engine) recordFailure(ctx context.Context, j *queue.Job, cause error) {
	var w Work
	if json.Unmarshal(j.Payload, &w) != nil {
		return
	}
	if w.Kind == "spend-tx" && errors.Is(cause, provider.ErrMatchOverflow) {
		e.DB.WithTx(ctx, func(tx pgx.Tx) error {
			var live bool
			if err := tx.QueryRow(ctx, `SELECT claim_token=$2 AND locked_until>now() AND finished_at IS NULL FROM indexer_jobs WHERE id=$1::uuid FOR UPDATE`, j.ID, j.Token).Scan(&live); err != nil || !live {
				return err
			}
			current, err := e.currentMarketWork(ctx, tx, w)
			if err != nil {
				return err
			}
			if !current {
				return nil
			}
			now := time.Now().UnixMilli()
			_, err = tx.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,venue_address,reason,retryable,attempts,first_failed_at,last_failed_at,body,policy_id) VALUES($1,'cardano','market','spend_tx',$2,$3,'spent_hydration_parked',true,1,$4,$4,$5::jsonb,NULLIF($6,'')) ON CONFLICT(id) DO UPDATE SET attempts=index_sync_failures.attempts+1,last_failed_at=EXCLUDED.last_failed_at,retryable=true,resolved_at=NULL,body=EXCLUDED.body,policy_id=EXCLUDED.policy_id`, "market-spend-gap:"+w.TxHash, w.TxHash, w.Address, now, store.JSON(store.Document{"txHash": w.TxHash, "address": w.Address, "epoch": w.Epoch}), w.Policy)
			return err
		})
		return
	}
	if w.Kind != "sync-asset" {
		return
	}
	now := time.Now().UnixMilli()
	id := "asset:" + w.Unit
	e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		var live bool
		if err := tx.QueryRow(ctx, `SELECT claim_token=$2 AND locked_until>now() AND finished_at IS NULL FROM indexer_jobs WHERE id=$1::uuid FOR UPDATE`, j.ID, j.Token).Scan(&live); err != nil || !live {
			return err
		}
		var current int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(catalog_epoch,0) FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, w.Policy).Scan(&current); err != nil {
			return err
		}
		if current != w.Epoch {
			return nil
		}
		_, err := tx.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,policy_id,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES($1,'cardano','chain','asset',$2,$3,'persist_failed',true,1,$4,$4,$5::jsonb) ON CONFLICT(id) DO UPDATE SET attempts=index_sync_failures.attempts+1,last_failed_at=EXCLUDED.last_failed_at,retryable=true,resolved_at=NULL,body=EXCLUDED.body`, id, w.Unit, w.Policy, now, store.JSON(w))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE collections SET assets_complete=false,body=body||jsonb_build_object('assetsComplete',false,'catalogRetryableErrors',(SELECT count(*) FROM index_sync_failures WHERE policy_id=$1 AND retryable AND resolved_at IS NULL)) WHERE chain='cardano' AND policy_id=$1`, w.Policy)
		return err
	})
}

func (e *Engine) retryGaps(ctx context.Context, tx pgx.Tx) error {
	rows, err := store.Documents(ctx, tx, `SELECT body||jsonb_build_object('failureId',id,'entityType',entity_type) FROM index_sync_failures WHERE chain='cardano' AND pipeline='chain' AND retryable AND resolved_at IS NULL AND attempts<24 AND last_failed_at<$1 ORDER BY last_failed_at LIMIT 8 FOR UPDATE SKIP LOCKED`, time.Now().Add(-30*time.Minute).UnixMilli())
	if err != nil {
		return err
	}
	for _, d := range rows {
		var w Work
		if d["entityType"] == "asset" {
			if err = json.Unmarshal(store.JSON(d), &w); err != nil {
				return err
			}
		} else {
			span := mapOf(d["window"])
			w = Work{Kind: "policy-window", Policy: store.String(d, "policyId"), Start: store.Number(span, "createdAfter"), End: store.Number(span, "createdBefore"), GapID: store.String(d, "failureId")}
		}
		if err = tx.QueryRow(ctx, `SELECT COALESCE(catalog_epoch,0) FROM collections WHERE chain='cardano' AND policy_id=$1`, w.Policy).Scan(&w.Epoch); err != nil {
			return err
		}
		name := "chain-indexer-asset"
		if w.Kind == "policy-window" {
			name = "chain-indexer-policy"
		}
		if _, err = queue.Enqueue(ctx, tx, name, w, "gap:"+store.String(d, "failureId"), 0); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE index_sync_failures SET last_failed_at=$2 WHERE id=$1`, d["failureId"], time.Now().UnixMilli()); err != nil {
			return err
		}
	}
	return nil
}
