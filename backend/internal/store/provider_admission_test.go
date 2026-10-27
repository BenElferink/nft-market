package store

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

func admissionFixture(t *testing.T) (*DB, string, AdmissionPort) {
	t.Helper()
	db, raw := integrationDB(t)
	if _, err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return db, raw, AdmissionPort{Network: "mainnet", Provider: "kupo", ID: strings.Repeat("a", 64)}
}
func TestProviderRequestsAreGlobalSlidingAndSurviveRestart(t *testing.T) {
	db, raw, p := admissionFixture(t)
	ctx := context.Background()
	replica, err := Open(ctx, config.Config{DatabaseURL: raw})
	if err != nil {
		t.Fatal(err)
	}
	defer replica.Close()
	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			client := db
			if i%2 == 1 {
				client = replica
			}
			d, e := client.ReserveProviderRequest(ctx, p, int16(i%2), 5)
			if e != nil {
				t.Error(e)
			}
			if d.Allowed {
				admitted.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if admitted.Load() != 5 {
		t.Fatalf("global Free RPS limit: %d", admitted.Load())
	}
	restarted, err := Open(ctx, config.Config{DatabaseURL: raw})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	d, err := restarted.ReserveProviderRequest(ctx, p, 1, 5)
	if err != nil || d.Allowed || d.RetryAfter <= 0 || d.RetryAfter > time.Second {
		t.Fatalf("restart reset request budget: %+v %v", d, err)
	}
	// An individual one-second sliding window, rather than wall-second buckets,
	// remains full across a wall clock boundary.
	if _, err = db.Pool.Exec(ctx, `UPDATE provider_admission_ports SET request_times=array_fill(clock_timestamp()-interval '800 milliseconds',ARRAY[5]),ingestion_times='{}',foreground_times='{}'`); err != nil {
		t.Fatal(err)
	}
	d, err = db.ReserveProviderRequest(ctx, p, 1, 5)
	if err != nil || d.Allowed || d.RetryAfter > 250*time.Millisecond {
		t.Fatalf("sliding window not retained: %+v %v", d, err)
	}
	time.Sleep(250 * time.Millisecond)
	d, err = db.ReserveProviderRequest(ctx, p, 1, 5)
	if err != nil || !d.Allowed {
		t.Fatalf("sliding window did not release: %+v %v", d, err)
	}
	// A mismatched network cannot create a second budget for the same port.
	wrong := p
	wrong.Network = "preview"
	if _, err = db.ReserveProviderRequest(ctx, wrong, 1, 5); err == nil {
		t.Fatal("network mismatch multiplied a physical port budget")
	}
	if _, err = db.ReserveProviderRequest(ctx, p, 1, 20); err == nil {
		t.Fatal("Flexible RPS accepted while Free selected")
	}
}
func TestPublicProviderBurstReservesIngestionAndTransactionCapacity(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	var allowed int
	for i := 0; i < 25; i++ {
		d, e := db.ReserveProviderRequest(ctx, p, 4, 5)
		if e != nil {
			t.Fatal(e)
		}
		if d.Allowed {
			allowed++
		}
	}
	if allowed != 3 {
		t.Fatal("public burst consumed reserved capacity", allowed)
	}
	for _, class := range []int16{0, 1} {
		d, e := db.ReserveProviderRequest(ctx, p, class, 5)
		if e != nil || !d.Allowed {
			t.Fatal("protected work starved", class, d, e)
		}
	}
	// Provider rejection imposes a shared cooldown; new clients do not retry the
	// rejected upstream independently.
	if err := db.ProviderCooldown(ctx, p, 30*time.Second); err != nil {
		t.Fatal(err)
	}
	d, e := db.ReserveProviderRequest(ctx, p, 0, 5)
	if e != nil || d.Allowed || d.RetryAfter < 29*time.Second {
		t.Fatal("cooldown not shared", d, e)
	}
}
func sessionRequest(p AdmissionPort, owner int, class int16) ProviderSessionRequest {
	p.Provider = "ogmios"
	return ProviderSessionRequest{Port: p, Owner: fmt.Sprintf("%032x", owner), Class: class, Wait: 12 * time.Second, Hold: time.Second, Grace: 2 * time.Second}
}
func takeSession(t *testing.T, db *DB, r ProviderSessionRequest) ProviderSessionRequest {
	t.Helper()
	d, e := db.ProviderSession(context.Background(), "take", r)
	if e != nil || !d.Allowed {
		t.Fatalf("session not admitted: %+v %v", d, e)
	}
	r.Token = d.Token
	return r
}
func TestProviderSessionsFenceExpiryCrashAndStaleRelease(t *testing.T) {
	db, raw, p := admissionFixture(t)
	ctx := context.Background()
	first := takeSession(t, db, sessionRequest(p, 1, 0))
	second := sessionRequest(p, 2, 1)
	replica, e := Open(ctx, config.Config{DatabaseURL: raw})
	if e != nil {
		t.Fatal(e)
	}
	defer replica.Close()
	d, e := replica.ProviderSession(ctx, "take", second)
	if e != nil || d.Allowed {
		t.Fatal("replica exceeded Free's one session", d, e)
	}
	// Simulate a crashed holder whose usable deadline passed. The reconnect
	// quarantine remains occupied; expiry is not a reason for overlap.
	if _, e = db.Pool.Exec(ctx, `UPDATE provider_admission_ports SET usable_until=clock_timestamp()-interval '1 millisecond',expires_at=clock_timestamp()+interval '150 milliseconds' WHERE provider='ogmios'`); e != nil {
		t.Fatal(e)
	}
	d, e = db.ProviderSession(ctx, "check", first)
	if e != nil || d.Allowed {
		t.Fatal("expired lease remained usable", d, e)
	}
	d, e = replica.ProviderSession(ctx, "take", second)
	if e != nil || d.Allowed {
		t.Fatal("reconnect ignored quarantine", d, e)
	}
	time.Sleep(200 * time.Millisecond)
	d, e = replica.ProviderSession(ctx, "take", second)
	if e != nil || !d.Allowed || !d.Recovering {
		t.Fatal("expired crashed holder did not enter fenced automatic recovery", d, e)
	}
	second.Token = d.Token
	// This SQL contract fixture supplies a synthetic ready outcome. Physical
	// and same-socket protocol observations are covered in provider tests.
	if e = replica.ProviderSessionOutcome(ctx, second, "ready"); e != nil {
		t.Fatal("logical recovery outcome was not persisted", e)
	}
	if second.Token <= first.Token {
		t.Fatal("restart failed to advance fence", first.Token, second.Token)
	}
	d, e = db.ProviderSession(ctx, "release", first)
	if e != nil || d.Allowed {
		t.Fatal("stale holder released a newer connection", d, e)
	}
	d, e = replica.ProviderSession(ctx, "check", second)
	if e != nil || !d.Allowed {
		t.Fatal("new holder was invalidated", d, e)
	}
	d, e = replica.ProviderSession(ctx, "release", second)
	if e != nil || !d.Allowed {
		t.Fatal("orderly release failed", d, e)
	}
	if d, e = db.ProviderSession(ctx, "take", sessionRequest(p, 3, 0)); e != nil || d.Allowed || d.RetryAfter <= 0 {
		t.Fatal("physical-close release skipped reconnect headroom", d, e)
	}
	expireReleasedSessions(t, db)
	if d, e = db.ProviderSession(ctx, "take", sessionRequest(p, 3, 0)); e != nil || !d.Allowed {
		t.Fatal("released slot did not recover", d, e)
	}
}
func expireReleasedSessions(t *testing.T, db *DB) {
	t.Helper()
	if _, err := db.Pool.Exec(context.Background(), `UPDATE provider_admission_ports SET expires_at=clock_timestamp()-interval '1 millisecond' WHERE lease_owner=''`); err != nil {
		t.Fatal(err)
	}
}
func TestProviderSessionTurnsAreFairAndPublicQueueIsBounded(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	held := takeSession(t, db, sessionRequest(p, 1, 4))
	tx, ingestion := sessionRequest(p, 2, 1), sessionRequest(p, 3, 0)
	for _, r := range []ProviderSessionRequest{tx, ingestion} {
		if d, e := db.ProviderSession(ctx, "take", r); e != nil || d.Allowed {
			t.Fatal("parallel session", d, e)
		}
	}
	for i := 10; i < 30; i++ {
		if d, e := db.ProviderSession(ctx, "take", sessionRequest(p, i, 4)); e != nil || d.Allowed {
			t.Fatal("public queue bypassed holder", d, e)
		}
	}
	var public, total int
	if e := db.Pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE work_class=4),count(*) FROM provider_admission_waiters`).Scan(&public, &total); e != nil || public != 8 || total != 10 {
		t.Fatal("unbounded global public queue", public, total, e)
	}
	if _, e := db.ProviderSession(ctx, "release", held); e != nil {
		t.Fatal(e)
	}
	expireReleasedSessions(t, db)
	// Round robin starts with ingestion even when transaction/public enqueued
	// earlier; then fresh transaction wins the next turn ahead of the burst.
	if d, e := db.ProviderSession(ctx, "take", tx); e != nil || d.Allowed {
		t.Fatal("waiting ingestion was skipped", d, e)
	}
	ingestion = takeSession(t, db, ingestion)
	if _, e := db.ProviderSession(ctx, "release", ingestion); e != nil {
		t.Fatal(e)
	}
	expireReleasedSessions(t, db)
	tx = takeSession(t, db, tx)
	if _, e := db.ProviderSession(ctx, "release", tx); e != nil {
		t.Fatal(e)
	}
	expireReleasedSessions(t, db)
	if d, e := db.ProviderSession(ctx, "take", sessionRequest(p, 10, 4)); e != nil || !d.Allowed {
		t.Fatal("public work never receives a turn", d, e)
	}
}
func TestProviderAdmissionMetricsAreSeparateAndBillingUnknown(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	if _, e := db.ReserveProviderRequest(ctx, p, 0, 5); e != nil {
		t.Fatal(e)
	}
	for _, kind := range []string{"call", "message", "message", "stream_event", "stream_event", "stream_event"} {
		if e := db.RecordProviderMetric(ctx, p, kind, 1); e != nil {
			t.Fatal(e)
		}
	}
	metrics, e := db.ProviderAdmissionMetrics(ctx)
	if e != nil || len(metrics) != 1 {
		t.Fatal(metrics, e)
	}
	m := metrics[0]
	if Number(m, "protocolCalls") != 2 || Number(m, "protocolMessages") != 2 || Number(m, "streamEvents") != 3 || m["billingKnown"] != false {
		t.Fatal("calls/messages/events or unknown billing conflated", m)
	}
	for _, key := range []string{"port_id", "portId", "hostname", "url", "credential"} {
		if _, ok := m[key]; ok {
			t.Fatal("private provider identity exposed", key)
		}
	}
}

func TestProviderAdmissionServiceRolesCannotRewriteOrRecoverLeases(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	created := []string{}
	t.Cleanup(func() {
		if _, e := db.Pool.Exec(ctx, `DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public`); e != nil {
			t.Error(e)
			return
		}
		for _, role := range created {
			if _, e := db.Pool.Exec(ctx, "DROP ROLE "+role); e != nil {
				t.Error(e)
			}
		}
	})
	for _, role := range []string{"aggro_api", "aggro_indexer", "aggro_authorizer", "aggro_console_collector"} {
		var exists bool
		if e := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_roles WHERE rolname=$1)`, role).Scan(&exists); e != nil {
			t.Fatal(e)
		}
		if !exists {
			if _, e := db.Pool.Exec(ctx, "CREATE ROLE "+role+" NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE"); e != nil {
				t.Fatal(e)
			}
			created = append(created, role)
		}
	}
	if _, e := db.Pool.Exec(ctx, `SELECT provider_admission_reconcile_grants()`); e != nil {
		t.Fatal(e)
	}
	for _, role := range []string{"aggro_api", "aggro_indexer", "aggro_authorizer", "aggro_console_collector"} {
		conn, e := db.Pool.Acquire(ctx)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = conn.Exec(ctx, "SET ROLE "+role); e != nil {
			conn.Release()
			t.Fatal(e)
		}
		for _, sql := range []string{`UPDATE provider_admission_ports SET lease_owner=''`, `DELETE FROM provider_admission_waiters`, `INSERT INTO provider_session_recoveries VALUES('mainnet','ogmios','invalid',1,'forged','forged',now(),'forged')`, `SELECT provider_session_confirm_terminated('mainnet','ogmios','` + p.ID + `','` + strings.Repeat("b", 32) + `',1,true,'` + strings.Repeat("c", 64) + `')`, `SELECT provider_admission_reconcile_grants()`} {
			if _, err := conn.Exec(ctx, sql); err == nil {
				t.Errorf("%s bypassed provider admission role boundary: %s", role, sql)
			}
		}
		if _, e = conn.Exec(ctx, `SELECT * FROM provider_admission_metrics()`); e != nil {
			t.Error("read-only redacted metrics denied", role, e)
		}
		_, mutation := conn.Exec(ctx, `SELECT * FROM provider_request_reserve('mainnet','kupo','`+p.ID+`',0::smallint,5)`)
		if (mutation == nil) != (role != "aggro_console_collector") {
			t.Error("reservation role scope wrong", role, mutation)
		}
		conn.Exec(ctx, "RESET ROLE")
		conn.Release()
	}
}

func TestFreshQueryBurstCannotConsumeIngestionRequestPosition(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	for _, class := range []int16{1, 0} {
		if _, err := db.Pool.Exec(ctx, `UPDATE provider_admission_ports SET request_times='{}',public_times='{}',ingestion_times='{}',foreground_times='{}'`); err != nil {
			t.Fatal(err)
		}
		admitted := 0
		for i := 0; i < 30; i++ {
			d, err := db.ReserveProviderRequest(ctx, p, class, 5)
			if err != nil {
				t.Fatal(err)
			}
			if d.Allowed {
				admitted++
			}
		}
		if admitted != 4 {
			t.Fatal("burst did not preserve opposite work class", class, admitted)
		}
		opposite := int16(0)
		if class == 0 {
			opposite = 1
		}
		if d, err := db.ReserveProviderRequest(ctx, p, opposite, 5); err != nil || !d.Allowed {
			t.Fatal("opposite class starved", class, d, err)
		}
	}
}
