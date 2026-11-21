package queue

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestQueueCommitDoesNotBlockRenew(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	enqueue(t, q, "commit-renew")
	j := claim(t, q)
	inFn := make(chan struct{})
	release := make(chan struct{})
	commitErr := make(chan error, 1)
	go func() {
		commitErr <- q.Commit(ctx, j, func(tx pgx.Tx) error {
			close(inFn)
			<-release
			return nil
		})
	}()
	<-inFn
	start := time.Now()
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := q.Renew(rctx, j)
	elapsed := time.Since(start)
	close(release)
	if err != nil || elapsed >= time.Second {
		t.Fatalf("renew during commit: elapsed=%v error=%v", elapsed, err)
	}
	if err = <-commitErr; err != nil {
		t.Fatalf("commit: %v", err)
	}
	var finished bool
	if err = db.Pool.QueryRow(ctx, `SELECT finished_at IS NOT NULL FROM indexer_jobs WHERE id=$1::uuid`, j.ID).Scan(&finished); err != nil || !finished {
		t.Fatalf("finished=%v error=%v", finished, err)
	}
}

func TestQueueCommitTokenBumpDuringFnRollsBack(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	enqueue(t, q, "commit-bump")
	j := claim(t, q)
	err := q.Commit(ctx, j, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO home_rollups(scope,body) VALUES('queue-commit-bump','{}')`); err != nil {
			return err
		}
		_, err := db.Pool.Exec(ctx, `UPDATE indexer_jobs SET locked_until=NULL,claim_token=claim_token+1 WHERE id=$1::uuid`, j.ID)
		return err
	})
	if !errors.Is(err, ErrLostClaim) {
		t.Fatalf("commit after token bump: %v", err)
	}
	var effects int
	var finished bool
	if err = db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM home_rollups WHERE scope='queue-commit-bump'),finished_at IS NOT NULL FROM indexer_jobs WHERE id=$1::uuid`, j.ID).Scan(&effects, &finished); err != nil || effects != 0 || finished {
		t.Fatalf("effects=%d finished=%v error=%v", effects, finished, err)
	}
}

func TestQueueCommitRecoverSourceClaimsNoDeadlock(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db, SourceLeaseRequired: true}
	ctx := context.Background()
	lease, err := db.AcquireWorkerLease(ctx, "chain-source:mainnet", "owner", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	lctx := store.WithWorkerLease(ctx, lease)
	// Offsets run recovery before, during and after the commit's final statements.
	for i, offset := range []time.Duration{0, 20 * time.Millisecond, 120 * time.Millisecond, 250 * time.Millisecond, 400 * time.Millisecond} {
		key := fmt.Sprintf("deadlock-%d", i)
		if _, err = Enqueue(ctx, db.Pool, "chain-indexer-discover", map[string]string{"kind": "chain-discover"}, key, 0); err != nil {
			t.Fatal(err)
		}
		j, err := q.Claim(ctx, "chain-indexer-discover")
		if err != nil || j == nil {
			t.Fatal(j, err)
		}
		var wg sync.WaitGroup
		var commitErr, recoverErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			commitErr = q.Commit(lctx, j, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `SELECT pg_sleep(0.25)`)
				return err
			})
		}()
		go func() {
			defer wg.Done()
			time.Sleep(offset)
			recoverErr = q.RecoverSourceClaims(lctx)
		}()
		wg.Wait()
		for _, e := range []error{commitErr, recoverErr} {
			var pg *pgconn.PgError
			if errors.As(e, &pg) && pg.Code == "40P01" {
				t.Fatalf("offset %v deadlock: %v", offset, e)
			}
		}
		if recoverErr != nil || (commitErr != nil && !errors.Is(commitErr, ErrLostClaim)) {
			t.Fatalf("offset %v commit=%v recover=%v", offset, commitErr, recoverErr)
		}
		// Finish any leftover unfinished job so the next iteration claims its own.
		if _, err = db.Pool.Exec(ctx, `UPDATE indexer_jobs SET finished_at=COALESCE(finished_at,now()),locked_until=NULL WHERE idempotency_key=$1`, key); err != nil {
			t.Fatal(err)
		}
	}
}
