package queue

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Unresolved projection failures can outlive their queue receipt. Preserve the
// original retry source even when the generic queue failure is already resolved.
const operationalEvidenceHold = `EXISTS(SELECT FROM index_sync_failures f WHERE f.chain='cardano' AND f.resolved_at IS NULL AND (f.id=j.idempotency_key OR f.entity_key=j.payload->>'unit' OR f.entity_key=j.payload->>'txHash' OR f.entity_key=(j.payload->'match'->>'transaction_id')||'#'||(j.payload->'match'->>'output_index') OR f.body->>'datumHash'=COALESCE(j.waiting_datum_hash,j.payload->'match'->>'datum_hash')))`

// PruneHistory trims completed operational detail after 14 days. Durable final
// receipts, claim tokens, idempotency keys, windows, cursors, signed resync state
// and rollback tombstones survive. Unresolved/dormant work is never trimmed.
// The per-row marker resumes the bounded indexed scan without age-only deletion.
func (q Queue) PruneHistory(ctx context.Context, name string) error {
	pipeline := "chain"
	if strings.HasPrefix(name, "market-") {
		pipeline = "market"
	}
	return q.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout='5s'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `WITH picked AS(SELECT f.job_id FROM queue_failures f JOIN indexer_jobs j ON j.id=f.job_id WHERE f.queue=$1 AND f.resolved_at<now()-interval '14 days' AND f.detail_pruned_at IS NULL AND j.finished_at IS NOT NULL AND j.payload->>'kind' IS DISTINCT FROM 'sync-market-policy' AND NOT `+operationalEvidenceHold+` AND NOT `+dormantJob+` ORDER BY f.resolved_at,f.job_id FOR UPDATE OF f SKIP LOCKED LIMIT 500) UPDATE queue_failures f SET payload=public.evidence_archive_operational_receipt(f.payload),detail_pruned_at=clock_timestamp() FROM picked p WHERE f.job_id=p.job_id`, name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `WITH picked AS(SELECT j.id FROM indexer_jobs j WHERE j.queue=$1 AND j.finished_at<now()-interval '14 days' AND j.detail_pruned_at IS NULL AND j.payload->>'kind' IS DISTINCT FROM 'sync-market-policy' AND NOT EXISTS(SELECT FROM queue_failures f WHERE f.job_id=j.id AND f.resolved_at IS NULL) AND NOT `+operationalEvidenceHold+` AND NOT `+dormantJob+` ORDER BY j.finished_at,j.id FOR UPDATE SKIP LOCKED LIMIT 500) UPDATE indexer_jobs j SET payload=public.evidence_archive_operational_receipt(j.payload),last_error=NULL,detail_pruned_at=clock_timestamp() FROM picked p WHERE j.id=p.id`, name); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `WITH picked AS(SELECT w.id FROM work_windows w WHERE w.pipeline=$1 AND w.completed_at<now()-interval '14 days' AND w.pending=0 AND w.detail_pruned_at IS NULL AND NOT EXISTS(SELECT FROM indexer_jobs j WHERE j.finished_at IS NULL AND j.payload->>'window'=w.id) AND NOT EXISTS(SELECT FROM queue_failures f WHERE f.resolved_at IS NULL AND f.payload->>'window'=w.id) ORDER BY w.completed_at,w.id FOR UPDATE SKIP LOCKED LIMIT 8) UPDATE work_windows w SET body=w.body-'diagnostics'-'debug',detail_pruned_at=clock_timestamp() FROM picked p WHERE w.id=p.id`, pipeline)
		return err
	})
}
