package store

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/config"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBlockfrostBudgetSerializesReplicasAndSurvivesRecreation(t *testing.T) {
	db, raw := integrationDB(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			yes, err := db.ReserveBlockfrost(ctx, "mainnet")
			if err != nil {
				t.Error(err)
			}
			if yes {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	if allowed.Load() != 10 {
		t.Fatalf("minute limit %d", allowed.Load())
	}
	restarted, err := Open(ctx, config.Config{DatabaseURL: raw})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if ok, err := restarted.ReserveBlockfrost(ctx, "mainnet"); err != nil || ok {
		t.Fatalf("restart reset budget %v %v", ok, err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE blockfrost_budget SET minute=minute-interval '1 minute',day_calls=999"); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.ReserveBlockfrost(ctx, "mainnet"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE blockfrost_budget SET minute=minute-interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.ReserveBlockfrost(ctx, "mainnet"); err != nil || ok {
		t.Fatal("daily cap", ok, err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE blockfrost_budget SET day=day-1,minute=minute-interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.ReserveBlockfrost(ctx, "mainnet"); err != nil || !ok {
		t.Fatal("UTC rollover", ok, err)
	}
	var day, minute int
	if err := db.Pool.QueryRow(ctx, "SELECT day_calls,minute_calls FROM blockfrost_budget WHERE network='mainnet'").Scan(&day, &minute); err != nil || day != 1 || minute != 1 {
		t.Fatal(day, minute, err)
	}
}

// Hold the shared row across a real minute boundary: the waiting reservation
// must account against the new minute, not its statement's pre-lock timestamp.
func TestBlockfrostReservationUsesTimeAfterLockWait(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO blockfrost_budget VALUES('mainnet',(clock_timestamp() AT TIME ZONE 'UTC')::date,10,date_trunc('minute',clock_timestamp()),10)`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var network string
	if err := tx.QueryRow(ctx, `SELECT network FROM blockfrost_budget WHERE network='mainnet' FOR UPDATE`).Scan(&network); err != nil {
		t.Fatal(err)
	}
	type result struct {
		allowed bool
		err     error
	}
	done := make(chan result, 1)
	go func() { allowed, err := db.ReserveBlockfrost(ctx, "mainnet"); done <- result{allowed, err} }()
	// Ensure the client reached a lock wait before crossing the boundary.
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting bool
		err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE '%blockfrost_budget%')`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("reservation never waited on shared row")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var waitSeconds float64
	if err := tx.QueryRow(ctx, `SELECT EXTRACT(EPOCH FROM date_trunc('minute',clock_timestamp())+interval '1 minute'-clock_timestamp())::double precision`).Scan(&waitSeconds); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Duration(waitSeconds*float64(time.Second)) + 100*time.Millisecond)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil || !r.allowed {
		t.Fatalf("waiting request charged to old minute: %v %v", r.allowed, r.err)
	}
	var current bool
	var calls int
	if err := db.Pool.QueryRow(ctx, `SELECT minute=date_trunc('minute',clock_timestamp()),minute_calls FROM blockfrost_budget WHERE network='mainnet'`).Scan(&current, &calls); err != nil || !current || calls != 1 {
		t.Fatal(current, calls, err)
	}
}
