package queue

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type Metrics struct {
	Queue            string  `json:"queue"`
	Runnable         int64   `json:"runnable"`
	OldestAgeSeconds float64 `json:"oldestAgeSeconds"`
	Delayed          int64   `json:"delayed"`
	Leased           int64   `json:"leased"`
	Dormant          int64   `json:"dormant"`
	Exhausted        int64   `json:"exhausted"`
}

// Metrics classifies each unfinished job once. Runnable uses the same datum
// disposition and attempt/lease/delay rules as Claim; dormant work never ages
// into a false scaling request. Age starts when work becomes due.
func (q Queue) Metrics(ctx context.Context, names []string) ([]Metrics, error) {
	rows, err := q.DB.Pool.Query(ctx, `WITH classified AS (
 SELECT j.queue,j.run_at,CASE WHEN `+dormantJob+` THEN 'dormant'
 WHEN locked_until>now() THEN 'leased' WHEN run_at>now() THEN 'delayed'
 WHEN attempts>=max_attempts THEN 'exhausted' ELSE 'runnable' END AS state
 FROM indexer_jobs j WHERE queue=ANY($1::text[]) AND finished_at IS NULL
 ) SELECT name,count(*) FILTER(WHERE state='runnable'),
 COALESCE(EXTRACT(epoch FROM now()-min(run_at) FILTER(WHERE state='runnable')),0)::double precision,
 count(*) FILTER(WHERE state='delayed'),count(*) FILTER(WHERE state='leased'),
 count(*) FILTER(WHERE state='dormant'),count(*) FILTER(WHERE state='exhausted')
 FROM unnest($1::text[]) name LEFT JOIN classified ON classified.queue=name GROUP BY name ORDER BY name`, names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Metrics, error) {
		var m Metrics
		err := row.Scan(&m.Queue, &m.Runnable, &m.OldestAgeSeconds, &m.Delayed, &m.Leased, &m.Dormant, &m.Exhausted)
		return m, err
	})
}
