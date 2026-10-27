package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

// These tests move only their disposable SQL fixture's deadlines. They prove
// logical ownership/retry persistence, never upstream physical closure or cost.
func recoveryExpire(t *testing.T, db *DB, p AdmissionPort) {
	t.Helper()
	_, err := db.Pool.Exec(context.Background(), `UPDATE provider_admission_ports SET usable_until=clock_timestamp()-interval '2 seconds',expires_at=clock_timestamp()-interval '1 second',cooldown_until='epoch' WHERE network=$1 AND provider=$2 AND port_id=$3`, p.Network, p.Provider, p.ID)
	if err != nil {
		t.Fatal(err)
	}
}

func recoveryRetryNow(t *testing.T, db *DB, p AdmissionPort) {
	t.Helper()
	recoveryExpire(t, db, p)
	_, err := db.Pool.Exec(context.Background(), `UPDATE provider_session_recovery_episodes SET next_retry_at=clock_timestamp()-interval '1 second' WHERE network=$1 AND provider=$2 AND port_id=$3 AND resolved_at IS NULL`, p.Network, p.Provider, p.ID)
	if err != nil {
		t.Fatal(err)
	}
}

type recoveryState struct {
	ID, Attempts, PredecessorToken, CandidateToken int64
	State, PredecessorOwner, CandidateOwner        string
	Retry                                          time.Time
}

func recoveryOpen(t *testing.T, db *DB, p AdmissionPort) recoveryState {
	t.Helper()
	var s recoveryState
	err := db.Pool.QueryRow(context.Background(), `SELECT id,attempts,state,predecessor_owner,predecessor_token,candidate_owner,candidate_token,next_retry_at FROM provider_session_recovery_episodes WHERE network=$1 AND provider=$2 AND port_id=$3 AND resolved_at IS NULL`, p.Network, p.Provider, p.ID).Scan(&s.ID, &s.Attempts, &s.State, &s.PredecessorOwner, &s.PredecessorToken, &s.CandidateOwner, &s.CandidateToken, &s.Retry)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func recoveryCandidate(t *testing.T, db *DB, r ProviderSessionRequest) ProviderSessionRequest {
	t.Helper()
	d, err := db.ProviderSession(context.Background(), "take", r)
	if err != nil || !d.Allowed || !d.Recovering {
		t.Fatalf("recovery candidate not admitted: %+v %v", d, err)
	}
	r.Token = d.Token
	return r
}

func TestProviderSessionRecoveryCrashFencesAndResolves(t *testing.T) {
	db, raw, p := admissionFixture(t)
	ctx := context.Background()
	first := takeSession(t, db, sessionRequest(p, 1, 0))
	second := sessionRequest(p, 2, 1)
	if _, err := db.Pool.Exec(ctx, `UPDATE provider_admission_ports SET usable_until=clock_timestamp()-interval '1 second',expires_at=clock_timestamp()+interval '1 second' WHERE provider='ogmios'`); err != nil {
		t.Fatal(err)
	}
	if d, err := db.ProviderSession(ctx, "take", second); err != nil || d.Allowed {
		t.Fatal("quarantine skipped", d, err)
	}
	recoveryExpire(t, db, first.Port)
	restarted, err := Open(ctx, config.Config{DatabaseURL: raw})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	second = recoveryCandidate(t, restarted, second)
	if second.Token <= first.Token {
		t.Fatal("new candidate reused stale token")
	}
	s := recoveryOpen(t, db, first.Port)
	if s.State != "connecting" || s.Attempts != 1 || s.PredecessorOwner != first.Owner || s.PredecessorToken != first.Token || s.CandidateToken != second.Token {
		t.Fatalf("lost immutable predecessor/candidate: %+v", s)
	}
	for _, action := range []string{"check", "release"} {
		if d, err := db.ProviderSession(ctx, action, first); err != nil || d.Allowed {
			t.Fatal("stale holder retained authority", action, d, err)
		}
	}
	if err := db.ProviderSessionOutcome(ctx, first, "transport"); !errors.Is(err, ErrProviderSessionOutcomeStale) {
		t.Fatal("stale failure changed replacement", err)
	}
	if err := db.ProviderSessionOutcome(ctx, first, "ready"); !errors.Is(err, ErrProviderSessionOutcomeStale) {
		t.Fatal("stale ready changed replacement", err)
	}
	if err := restarted.ProviderSessionOutcome(ctx, second, "ready"); err != nil {
		t.Fatal(err)
	}
	if err := restarted.ProviderSessionOutcome(ctx, second, "ready"); err != nil {
		t.Fatal("same candidate ready not idempotent", err)
	}
	var resolved, confirmations int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM provider_session_recovery_episodes WHERE state='resolved' AND resolved_at IS NOT NULL`).Scan(&resolved); err != nil || resolved != 1 {
		t.Fatal("ready did not resolve durable episode", resolved, err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM provider_session_recoveries`).Scan(&confirmations); err != nil || confirmations != 0 {
		t.Fatal("logical recovery fabricated physical confirmation", confirmations, err)
	}
	if d, err := db.ProviderSession(ctx, "release", second); err != nil || !d.Allowed || d.Recovering {
		t.Fatal("resolved release failed", d, err)
	}
}

func TestProviderSessionRecoveryConcurrentCandidatesAndFairness(t *testing.T) {
	db, raw, p := admissionFixture(t)
	ctx := context.Background()
	first := takeSession(t, db, sessionRequest(p, 1, 4))
	ingestion, foreground := sessionRequest(p, 2, 0), sessionRequest(p, 3, 1)
	// FIFO alone must not let the earlier foreground waiter skip ingestion.
	for _, r := range []ProviderSessionRequest{foreground, ingestion} {
		if d, err := db.ProviderSession(ctx, "take", r); err != nil || d.Allowed {
			t.Fatal(d, err)
		}
	}
	recoveryExpire(t, db, first.Port)
	if d, err := db.ProviderSession(ctx, "take", foreground); err != nil || d.Allowed {
		t.Fatal("fair class skipped", d, err)
	}
	replica, err := Open(ctx, config.Config{DatabaseURL: raw})
	if err != nil {
		t.Fatal(err)
	}
	defer replica.Close()
	var grants atomic.Int32
	var token atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			client := db
			if i%2 == 0 {
				client = replica
			}
			d, err := client.ProviderSession(ctx, "take", ingestion)
			if err != nil {
				t.Error(err)
			} else if d.Allowed {
				grants.Add(1)
				token.Store(d.Token)
			}
		}(i)
	}
	wg.Wait()
	if grants.Load() != 1 || token.Load() <= first.Token {
		t.Fatal("concurrent recovery granted more than one logical slot", grants.Load(), token.Load())
	}
	s := recoveryOpen(t, db, first.Port)
	if s.Attempts != 1 || s.CandidateOwner != ingestion.Owner {
		t.Fatalf("parallel poll consumed attempts or fairness: %+v", s)
	}
}

func TestProviderSessionRecoveryFailureIsIdempotentAndReadyCannotUndo(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	first := takeSession(t, db, sessionRequest(p, 1, 0))
	// A failure during an ordinary dial starts recovery without requiring a
	// schema-owner intervention or an already-expired predecessor.
	if err := db.ProviderSessionOutcome(ctx, first, "transport"); err != nil {
		t.Fatal(err)
	}
	one := recoveryOpen(t, db, first.Port)
	if err := db.ProviderSessionOutcome(ctx, first, "transport"); err != nil {
		t.Fatal(err)
	}
	two := recoveryOpen(t, db, first.Port)
	if one.Attempts != 1 || one.Retry != two.Retry || one.ID != two.ID {
		t.Fatal("duplicate failure consumed budget/restarted delay", one, two)
	}
	if err := db.ProviderSessionOutcome(ctx, first, "throttled"); err != nil {
		t.Fatal(err)
	}
	throttled := recoveryOpen(t, db, first.Port)
	var cooldown time.Time
	if err := db.Pool.QueryRow(ctx, `SELECT cooldown_until FROM provider_admission_ports WHERE provider='ogmios'`).Scan(&cooldown); err != nil {
		t.Fatal(err)
	}
	if throttled.Retry.Before(time.Now().Add(29*time.Second)) || cooldown.Before(time.Now().Add(29*time.Second)) {
		t.Fatal("429 shared minimum missing", throttled.Retry, cooldown)
	}
	for _, kind := range []string{"throttled", "transport", "close_failed", "close_failed"} {
		if err := db.ProviderSessionOutcome(ctx, first, kind); err != nil {
			t.Fatal(err)
		}
	}
	after := recoveryOpen(t, db, first.Port)
	if after.Retry != throttled.Retry || after.Attempts != 1 {
		t.Fatal("fallback close weakened/extended throttle or incremented attempts", after, throttled)
	}
	if err := db.ProviderSessionOutcome(ctx, first, "ready"); !errors.Is(err, ErrProviderSessionOutcomeStale) {
		t.Fatal("failed candidate later resolved", err)
	}
	if d, err := db.ProviderSession(ctx, "release", first); err != nil || !d.Allowed {
		t.Fatal(d, err)
	}
	var owner string
	if err := db.Pool.QueryRow(ctx, `SELECT lease_owner FROM provider_admission_ports WHERE provider='ogmios'`).Scan(&owner); err != nil || owner != first.Owner {
		t.Fatal("release lost occupied recovery tombstone", owner, err)
	}
	// An older conservative caller must not find an empty slot during backoff.
	r := sessionRequest(p, 2, 0)
	var allowed bool
	if err := db.Pool.QueryRow(ctx, `SELECT allowed FROM provider_session_admit('take',$1,$2,$3,$4,$5,$6,$7,$8,$9)`, r.Port.Network, r.Port.Provider, r.Port.ID, r.Owner, r.Class, r.Token, r.Wait.Milliseconds(), r.Hold.Milliseconds(), r.Grace.Milliseconds()).Scan(&allowed); err != nil || allowed {
		t.Fatal("legacy take bypassed recovery backoff", allowed, err)
	}
	if d, err := db.ProviderSession(ctx, "take", r); err != nil || d.Allowed || d.RetryAfter < 29*time.Second {
		t.Fatal("SQL restart did not preserve shared cooldown", d, err)
	}
}

func TestProviderSessionRecoveryAbandonedCandidateAndBoundedEscalation(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	first := takeSession(t, db, sessionRequest(p, 1, 0))
	recoveryExpire(t, db, first.Port)
	candidate := recoveryCandidate(t, db, sessionRequest(p, 2, 0))
	recoveryExpire(t, db, first.Port)
	next := sessionRequest(p, 3, 0)
	if d, err := db.ProviderSession(ctx, "take", next); err != nil || d.Allowed || d.RetryAfter < 900*time.Millisecond {
		t.Fatal("candidate crash skipped persisted failure delay", d, err)
	}
	s := recoveryOpen(t, db, first.Port)
	if s.Attempts != 1 || s.State != "retrying" || s.PredecessorOwner != first.Owner {
		t.Fatal("crash lost episode", s)
	}
	var outcomes []string
	if err := db.Pool.QueryRow(ctx, `SELECT outcomes FROM provider_session_recovery_attempts WHERE episode_id=$1 AND token=$2`, s.ID, candidate.Token).Scan(&outcomes); err != nil || len(outcomes) != 1 || outcomes[0] != "abandoned" {
		t.Fatal("crash outcome not durable", outcomes, err)
	}
	for attempt := int64(2); attempt <= 9; attempt++ {
		recoveryRetryNow(t, db, first.Port)
		next.Owner = fmt.Sprintf("%032x", attempt+10)
		// Remove only the superseded synthetic waiter's reservation; production
		// callers cancel theirs and existing bounded expiry handles crashes.
		if _, err := db.Pool.Exec(ctx, `DELETE FROM provider_admission_waiters`); err != nil {
			t.Fatal(err)
		}
		candidate = recoveryCandidate(t, db, next)
		if err := db.ProviderSessionOutcome(ctx, candidate, "transport"); err != nil {
			t.Fatal(err)
		}
		s = recoveryOpen(t, db, first.Port)
		if s.Attempts != attempt || s.ID == 0 || s.PredecessorOwner != first.Owner || s.PredecessorToken != first.Token {
			t.Fatal("retry reset history/predecessor", s)
		}
		var delay float64
		if err := db.Pool.QueryRow(ctx, `SELECT extract(epoch FROM e.next_retry_at-a.finished_at) FROM provider_session_recovery_episodes e JOIN provider_session_recovery_attempts a ON a.episode_id=e.id AND a.token=e.candidate_token WHERE e.id=$1`, s.ID).Scan(&delay); err != nil {
			t.Fatal(err)
		}
		want := float64(int64(1) << (attempt - 1))
		if attempt >= 8 {
			want = 300
			if s.State != "escalated" {
				t.Fatal("retry budget not escalated", s)
			}
		}
		if delay != want {
			t.Fatal("durable exponential delay", attempt, delay, want)
		}
	}
	// Escalated is visible but not permanently parked: after its five-minute
	// SQL deadline another exact candidate can prove recovery and resolve it.
	recoveryRetryNow(t, db, first.Port)
	candidate = recoveryCandidate(t, db, sessionRequest(p, 99, 0))
	if err := db.ProviderSessionOutcome(ctx, candidate, "ready"); err != nil {
		t.Fatal("escalated transient outage could not recover", err)
	}
}

func TestProviderSessionRecoveryReadyRequiresUsableCandidate(t *testing.T) {
	db, _, p := admissionFixture(t)
	first := takeSession(t, db, sessionRequest(p, 1, 0))
	recoveryExpire(t, db, first.Port)
	candidate := recoveryCandidate(t, db, sessionRequest(p, 2, 0))
	recoveryExpire(t, db, first.Port)
	if err := db.ProviderSessionOutcome(context.Background(), candidate, "ready"); !errors.Is(err, ErrProviderSessionOutcomeStale) {
		t.Fatal("expired network proof resolved episode", err)
	}
	if s := recoveryOpen(t, db, first.Port); s.State != "connecting" {
		t.Fatal("denied proof changed episode", s)
	}
}

func TestProviderSessionRecoveryMixedRevisionCannotClearTombstone(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	first := takeSession(t, db, sessionRequest(p, 1, 0))
	if err := db.ProviderSessionOutcome(ctx, first, "transport"); err != nil {
		t.Fatal(err)
	}
	recoveryExpire(t, db, first.Port)
	var allowed bool
	if err := db.Pool.QueryRow(ctx, `SELECT allowed FROM provider_session_admit('release',$1,$2,$3,$4,$5,$6,$7,$8,$9)`, first.Port.Network, first.Port.Provider, first.Port.ID, first.Owner, first.Class, first.Token, first.Wait.Milliseconds(), first.Hold.Milliseconds(), first.Grace.Milliseconds()).Scan(&allowed); err != nil || allowed {
		t.Fatal("old release cleared automatic recovery owner", allowed, err)
	}
	if ok, err := db.ConfirmProviderSessionTerminated(ctx, first.Port, first.Owner, first.Token, strings.Repeat("b", 64)); err != nil || ok {
		t.Fatal("manual confirmation raced automatic episode", ok, err)
	}
	var owner string
	var confirmations int
	if err := db.Pool.QueryRow(ctx, `SELECT lease_owner FROM provider_admission_ports WHERE provider='ogmios'`).Scan(&owner); err != nil || owner != first.Owner {
		t.Fatal("compatibility guard lost tombstone", owner, err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM provider_session_recoveries`).Scan(&confirmations); err != nil || confirmations != 0 {
		t.Fatal("denied confirmation wrote physical evidence", confirmations, err)
	}
	recoveryRetryNow(t, db, first.Port)
	candidate := recoveryCandidate(t, db, sessionRequest(p, 2, 0))
	if err := db.ProviderSessionOutcome(ctx, candidate, "ready"); err != nil {
		t.Fatal(err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT allowed FROM provider_session_admit('release',$1,$2,$3,$4,$5,$6,$7,$8,$9)`, candidate.Port.Network, candidate.Port.Provider, candidate.Port.ID, candidate.Owner, candidate.Class, candidate.Token, candidate.Wait.Milliseconds(), candidate.Hold.Milliseconds(), candidate.Grace.Milliseconds()).Scan(&allowed); err != nil || !allowed {
		t.Fatal("old orderly release blocked after resolved episode", allowed, err)
	}
}

func TestProviderSessionRecoveryAuthProtocolEscalateWithoutParking(t *testing.T) {
	for i, kind := range []string{"auth", "protocol", "release_failed", "close_failed"} {
		t.Run(kind, func(t *testing.T) {
			db, _, p := admissionFixture(t)
			first := takeSession(t, db, sessionRequest(p, i+1, 0))
			if err := db.ProviderSessionOutcome(context.Background(), first, kind); err != nil {
				t.Fatal(err)
			}
			s := recoveryOpen(t, db, first.Port)
			if (s.State == "escalated") != (kind == "auth" || kind == "protocol") {
				t.Fatal("fixed failure category lost", kind, s)
			}
			recoveryRetryNow(t, db, first.Port)
			candidate := recoveryCandidate(t, db, sessionRequest(p, 100, 0))
			if err := db.ProviderSessionOutcome(context.Background(), candidate, "ready"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProviderSessionRecoveryGenericRemainsConservative(t *testing.T) {
	db, _, p := admissionFixture(t)
	r := sessionRequest(p, 1, 0)
	r.Port.Provider = "utxorpc"
	first := takeSession(t, db, r)
	recoveryExpire(t, db, first.Port)
	r.Owner = strings.Repeat("b", 32)
	if d, err := db.ProviderSession(context.Background(), "take", r); err != nil || d.Allowed || d.Recovering {
		t.Fatal("generic provider silently adopted Ogmios recovery", d, err)
	}
	if err := db.ProviderSessionOutcome(context.Background(), first, "transport"); !errors.Is(err, ErrProviderSessionOutcomeInvalid) {
		t.Fatal("Ogmios outcomes allowed for generic provider", err)
	}
	if ok, err := db.ConfirmProviderSessionTerminated(context.Background(), first.Port, first.Owner, first.Token, strings.Repeat("c", 64)); err != nil || !ok {
		t.Fatal("generic physical-confirmation recovery changed", ok, err)
	}
}

func TestProviderSessionRecoveryValidationAndRedactedMetrics(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	first := takeSession(t, db, sessionRequest(p, 1, 0))
	if err := db.ProviderSessionOutcome(ctx, first, "https://credential.invalid/private"); !errors.Is(err, ErrProviderSessionOutcomeInvalid) {
		t.Fatal("raw outcome accepted", err)
	}
	for _, sql := range []string{
		`SELECT * FROM provider_ogmios_session_admit('take',NULL,'ogmios',repeat('a',64),repeat('b',32),0::smallint,0::bigint,12000,1000,2000)`,
		`SELECT * FROM provider_ogmios_session_admit('take','mainnet','ogmios',repeat('a',64),repeat('b',32),NULL::smallint,0::bigint,12000,1000,2000)`,
		`SELECT * FROM provider_ogmios_session_admit('take','mainnet','utxorpc',repeat('a',64),repeat('b',32),0::smallint,0::bigint,12000,1000,2000)`,
		`SELECT provider_ogmios_session_outcome('mainnet','ogmios',repeat('a',64),repeat('b',32),1,NULL)`,
	} {
		if _, err := db.Pool.Exec(ctx, sql); err == nil {
			t.Fatal("malformed recovery request accepted", sql)
		}
	}
	if err := db.ProviderSessionOutcome(ctx, first, "transport"); err != nil {
		t.Fatal(err)
	}
	metrics, err := db.ProviderSessionRecoveryMetrics(ctx)
	if err != nil || len(metrics) != 1 {
		t.Fatal(metrics, err)
	}
	m := metrics[0]
	if Number(m, "openEpisodes") != 1 || Number(m, "retrying") != 1 || Number(m, "attempts") != 1 || m["physicalClosureProved"] != false || m["billingKnown"] != false {
		t.Fatal("metrics assert unproved closure/billing or wrong recovery state", m)
	}
	for _, k := range []string{"owner", "candidateOwner", "predecessorOwner", "port", "portId", "port_id", "token", "url", "error"} {
		if _, ok := m[k]; ok {
			t.Fatal("sensitive recovery detail exposed", k)
		}
	}
}

func TestProviderSessionRecoveryTransactionRollbackAndRetention(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	first := takeSession(t, db, sessionRequest(p, 1, 0))
	recoveryExpire(t, db, first.Port)
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	r := sessionRequest(p, 2, 0)
	var allowed, recovering bool
	var token int64
	if err = tx.QueryRow(ctx, `SELECT allowed,token,recovery FROM provider_ogmios_session_admit('take',$1,$2,$3,$4,$5,$6,$7,$8,$9)`, r.Port.Network, r.Port.Provider, r.Port.ID, r.Owner, r.Class, r.Token, r.Wait.Milliseconds(), r.Hold.Milliseconds(), r.Grace.Milliseconds()).Scan(&allowed, &token, &recovering); err != nil || !allowed || !recovering {
		t.Fatal("transaction candidate not granted", allowed, recovering, err)
	}
	if _, err = tx.Exec(ctx, `SELECT 1/0`); err == nil {
		t.Fatal("failure injection did not abort transaction")
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var actualToken int64
	var owner string
	var count int
	if err = db.Pool.QueryRow(ctx, `SELECT lease_owner,lease_token FROM provider_admission_ports WHERE provider='ogmios'`).Scan(&owner, &actualToken); err != nil || owner != first.Owner || actualToken != first.Token {
		t.Fatal("failed transaction partially reassigned owner", owner, actualToken, err)
	}
	if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM provider_session_recovery_episodes`).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed transaction left partial episode", count, err)
	}
	candidate := recoveryCandidate(t, db, r)
	if err = db.ProviderSessionOutcome(ctx, candidate, "transport"); err != nil {
		t.Fatal(err)
	}
	open := recoveryOpen(t, db, first.Port)
	if _, err = db.Pool.Exec(ctx, `INSERT INTO provider_session_recovery_episodes(network,provider,port_id,predecessor_owner,predecessor_token,state,resolved_at) SELECT 'mainnet','ogmios',$1,$2,$3,'resolved',clock_timestamp()-interval '31 days' FROM generate_series(1,40)`, first.Port.ID, first.Owner, first.Token); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, `INSERT INTO provider_session_recovery_episodes(network,provider,port_id,predecessor_owner,predecessor_token,state,resolved_at) VALUES('mainnet','ogmios',$1,$2,$3,'resolved',clock_timestamp()-interval '29 days')`, first.Port.ID, first.Owner, first.Token); err != nil {
		t.Fatal(err)
	}
	var pruned int
	if err = db.Pool.QueryRow(ctx, `SELECT provider_session_recovery_prune()`).Scan(&pruned); err != nil || pruned != 32 {
		t.Fatal("retention exceeded bounded batch", pruned, err)
	}
	if err = db.Pool.QueryRow(ctx, `SELECT provider_session_recovery_prune()`).Scan(&pruned); err != nil || pruned != 8 {
		t.Fatal("old resolved episodes retained", pruned, err)
	}
	if s := recoveryOpen(t, db, first.Port); s.ID != open.ID {
		t.Fatal("unresolved episode pruned", s, open)
	}
	if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM provider_session_recovery_episodes WHERE resolved_at IS NOT NULL`).Scan(&count); err != nil || count != 1 {
		t.Fatal("fresh resolved history pruned", count, err)
	}
}

func TestProviderSessionRecoveryRoleBoundaries(t *testing.T) {
	db, _ := integrationDB(t)
	p := AdmissionPort{Network: "mainnet", Provider: "kupo", ID: strings.Repeat("a", 64)}
	ctx := context.Background()
	roles := []string{"aggro_api", "aggro_indexer", "aggro_authorizer", "aggro_operator", "aggro_console_collector", "aggro_console_web", "aggro_capacity_controller"}
	created := []string{}
	t.Cleanup(func() {
		if _, err := db.Pool.Exec(ctx, `DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
			t.Error(err)
			return
		}
		for _, role := range created {
			if _, err := db.Pool.Exec(ctx, "DROP ROLE "+role); err != nil {
				t.Error(err)
			}
		}
	})
	for _, role := range roles {
		var exists bool
		if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_roles WHERE rolname=$1)`, role).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			if _, err := db.Pool.Exec(ctx, "CREATE ROLE "+role+" NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE"); err != nil {
				t.Fatal(err)
			}
			created = append(created, role)
		}
	}
	// Create service roles before all migrations:030 really grants the old
	// helper, then041 must revoke those preserved-OID grants after renaming it.
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `SELECT provider_admission_reconcile_grants()`); err != nil {
		t.Fatal(err)
	}
	for i, role := range roles {
		conn, err := db.Pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = conn.Exec(ctx, "SET ROLE "+role); err != nil {
			conn.Release()
			t.Fatal(err)
		}
		for _, sql := range []string{
			`SELECT * FROM provider_session_recovery_episodes`,
			`UPDATE provider_session_recovery_episodes SET attempts=0`,
			`DELETE FROM provider_session_recovery_attempts`,
			`UPDATE provider_admission_ports SET lease_token=0`,
			`SELECT provider_session_recovery_prune()`,
			`SELECT provider_session_recovery_failure(1,1,'transport')`,
			`SELECT * FROM provider_session_admit_conservative('take','mainnet','ogmios',repeat('a',64),repeat('b',32),0::smallint,0::bigint,12000,1000,2000)`,
			`SELECT provider_session_confirm_terminated_conservative('mainnet','ogmios',repeat('a',64),repeat('b',32),1,true,repeat('c',64))`,
			`SELECT provider_admission_reconcile_grants()`,
			`SELECT provider_session_confirm_terminated('mainnet','ogmios',repeat('a',64),repeat('b',32),1,true,repeat('c',64))`,
		} {
			if _, err = conn.Exec(ctx, sql); err == nil {
				t.Error("role bypassed fixed routine boundary", role, sql)
			}
		}
		_, mutateErr := conn.Exec(ctx, `SELECT * FROM provider_ogmios_session_admit('cancel','mainnet','ogmios',$1,$2,0::smallint,0::bigint,12000,1000,2000)`, p.ID, fmt.Sprintf("%032x", i+1))
		mutator := i < 4
		if (mutateErr == nil) != mutator {
			t.Error("mutator scope changed", role, mutateErr)
		}
		_, outcomeErr := conn.Exec(ctx, `SELECT provider_ogmios_session_outcome('mainnet','ogmios',$1,$2,1,'transport')`, p.ID, fmt.Sprintf("%032x", i+1))
		if (outcomeErr == nil) != mutator {
			t.Error("outcome scope changed", role, outcomeErr)
		}
		_, metricsErr := conn.Exec(ctx, `SELECT * FROM provider_session_recovery_metrics()`)
		if (metricsErr == nil) != (mutator || role == "aggro_console_collector") {
			t.Error("redacted metrics scope wrong", role, metricsErr)
		}
		if _, err = conn.Exec(ctx, "RESET ROLE"); err != nil {
			t.Error(err)
		}
		conn.Release()
	}
}
