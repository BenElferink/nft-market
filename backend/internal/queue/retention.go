package queue

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

// PruneHistory retains 14 days of operational receipts. Never prune live work,
// unresolved/parked failures, chain data, or the anti-resurrection tombstones.
// Each receipt/job delete is capped at 500; even a huge window is incremental.
func (q Queue) PruneHistory(ctx context.Context, name string) error {
	pipeline := "chain"
	if strings.HasPrefix(name, "market-") {
		pipeline = "market"
	}
	return q.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM queue_failures WHERE job_id IN(SELECT job_id FROM queue_failures WHERE queue=$1 AND resolved_at<now()-interval '14 days' ORDER BY resolved_at,job_id FOR UPDATE SKIP LOCKED LIMIT 500)`, name); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM indexer_jobs WHERE id IN(SELECT j.id FROM indexer_jobs j WHERE j.queue=$1 AND j.finished_at<now()-interval '14 days' AND NOT EXISTS(SELECT FROM queue_failures f WHERE f.job_id=j.id) ORDER BY j.finished_at,j.id FOR UPDATE SKIP LOCKED LIMIT 500)`, name); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT w.id FROM work_windows w WHERE w.pipeline=$1 AND w.completed_at<now()-interval '14 days' AND w.pending=0 AND NOT EXISTS(SELECT FROM indexer_jobs j WHERE j.finished_at IS NULL AND j.payload->>'window'=w.id) AND NOT EXISTS(SELECT FROM queue_failures f WHERE f.resolved_at IS NULL AND f.payload->>'window'=w.id) ORDER BY w.completed_at,w.id FOR UPDATE SKIP LOCKED LIMIT 8`, pipeline)
		if err != nil {
			return err
		}
		windows := []string{}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			windows = append(windows, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM window_completions WHERE (window_id,item_key) IN(SELECT window_id,item_key FROM window_completions WHERE window_id=ANY($1::text[]) ORDER BY window_id,item_key LIMIT 500)`, windows); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM work_windows w WHERE w.id=ANY($1::text[]) AND NOT EXISTS(SELECT FROM window_completions c WHERE c.window_id=w.id)`, windows)
		return err
	})
}
