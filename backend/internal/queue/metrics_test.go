package queue

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestMetricsMatchRunnableClaimsAndDormantWake(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	name := "market-indexer-item"
	for _, key := range []string{"runnable", "delayed", "leased", "dormant", "exhausted", "finished"} {
		if _, err := Enqueue(ctx, db.Pool, name, map[string]string{"kind": "fixture"}, key, 0); err != nil {
			t.Fatal(err)
		}
	}
	hash := strings.Repeat("a", 64)
	ref := strings.Repeat("b", 64) + "#0"
	if _, err := db.Pool.Exec(ctx, `INSERT INTO accepted_unavailable_datums(outref,datum_hash,address,cohort,evidence) VALUES($1,$2,'fixture','fixture','local fixture')`, ref, hash); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE indexer_jobs SET run_at=now()-interval '200 seconds'; UPDATE indexer_jobs SET run_at=now()+interval '1 hour' WHERE idempotency_key='delayed'; UPDATE indexer_jobs SET locked_until=now()+interval '1 hour' WHERE idempotency_key='leased'; UPDATE indexer_jobs SET attempts=max_attempts WHERE idempotency_key='exhausted'; UPDATE indexer_jobs SET finished_at=now() WHERE idempotency_key='finished'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE indexer_jobs SET waiting_datum_outref=$1,waiting_datum_hash=$2,attempts=max_attempts WHERE idempotency_key='dormant'`, ref, hash); err != nil {
		t.Fatal(err)
	}
	assert := func(runnable, dormant int64) {
		t.Helper()
		stats, err := q.Metrics(ctx, []string{name, "empty"})
		if err != nil || len(stats) != 2 {
			t.Fatal(stats, err)
		}
		m := stats[1]
		if m.Queue != name || m.Runnable != runnable || m.Dormant != dormant || m.Delayed != 1 || m.Leased != 1 || m.Exhausted != 1 {
			t.Fatalf("wrong runnable classifications: %+v", stats)
		}
		if runnable > 0 && (m.OldestAgeSeconds < 199 || m.OldestAgeSeconds > 220) {
			t.Fatalf("runnable due age %+v", m)
		}
		if stats[0].Runnable != 0 || stats[0].OldestAgeSeconds != 0 {
			t.Fatalf("empty queue has backlog: %+v", stats[0])
		}
	}
	assert(1, 1)
	j, err := q.Claim(ctx, name)
	if err != nil || j == nil {
		t.Fatal(j, err)
	}
	if err = q.Commit(ctx, j, func(tx pgx.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	assert(0, 1)
	if _, err = db.Pool.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,'d87980')`, hash); err != nil {
		t.Fatal(err)
	}
	// The dormant final-attempt job becomes exhausted rather than runnable;
	// Recover, not the controller's metrics, owns that durable retry transition.
	stats, err := q.Metrics(ctx, []string{name})
	if err != nil || len(stats) != 1 || stats[0].Dormant != 0 || stats[0].Exhausted != 2 || stats[0].Runnable != 0 {
		t.Fatalf("wake classification: %+v %v", stats, err)
	}
	if _, err = db.Pool.Exec(ctx, `UPDATE indexer_jobs SET attempts=0 WHERE idempotency_key='dormant'`); err != nil {
		t.Fatal(err)
	}
	stats, err = q.Metrics(ctx, []string{name})
	if err != nil || stats[0].Runnable != 1 || stats[0].Dormant != 0 {
		t.Fatalf("revealed datum did not wake: %+v %v", stats, err)
	}
	j, err = q.Claim(ctx, name)
	if err != nil || j == nil {
		t.Fatal(j, err)
	}
	var key string
	if err = db.Pool.QueryRow(ctx, `SELECT idempotency_key FROM indexer_jobs WHERE id=$1`, j.ID).Scan(&key); err != nil || key != "dormant" {
		t.Fatalf("metric disagrees with claim key=%s error=%v", key, err)
	}
}
