package queue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestProviderDeferralPreservesDurableJobAndRetryBudget(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	payload := `{"checkpoint":{"slot":9876,"hash":"` + strings.Repeat("ab", 32) + `"},"body":"84a503192710020a018000800801a0f5f6"}`
	if _, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,max_attempts) VALUES('qa',$1::jsonb,'provider-retry',1)`, payload); err != nil {
		t.Fatal(err)
	}
	var originalPayload string
	if err := db.Pool.QueryRow(ctx, `SELECT payload::text FROM indexer_jobs WHERE idempotency_key='provider-retry'`).Scan(&originalPayload); err != nil {
		t.Fatal(err)
	}
	first := claim(t, q)
	for n, current := 0, first; n < 2; n++ {
		if err := q.DeferProvider(ctx, current, time.Second); err != nil {
			t.Fatal(err)
		}
		var actual, key, lastError string
		var attempts, failures, completions int
		var token int64
		var unlocked, delayed, unfinished bool
		if err := db.Pool.QueryRow(ctx, `SELECT payload::text,idempotency_key,attempts,claim_token,locked_until IS NULL,run_at>clock_timestamp(),finished_at IS NULL,last_error FROM indexer_jobs WHERE id=$1::uuid`, current.ID).Scan(&actual, &key, &attempts, &token, &unlocked, &delayed, &unfinished, &lastError); err != nil {
			t.Fatal(err)
		}
		if actual != originalPayload || key != "provider-retry" || attempts != 0 || token <= current.Token || !unlocked || !delayed || !unfinished || lastError != "provider temporarily unavailable; retry scheduled" {
			t.Fatalf("deferral changed durable work or lost its fence: attempts=%d token=%d unlocked=%v delayed=%v unfinished=%v error=%q", attempts, token, unlocked, delayed, unfinished, lastError)
		}
		if err := q.Renew(ctx, current); !errors.Is(err, ErrLostClaim) {
			t.Fatal("deferred callback renewed", err)
		}
		if err := q.Fail(ctx, current, errors.New("stale failure")); !errors.Is(err, ErrLostClaim) {
			t.Fatal("deferred callback failed replacement", err)
		}
		if err := q.Commit(ctx, current, func(pgx.Tx) error { t.Fatal("deferred callback committed"); return nil }); !errors.Is(err, ErrLostClaim) {
			t.Fatal("deferred callback commit", err)
		}
		if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM queue_failures),(SELECT count(*) FROM window_completions)`).Scan(&failures, &completions); err != nil || failures != 0 || completions != 0 {
			t.Fatal("provider deferral exhausted or completed work", failures, completions, err)
		}
		if job, err := q.Claim(ctx, "qa"); err != nil || job != nil {
			t.Fatal("deferred job ignored delay", job, err)
		}
		time.Sleep(1050 * time.Millisecond)
		current = claim(t, q)
		if current.ID != first.ID || current.Attempts != 1 || current.Token <= token {
			t.Fatal("reclaim lost durable identity or budget", current)
		}
		if err := q.DeferProvider(ctx, first, time.Second); !errors.Is(err, ErrLostClaim) {
			t.Fatal("old claim deferred successor", err)
		}
		if n == 1 {
			if err := q.Fail(ctx, current, errors.New("deterministic invalid payload")); err != nil {
				t.Fatal(err)
			}
			if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM queue_failures WHERE job_id=$1::uuid AND resolved_at IS NULL`, current.ID).Scan(&failures); err != nil || failures != 1 {
				t.Fatal("deterministic failure no longer exhausts normally", failures, err)
			}
		}
	}
}

func TestProviderDeferralRefusesExpiredAndInvalidClaims(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	enqueue(t, q, "expired-provider")
	job := claim(t, q)
	for _, delay := range []time.Duration{0, time.Second - 1, 5*time.Minute + 1} {
		if err := q.DeferProvider(ctx, job, delay); err == nil {
			t.Fatal("invalid retry delay accepted", delay)
		}
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE indexer_jobs SET locked_until=clock_timestamp()-interval '1 second' WHERE id=$1::uuid`, job.ID); err != nil {
		t.Fatal(err)
	}
	if err := q.DeferProvider(ctx, job, time.Second); !errors.Is(err, ErrLostClaim) {
		t.Fatal("expired provider claim rewrote work", err)
	}
	var attempts int
	var token int64
	var failure *string
	if err := db.Pool.QueryRow(ctx, `SELECT attempts,claim_token,last_error FROM indexer_jobs WHERE id=$1::uuid`, job.ID).Scan(&attempts, &token, &failure); err != nil || attempts != 1 || token != job.Token || failure != nil {
		t.Fatal("refusal changed expired work", attempts, token, failure, err)
	}
}
