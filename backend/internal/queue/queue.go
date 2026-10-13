// Package queue implements durable, fenced claims. Network I/O happens before
// Commit; item writes, deduplicated completion and cursor handoff share one tx.
package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"time"
)

var ErrLostClaim = errors.New("queue claim expired or replaced")

type Job struct {
	ID, Queue string
	Payload   json.RawMessage
	Attempts  int
	Token     int64
}
type Queue struct{ DB *store.DB }

func Visibility(name string) int {
	switch name {
	case "chain-indexer-discover", "chain-indexer-policy", "market-indexer":
		return 180
	default:
		return 90
	}
}
func Enqueue(ctx context.Context, q store.Querier, name string, payload any, key string, delay int) (bool, error) {
	tag, e := q.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,run_at) VALUES($1,$2::jsonb,NULLIF($3,''),now()+make_interval(secs=>$4)) ON CONFLICT(idempotency_key) WHERE idempotency_key IS NOT NULL AND finished_at IS NULL DO NOTHING`, name, store.JSON(payload), key, delay)
	return tag.RowsAffected() == 1, e
}
func (q Queue) Claim(ctx context.Context, name string) (*Job, error) {
	if e := q.Recover(ctx, name); e != nil {
		return nil, e
	}
	var j Job
	e := q.DB.Pool.QueryRow(ctx, `WITH picked AS(SELECT id FROM indexer_jobs WHERE queue=$1 AND finished_at IS NULL AND run_at<=now() AND (locked_until IS NULL OR locked_until<=now()) AND attempts<max_attempts ORDER BY run_at,id FOR UPDATE SKIP LOCKED LIMIT 1) UPDATE indexer_jobs j SET locked_until=now()+make_interval(secs=>$2),attempts=j.attempts+1,claim_token=j.claim_token+1 FROM picked WHERE j.id=picked.id RETURNING j.id::text,j.queue,j.payload,j.attempts,j.claim_token`, name, Visibility(name)).Scan(&j.ID, &j.Queue, &j.Payload, &j.Attempts, &j.Token)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, nil
	}
	return &j, e
}

// Recover makes last-attempt process crashes visible and releases their active
// idempotency keys. Failed work is retried from the durable payload after a
// bounded cooldown; windows are never marked complete without their writes.
func (q Queue) Recover(ctx context.Context, name string) error {
	return q.DB.WithTx(ctx, func(tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `WITH expired AS(UPDATE indexer_jobs SET finished_at=now(),locked_until=NULL,last_error=COALESCE(last_error,'worker exited after final claim') WHERE queue=$1 AND finished_at IS NULL AND attempts>=max_attempts AND (locked_until IS NULL OR locked_until<=now()) RETURNING id,queue,payload,idempotency_key) INSERT INTO queue_failures(job_id,queue,payload,idempotency_key) SELECT id,queue,payload,idempotency_key FROM expired ON CONFLICT DO NOTHING`, name)
		if e != nil {
			return e
		}
		rows, e := tx.Query(ctx, `SELECT job_id::text,payload,idempotency_key FROM queue_failures WHERE queue=$1 AND resolved_at IS NULL AND failed_at<=now()-interval '30 minutes' ORDER BY failed_at LIMIT 20 FOR UPDATE SKIP LOCKED`, name)
		if e != nil {
			return e
		}
		type retry struct {
			id, key string
			payload json.RawMessage
		}
		pending := []retry{}
		for rows.Next() {
			var r retry
			var key *string
			if e = rows.Scan(&r.id, &r.payload, &key); e != nil {
				rows.Close()
				return e
			}
			if key != nil {
				r.key = *key
			}
			pending = append(pending, r)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		for _, r := range pending {
			_, e = Enqueue(ctx, tx, name, r.payload, r.key, 0)
			if e != nil {
				return e
			}
			if _, e = tx.Exec(ctx, `UPDATE queue_failures SET resolved_at=now() WHERE job_id=$1::uuid`, r.id); e != nil {
				return e
			}
		}
		return nil
	})
}
func (q Queue) Renew(ctx context.Context, j *Job) error {
	tag, e := q.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET locked_until=now()+make_interval(secs=>$3) WHERE id=$1::uuid AND claim_token=$2 AND finished_at IS NULL AND locked_until>now()`, j.ID, j.Token, Visibility(j.Queue))
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return ErrLostClaim
	}
	return nil
}
func (q Queue) Fail(ctx context.Context, j *Job, cause error) error {
	message := cause.Error()
	if len(message) > 2000 {
		message = message[:2000]
	}
	var matched int
	e := q.DB.Pool.QueryRow(ctx, `WITH failed AS(UPDATE indexer_jobs SET locked_until=NULL,last_error=$3,run_at=now()+interval '30 seconds',finished_at=CASE WHEN attempts>=max_attempts THEN now() ELSE NULL END WHERE id=$1::uuid AND claim_token=$2 AND finished_at IS NULL AND locked_until>now() RETURNING id,queue,payload,idempotency_key,finished_at), recorded AS(INSERT INTO queue_failures(job_id,queue,payload,idempotency_key) SELECT id,queue,payload,idempotency_key FROM failed WHERE finished_at IS NOT NULL ON CONFLICT DO NOTHING) SELECT count(*) FROM failed`, j.ID, j.Token, message).Scan(&matched)
	if e != nil {
		return e
	}
	if matched != 1 {
		return ErrLostClaim
	}
	return nil
}

func (q Queue) Commit(ctx context.Context, j *Job, fn func(pgx.Tx) error) error {
	return q.DB.WithTx(ctx, func(tx pgx.Tx) error {
		var live bool
		e := tx.QueryRow(ctx, `SELECT claim_token=$2 AND locked_until>now() AND finished_at IS NULL FROM indexer_jobs WHERE id=$1::uuid FOR UPDATE`, j.ID, j.Token).Scan(&live)
		if e != nil {
			return e
		}
		if !live {
			return ErrLostClaim
		}
		if e = fn(tx); e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `UPDATE indexer_jobs SET finished_at=now(),locked_until=NULL WHERE id=$1::uuid AND claim_token=$2 AND locked_until>clock_timestamp()`, j.ID, j.Token)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrLostClaim
		}
		return nil
	})
}

// CompleteWindow returns true only to the delivery that closes the window.
func CompleteWindow(ctx context.Context, tx pgx.Tx, window, item string) (bool, error) {
	var pending int
	var completed *time.Time
	e := tx.QueryRow(ctx, `SELECT pending,completed_at FROM work_windows WHERE id=$1 FOR UPDATE`, window).Scan(&pending, &completed)
	if e != nil {
		return false, e
	}
	if completed != nil {
		return false, nil
	}
	tag, e := tx.Exec(ctx, `INSERT INTO window_completions(window_id,item_key) VALUES($1,$2) ON CONFLICT DO NOTHING`, window, item)
	if e != nil {
		return false, e
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if pending <= 0 {
		return false, fmt.Errorf("window %s pending underflow", window)
	}
	_, e = tx.Exec(ctx, `UPDATE work_windows SET pending=pending-1,completed_at=CASE WHEN pending=1 THEN now() ELSE NULL END WHERE id=$1`, window)
	return pending == 1, e
}
