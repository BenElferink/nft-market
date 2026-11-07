package store

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func failReplacement(t *testing.T, db *DB, r ProviderSessionRequest) {
	t.Helper()
	if err := db.ProviderSessionOutcome(context.Background(), r, "transport"); err != nil {
		t.Fatal(err)
	}
	recoveryRetryNow(t, db, r.Port)
}
func budgetCount(t *testing.T, db *DB) int {
	t.Helper()
	var n int
	if err := db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM provider_session_recovery_attempts a JOIN provider_session_recovery_episodes e ON e.id=a.episode_id WHERE a.token<>e.predecessor_token`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
func assertBudgetDenied(t *testing.T, db *DB, r ProviderSessionRequest, want int) {
	t.Helper()
	ctx := context.Background()
	var owner string
	var token int64
	if err := db.Pool.QueryRow(ctx, `SELECT lease_owner,lease_token FROM provider_admission_ports WHERE provider='ogmios' AND port_id=$1`, r.Port.ID).Scan(&owner, &token); err != nil {
		t.Fatal(err)
	}
	d, err := db.ProviderSession(ctx, "take", r)
	if err != nil || d.Allowed || d.Token != token || d.RetryAfter != 5*time.Minute {
		t.Fatal("durable budget bypass", d, err)
	}
	var after string
	if err := db.Pool.QueryRow(ctx, `SELECT lease_owner FROM provider_admission_ports WHERE provider='ogmios' AND port_id=$1`, r.Port.ID).Scan(&after); err != nil || after != owner || budgetCount(t, db) != want {
		t.Fatal("denial changed owner or reserved attempt", err)
	}
}
func TestProviderReplacementHourlyBudgetSurvivesResolutionAndRestart(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	initial := takeSession(t, db, sessionRequest(p, 1, 0))
	// This creates a predecessor-token attempt. It must not spend a replacement.
	failReplacement(t, db, initial)
	var last ProviderSessionRequest
	for i := 2; i <= 7; i++ {
		last = recoveryCandidate(t, db, sessionRequest(p, i, 0))
		if i < 7 {
			failReplacement(t, db, last)
		}
	}
	if budgetCount(t, db) != 6 {
		t.Fatal("wrong replacement accounting")
	}
	if err := db.ProviderSessionOutcome(ctx, last, "ready"); err != nil {
		t.Fatal(err)
	}
	// A normal completed turn is not a replacement, and cannot reset history.
	if d, err := db.ProviderSession(ctx, "release", last); err != nil || !d.Allowed {
		t.Fatal(d, err)
	}
	recoveryExpire(t, db, last.Port)
	last = takeSession(t, db, sessionRequest(p, 8, 0))
	if budgetCount(t, db) != 6 {
		t.Fatal("ordinary turn spent or reset replacement budget")
	}
	recoveryExpire(t, db, last.Port)
	restarted, err := reopenIntegrationDB(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	next := sessionRequest(p, 9, 0)
	assertBudgetDenied(t, restarted, next, 6)
	// Exactly-expired lower boundary leaves five active reservations. The query
	// uses strict >, not rounded wall-hour buckets; no real-time sleep required.
	if _, err := db.Pool.Exec(ctx, `UPDATE provider_session_recovery_attempts SET started_at=clock_timestamp()-interval '1 hour' WHERE (episode_id,token)=(SELECT a.episode_id,a.token FROM provider_session_recovery_attempts a JOIN provider_session_recovery_episodes e ON e.id=a.episode_id WHERE a.token<>e.predecessor_token ORDER BY a.started_at LIMIT 1)`); err != nil {
		t.Fatal(err)
	}
	next = recoveryCandidate(t, restarted, next)
	if next.Token <= last.Token || budgetCount(t, db) != 7 {
		t.Fatal("expired window did not release one reservation")
	}
}
func TestProviderReplacementDailyBudgetAcrossEpisodes(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	last := takeSession(t, db, sessionRequest(p, 1, 0))
	recoveryExpire(t, db, last.Port)
	for i := 2; i <= 25; i++ {
		last = recoveryCandidate(t, db, sessionRequest(p, i, 0))
		if err := db.ProviderSessionOutcome(ctx, last, "ready"); err != nil {
			t.Fatal(err)
		}
		// Completed prior episodes remain within24h but outside1h. This isolates the
		// daily gate without relaxing the actual admission code or waiting a day.
		if _, err := db.Pool.Exec(ctx, `UPDATE provider_session_recovery_attempts SET started_at=clock_timestamp()-interval '2 hours'`); err != nil {
			t.Fatal(err)
		}
		recoveryExpire(t, db, last.Port)
	}
	next := sessionRequest(p, 26, 0)
	assertBudgetDenied(t, db, next, 24)
	// Even while the original port is capped, a separately identified physical
	// port has its own accounting, without a network alias bypass.
	other := p
	other.ID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	fresh := takeSession(t, db, sessionRequest(other, 50, 0))
	recoveryExpire(t, db, fresh.Port)
	_ = recoveryCandidate(t, db, sessionRequest(other, 51, 0))
	if _, err := db.Pool.Exec(ctx, `UPDATE provider_session_recovery_attempts SET started_at=clock_timestamp()-interval '24 hours' WHERE (episode_id,token)=(SELECT a.episode_id,a.token FROM provider_session_recovery_attempts a JOIN provider_session_recovery_episodes e ON e.id=a.episode_id WHERE e.port_id=$1 ORDER BY a.started_at LIMIT 1)`, p.ID); err != nil {
		t.Fatal(err)
	}
	next = recoveryCandidate(t, db, next)
	if next.Token <= last.Token {
		t.Fatal("daily boundary did not release")
	}
}
func TestProviderReplacementLastHourlySlotIsAtomic(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	first := takeSession(t, db, sessionRequest(p, 1, 0))
	recoveryExpire(t, db, first.Port)
	for i := 2; i <= 6; i++ {
		candidate := recoveryCandidate(t, db, sessionRequest(p, i, 0))
		failReplacement(t, db, candidate)
	}
	replica, err := reopenIntegrationDB(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer replica.Close()
	var grants atomic.Int32
	var winner ProviderSessionRequest
	var winnerMu sync.Mutex
	var wg sync.WaitGroup
	requests := make([]ProviderSessionRequest, 16)
	for i := range requests {
		requests[i] = sessionRequest(p, 7+i, 0)
	}
	for i, request := range requests {
		wg.Add(1)
		go func(i int, request ProviderSessionRequest) {
			defer wg.Done()
			client := db
			if i%2 == 1 {
				client = replica
			}
			d, err := client.ProviderSession(ctx, "take", request)
			if err != nil {
				t.Error(err)
			} else if d.Allowed {
				grants.Add(1)
				request.Token = d.Token
				winnerMu.Lock()
				winner = request
				winnerMu.Unlock()
			}
		}(i, request)
	}
	wg.Wait()
	if grants.Load() != 1 || budgetCount(t, db) != 6 {
		t.Fatal("parallel distinct owners overspent last slot", grants.Load())
	}
	failReplacement(t, db, winner)
	// Remove the losing bounded waiters so the next denial is the quota, not
	// the fair-queue ordering of one of the concurrent requests.
	for _, r := range requests {
		if _, err := db.ProviderSession(ctx, "cancel", r); err != nil {
			t.Fatal(err)
		}
	}
	assertBudgetDenied(t, replica, sessionRequest(p, 99, 0), 6)
}
