package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestStreamFrameAccountingRestrictedPG18Atomicity(t *testing.T) {
	owner, _ := integrationDB(t)
	ctx := context.Background()
	if _, err := owner.Pool.Exec(ctx, `CREATE ROLE aggro_nft353_broker_ci LOGIN PASSWORD 'nft353-local-test-only' NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS IN ROLE aggro_render_broker`); err != nil {
		t.Fatal(err)
	}
	cfg := owner.Pool.Config().Copy()
	cfg.ConnConfig.User = "aggro_nft353_broker_ci"
	cfg.ConnConfig.Password = "nft353-local-test-only"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		if _, err := owner.Pool.Exec(context.Background(), `DROP ROLE aggro_nft353_broker_ci`); err != nil {
			t.Error(err)
		}
	})
	db := &DB{Pool: pool}
	var identity string
	if err := pool.QueryRow(ctx, `SELECT current_user`).Scan(&identity); err != nil || identity != "aggro_nft353_broker_ci" {
		t.Fatal("restricted login absent", err)
	}
	r := ProviderSessionRequest{Port: AdmissionPort{Network: "mainnet", Provider: "utxorpc", ID: strings.Repeat("a", 64)}, Owner: strings.Repeat("b", 32), Class: 0, Wait: time.Second, Hold: 8 * time.Second, Grace: 2 * time.Second}
	granted, err := db.ProviderSession(ctx, "take", r)
	if err != nil || !granted.Allowed {
		t.Fatal("lease unavailable", err)
	}
	r.Token = granted.Token
	counts := func(want int) {
		t.Helper()
		var events, messages int
		if err := owner.Pool.QueryRow(ctx, `SELECT stream_events,protocol_messages FROM operations.provider_admission_ports WHERE provider='utxorpc'`).Scan(&events, &messages); err != nil || events != want || messages != want {
			t.Fatalf("partial counters %d/%d want %d: %v", events, messages, want, err)
		}
	}
	allowed, err := db.RecordProviderStreamFrame(ctx, r)
	if err != nil || !allowed {
		t.Fatal("valid frame refused", err)
	}
	counts(1)
	if _, err = owner.Pool.Exec(ctx, `UPDATE operations.provider_admission_ports SET stream_events=0,protocol_messages=0`); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"stale-owner", "stale-token"} {
		bad := r
		if kind == "stale-owner" {
			bad.Owner = strings.Repeat("c", 32)
		} else {
			bad.Token++
		}
		if ok, err := db.RecordProviderStreamFrame(ctx, bad); err != nil || ok {
			t.Fatal(kind, ok, err)
		}
		counts(0)
	}
	if _, err = owner.Pool.Exec(ctx, `UPDATE operations.provider_admission_ports SET usable_until=clock_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.RecordProviderStreamFrame(ctx, r); err != nil || ok {
		t.Fatal("expired lease accepted", ok, err)
	}
	counts(0)
	if _, err = owner.Pool.Exec(ctx, `UPDATE operations.provider_admission_ports SET usable_until=clock_timestamp()+interval '8 seconds'`); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if ok, err := db.RecordProviderStreamFrame(canceled, r); err == nil || ok {
		t.Fatal("canceled frame accepted")
	}
	counts(0)
	// Cancellation while the real statement waits for the admission row lock
	// may have an uncertain commit outcome, but must never leave a partial pair.
	locked, err := owner.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = locked.Exec(ctx, `SELECT 1 FROM operations.provider_admission_ports WHERE provider='utxorpc' FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	waiting, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	ok, waitErr := db.RecordProviderStreamFrame(waiting, r)
	stop()
	if err = locked.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if ok || waitErr == nil {
		t.Fatal("blocked canceled statement accepted")
	}
	// The canceled call may finish after its client returns. Retire that
	// restricted pool and prove its backends are gone before observing the
	// final 0+0/1+1 result or resetting the next fault-injection phase.
	retireCtx, retireCancel := context.WithTimeout(ctx, 5*time.Second)
	defer retireCancel()
	retired := make(chan struct{})
	retiringPool := pool
	go func() { retiringPool.Close(); close(retired) }()
	select {
	case <-retired:
	case <-retireCtx.Done():
		t.Fatal("restricted pool retirement timed out", retireCtx.Err())
	}
	for {
		var remaining bool
		if err = owner.Pool.QueryRow(retireCtx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE usename='aggro_nft353_broker_ci')`).Scan(&remaining); err != nil {
			t.Fatal("restricted backend retirement unavailable", err)
		}
		if !remaining {
			break
		}
		select {
		case <-retireCtx.Done():
			t.Fatal("restricted backend remained after retirement", retireCtx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	var events, messages int
	if err = owner.Pool.QueryRow(ctx, `SELECT stream_events,protocol_messages FROM operations.provider_admission_ports WHERE provider='utxorpc' FOR UPDATE`).Scan(&events, &messages); err != nil || events != messages || events < 0 || events > 1 {
		t.Fatalf("canceled response left partial accounting %d/%d: %v", events, messages, err)
	}
	if _, err = owner.Pool.Exec(ctx, `UPDATE operations.provider_admission_ports SET stream_events=0,protocol_messages=0`); err != nil {
		t.Fatal(err)
	}
	pool, err = pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	db.Pool = pool
	// Force the second metric's write to fail after the first could have run.
	if _, err = owner.Pool.Exec(ctx, `ALTER TABLE operations.provider_admission_ports ADD CONSTRAINT nft353_message_failure CHECK(protocol_messages=0)`); err != nil {
		t.Fatal(err)
	}
	// Retirement may consume the old lease's remaining lifetime. Keep this
	// phase about SQL failure, rather than an unrelated expired-lease refusal.
	if _, err = owner.Pool.Exec(ctx, `UPDATE operations.provider_admission_ports SET usable_until=clock_timestamp()+interval '8 seconds'`); err != nil {
		t.Fatal(err)
	}
	if current, err := db.ProviderSession(ctx, "check", r); err != nil || !current.Allowed {
		t.Fatal("fresh restricted lease unavailable", current, err)
	}
	if ok, err := db.RecordProviderStreamFrame(ctx, r); err == nil || ok {
		t.Fatal("statement failure was hidden")
	}
	counts(0)
	if _, err = pool.Exec(ctx, `SELECT * FROM operations.provider_admission_ports`); err == nil {
		t.Fatal("restricted login gained underlying table access")
	}
}
