package capacity

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

func capacityDB(t *testing.T) *store.DB {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL local disposable PostgreSQL is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("capacity fixture requires explicit loopback aggro_go_ci database")
	}
	pc, err := pgxpool.ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	pc.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	lockCtx, lockCancel := context.WithTimeout(context.Background(), time.Minute)
	defer lockCancel()
	for {
		var locked bool
		if err = lock.QueryRow(lockCtx, `SELECT pg_try_advisory_lock(714903518)`).Scan(&locked); err != nil {
			t.Fatal(err)
		}
		if locked {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Cleanup(func() {
		_, _ = lock.Exec(context.Background(), `SELECT pg_advisory_unlock(714903518)`)
		lock.Release()
		pool.Close()
	})
	peer, _, err := net.SplitHostPort(lock.Conn().PgConn().Conn().RemoteAddr().String())
	if err != nil || (peer != "127.0.0.1" && peer != "::1") {
		t.Fatal("unsafe capacity fixture peer")
	}
	var database string
	if err = lock.QueryRow(context.Background(), `SELECT current_database()`).Scan(&database); err != nil || database != "aggro_go_ci" {
		t.Fatal("unsafe capacity fixture database")
	}
	if _, err = pool.Exec(context.Background(), `DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public; DO $$ BEGIN IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_capacity_controller') THEN CREATE ROLE aggro_capacity_controller LOGIN CONNECTION LIMIT 4; END IF; END $$`); err != nil {
		t.Fatal(err)
	}
	db := &store.DB{Pool: pool}
	if _, err = db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	return db
}

func seed(t *testing.T, db *store.DB, target Target, o Observation, c Controls) {
	t.Helper()
	e := struct {
		Cost           CostEvidence    `json:"cost"`
		Qualifications []Qualification `json:"qualifications"`
	}{c.Cost, c.Qualifications}
	_, err := db.Pool.Exec(context.Background(), `INSERT INTO capacity_controls(target_hash,version,armed,dry_run,evidence) VALUES($1,$2,$3,$4,$5) ON CONFLICT(target_hash) DO UPDATE SET version=capacity_controls.version+1,armed=EXCLUDED.armed,dry_run=EXCLUDED.dry_run,evidence=EXCLUDED.evidence`, target.Fingerprint(), c.Version, c.Armed, c.DryRun, marshal(e))
	if err != nil {
		t.Fatal(err)
	}
	proof := SignalProvenance{strings.Repeat("d", 64), strings.Repeat("d", 64), strings.Repeat("d", 64), strings.Repeat("d", 64)}
	_, err = db.Pool.Exec(context.Background(), `INSERT INTO capacity_signal_evidence(target_hash,observed_at,receipt_sha256,signals,provenance) VALUES($1,$2,$3,$4,$5) ON CONFLICT(target_hash) DO UPDATE SET observed_at=EXCLUDED.observed_at,signals=EXCLUDED.signals,provenance=EXCLUDED.provenance`, target.Fingerprint(), o.Metrics.At, strings.Repeat("d", 64), marshal(o.Metrics), marshal(proof))
	if err != nil {
		t.Fatal(err)
	}
}

type fakePlatform struct {
	mu        sync.Mutex
	o         Observation
	applies   int
	observes  int
	done      bool
	failed    bool
	ambiguous bool
	applyErr  error
	onApply   func()
	onObserve func()
}

func (f *fakePlatform) Observe(ctx context.Context, t Target) (Observation, error) {
	f.mu.Lock()
	f.observes++
	o, callback := f.o, f.onObserve
	f.mu.Unlock()
	if callback != nil {
		callback()
	}
	return o, nil
}
func (f *fakePlatform) Apply(ctx context.Context, t Target, i Intent) (string, error) {
	f.mu.Lock()
	f.applies++
	callback := f.onApply
	err := f.applyErr
	if err == nil {
		f.o.Profile = i.Desired
		if i.Action == "sql" {
			f.o.SQLIntent = i.ID
			f.o.SQLSettingsVersion++
		} else {
			f.o.WorkerIntent = i.ID
			f.o.WorkerETag += "-changed"
		}
	}
	f.mu.Unlock()
	if callback != nil {
		callback()
	}
	return "fixture-operation", err
}
func (f *fakePlatform) Reconcile(ctx context.Context, t Target, i Intent) (Operation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return Operation{Done: f.done, Failed: f.failed, Ambiguous: f.ambiguous}, nil
}
func (f *fakePlatform) set(o Observation) { f.mu.Lock(); f.o = o; f.mu.Unlock() }
func (f *fakePlatform) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.applies, f.observes
}

func controllerFixture(t *testing.T) (*Controller, *fakePlatform, *store.DB, *time.Time, Observation, Controls) {
	t.Helper()
	db := capacityDB(t)
	now := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
	target, o, controls := fixture(now)
	seed(t, db, target, o, controls)
	f := &fakePlatform{o: o}
	c := &Controller{Target: target, Journal: Journal{Pool: db.Pool}, Platform: f, Now: func() time.Time { return now }, AllowMutations: true, BudgetCheck: func(context.Context, Profile, Qualification) error { return nil }}
	return c, f, db, &now, o, controls
}

func TestControllerDryRunDuplicateAndDisabledReconciliation(t *testing.T) {
	c, f, db, now, o, controls := controllerFixture(t)
	ctx := context.Background()
	controls.Armed = false
	controls.DryRun = true
	seed(t, db, c.Target, o, controls)
	if _, err := c.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(5 * time.Minute)
	o, controls = fresh(o, controls, *now)
	seed(t, db, c.Target, o, controls)
	f.set(o)
	d, err := c.RunOnce(ctx)
	if err != nil || d.Status != "dry_run" {
		t.Fatal(d, err)
	}
	if n, _ := f.counts(); n != 0 {
		t.Fatal("dry run dispatched")
	}
	controls.Version++
	controls.Armed = true
	controls.DryRun = false
	seed(t, db, c.Target, o, controls)
	// A fresh metric is mandatory; simply arming cannot reuse one point to
	// manufacture a sustained-pressure interval.
	*now = now.Add(5 * time.Minute)
	o, controls = fresh(o, controls, *now)
	seed(t, db, c.Target, o, controls)
	f.set(o)
	d, err = c.RunOnce(ctx)
	if err != nil || d.Status != "submitted" {
		t.Fatal(d, err)
	}
	for n := 0; n < 3; n++ {
		if _, err = c.RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := f.counts(); n != 1 {
		t.Fatal("duplicate mutation", n)
	}
	controls.Version++
	controls.Armed = false
	controls.DryRun = true
	seed(t, db, c.Target, o, controls)
	f.mu.Lock()
	f.done = true
	f.mu.Unlock()
	d, err = c.RunOnce(ctx)
	if err != nil || d.Status != "succeeded" {
		t.Fatal(d, err)
	}
	if n, _ := f.counts(); n != 1 {
		t.Fatal("disabled controller replayed")
	}
	var active int
	if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM capacity_intents WHERE status IN('prepared','submitted','ambiguous')`).Scan(&active); err != nil || active != 0 {
		t.Fatal(active, err)
	}
}

func TestControllerSQLFenceInterruptAndMaintenanceRefusal(t *testing.T) {
	c, f, db, now, o, controls := controllerFixture(t)
	ctx := context.Background()
	o.Metrics.SQLCPU = ptr(80.0)
	o.Metrics.SQLAttributedDelay = ptr(true)
	o.Metrics.SQLBottleneck = ptr(true)
	for n := 0; n < 2; n++ {
		*now = now.Add(time.Duration(n) * 5 * time.Minute)
		o, controls = fresh(o, controls, *now)
		seed(t, db, c.Target, o, controls)
		f.set(o)
		if _, err := c.RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	*now = now.Add(5 * time.Minute)
	o, controls = fresh(o, controls, *now)
	seed(t, db, c.Target, o, controls)
	f.set(o)
	interrupted, cancel := context.WithCancel(ctx)
	f.onApply = cancel
	d, err := c.RunOnce(interrupted)
	if err == nil || d.Action != "sql" {
		t.Fatal("expected interrupted journal commit", d, err)
	}
	if n, _ := f.counts(); n != 1 {
		t.Fatal(n)
	}
	var status, operation string
	if err = db.Pool.QueryRow(ctx, `SELECT status,intent->>'operation' FROM capacity_intents`).Scan(&status, &operation); err != nil || status != "prepared" || operation != "" {
		t.Fatal(status, operation, err)
	}
	if g, _, e := maintenance.AcquireMaintenance(ctx, db.Pool, "repair", "fixture-repair"); e == nil {
		g.Close()
		t.Fatal("repair overlapped ambiguous SQL")
	}
	f.mu.Lock()
	f.done = true
	f.onApply = nil
	f.mu.Unlock()
	d, err = c.RunOnce(ctx)
	if err != nil || d.Status != "succeeded" {
		t.Fatal(d, err)
	}
	if n, _ := f.counts(); n != 1 {
		t.Fatal("ambiguous dispatch replayed", n)
	}
	g, fence, err := maintenance.AcquireMaintenance(ctx, db.Pool, "repair", "fixture-repair")
	if err != nil {
		t.Fatal(err)
	}
	if err = g.ReleaseMaintenance(ctx, fence); err != nil {
		t.Fatal(err)
	}
	g.Close()
	var state []byte
	if err = db.Pool.QueryRow(ctx, `SELECT state FROM capacity_policy_state`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	var s Stability
	if err = decode(state, &s); err != nil || s.LastSQLResize != *now {
		t.Fatal(s, err)
	}
}

func TestControllerConcurrentInvocationAndActualLegacyMigrationLock(t *testing.T) {
	c, f, db, now, o, controls := controllerFixture(t)
	ctx := context.Background()
	if _, err := c.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(5 * time.Minute)
	o, controls = fresh(o, controls, *now)
	seed(t, db, c.Target, o, controls)
	f.set(o)
	f.onApply = func() { time.Sleep(50 * time.Millisecond) }
	var wg sync.WaitGroup
	errorsCh := make(chan error, 8)
	for n := 0; n < 8; n++ {
		wg.Go(func() {
			_, err := c.RunOnce(ctx)
			if err != nil && !errors.Is(err, maintenance.ErrBusy) {
				errorsCh <- err
			}
		})
	}
	wg.Wait()
	close(errorsCh)
	for err := range errorsCh {
		t.Fatal(err)
	}
	if n, _ := f.counts(); n != 1 {
		t.Fatal("concurrent duplicate mutations", n)
	}
	f.mu.Lock()
	f.done = true
	f.mu.Unlock()
	if _, err := c.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	legacy, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = legacy.Exec(ctx, `SELECT pg_advisory_lock(1095191378)`); err != nil {
		t.Fatal(err)
	}
	if _, err = c.RunOnce(ctx); !errors.Is(err, maintenance.ErrBusy) {
		t.Fatal("legacy migration was ignored", err)
	}
	_, _ = legacy.Exec(ctx, `SELECT pg_advisory_unlock(1095191378)`)
	legacy.Release()
}

func TestMaintenanceCrashOwnerRecoveryAndRuntimePermissions(t *testing.T) {
	db := capacityDB(t)
	ctx := context.Background()
	g, f, err := maintenance.AcquireMaintenance(ctx, db.Pool, "replay", "fixture-owner")
	if err != nil {
		t.Fatal(err)
	}
	g.Close() // simulate lost process, not a release
	if next, _, e := maintenance.AcquireMaintenance(ctx, db.Pool, "migration", "replacement"); e == nil {
		next.Close()
		t.Fatal("crash owner was replaced")
	}
	g, err = maintenance.Lock(ctx, db.Pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = g.Recover(ctx, f, "unreviewed"); err == nil {
		t.Fatal("missing receipt accepted")
	}
	wrong := f
	wrong.Token++
	if err = g.Recover(ctx, wrong, strings.Repeat("e", 64)); err == nil {
		t.Fatal("wrong fence recovered")
	}
	if err = g.Recover(ctx, f, strings.Repeat("e", 64)); err != nil {
		t.Fatal(err)
	}
	g.Close()
	var receipts int
	if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM platform_change_recoveries`).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatal(receipts, err)
	}
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, `SET ROLE aggro_capacity_controller`); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, `RESET ROLE`)
	for _, sql := range []string{`UPDATE capacity_controls SET armed=true`, `UPDATE platform_change_fence SET kind='',owner='',started_at=NULL`, `INSERT INTO platform_change_recoveries(kind,owner,token,receipt_sha256) VALUES('repair','fake',1,repeat('a',64))`} {
		if _, err = conn.Exec(ctx, sql); err == nil {
			t.Fatal("runtime permission expanded", sql)
		}
	}
	if _, err = conn.Exec(ctx, `SELECT capacity_queue_age('mainnet')`); err != nil {
		t.Fatal("safe queue function unavailable", err)
	}
	if _, err = conn.Exec(ctx, `SELECT * FROM capacity_diagnostics LIMIT 1`); err == nil {
		t.Fatal("controller unexpectedly received console diagnostic role")
	}
}

func TestControllerMissingControlsAndMaintenanceAreRecordedAsUnknown(t *testing.T) {
	c, f, db, now, _, _ := controllerFixture(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `DELETE FROM capacity_signal_evidence; DELETE FROM capacity_controls`); err != nil {
		t.Fatal(err)
	}
	d, err := c.RunOnce(ctx)
	if err != nil || d.Action != "hold" || len(d.EvidenceGaps) == 0 {
		t.Fatal(d, err)
	}
	if n, _ := f.counts(); n != 0 {
		t.Fatal(n)
	}
	g, fence, err := maintenance.AcquireMaintenance(ctx, db.Pool, "migration", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	g.Close()
	*now = now.Add(5 * time.Minute)
	d, err = c.RunOnce(ctx)
	if err != nil || d.Reason != "maintenance_active" {
		t.Fatal(d, err)
	}
	_, seen := f.counts()
	if seen != 1 {
		t.Fatal("maintenance called platform", seen)
	}
	g, err = maintenance.Lock(ctx, db.Pool)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if err = g.Recover(ctx, fence, strings.Repeat("f", 64)); err != nil {
		t.Fatal(err)
	}
}

func TestControllerSettingsConflictAndMissingBudgetNeverDispatch(t *testing.T) {
	for _, mode := range []string{"controls-conflict", "missing-budget", "platform-settings-conflict"} {
		t.Run(mode, func(t *testing.T) {
			c, f, db, now, o, controls := controllerFixture(t)
			ctx := context.Background()
			if _, err := c.RunOnce(ctx); err != nil {
				t.Fatal(err)
			}
			*now = now.Add(5 * time.Minute)
			o, controls = fresh(o, controls, *now)
			seed(t, db, c.Target, o, controls)
			f.set(o)
			switch mode {
			case "controls-conflict":
				f.onObserve = func() {
					_, err := db.Pool.Exec(ctx, `UPDATE capacity_controls SET version=version+1`)
					if err != nil {
						t.Error(err)
					}
				}
			case "missing-budget":
				c.BudgetCheck = nil
			case "platform-settings-conflict":
				f.applyErr = ErrConflict
			}
			d, err := c.RunOnce(ctx)
			if mode == "controls-conflict" {
				if !errors.Is(err, ErrConflict) {
					t.Fatal(d, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			applies, _ := f.counts()
			want := 0
			if mode == "platform-settings-conflict" {
				want = 1
				if d.Status != "failed" {
					t.Fatal(d)
				}
			}
			if applies != want {
				t.Fatal(mode, applies)
			}
			var active int
			if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM capacity_intents WHERE status IN('prepared','submitted','ambiguous')`).Scan(&active); err != nil || active != 0 {
				t.Fatal(active, err)
			}
			if mode == "missing-budget" && d.Reason != "connection_budget_unqualified" {
				t.Fatal(d)
			}
		})
	}
}

func TestOwnerResolutionOfUnknownDispatchIsAuditedAndRuntimeDenied(t *testing.T) {
	c, f, db, now, o, controls := controllerFixture(t)
	ctx := context.Background()
	o.Metrics.SQLCPU = ptr(80.0)
	o.Metrics.SQLAttributedDelay = ptr(true)
	o.Metrics.SQLBottleneck = ptr(true)
	for minutes := 0; minutes <= 10; minutes += 5 {
		*now = time.Date(2026, 10, 24, 10, minutes, 0, 0, time.UTC)
		o, controls = fresh(o, controls, *now)
		seed(t, db, c.Target, o, controls)
		f.set(o)
		if minutes == 10 {
			f.applyErr = errors.New("response lost")
		}
		if _, err := c.RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var id, operation string
	if err := db.Pool.QueryRow(ctx, `SELECT intent_id,intent->>'operation' FROM capacity_intents`).Scan(&id, &operation); err != nil {
		t.Fatal(err)
	}
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(ctx, `SET ROLE aggro_capacity_controller`); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.Exec(ctx, `SELECT capacity_resolve_intent($1,$2,$3,$4)`, id, c.Target.Fingerprint(), operation, strings.Repeat("f", 64)); err == nil {
		t.Fatal("runtime forged owner receipt")
	}
	_, _ = conn.Exec(ctx, `RESET ROLE`)
	conn.Release()
	if _, err = db.Pool.Exec(ctx, `SELECT capacity_resolve_intent($1,$2,$3,$4)`, id, c.Target.Fingerprint(), "wrong-operation", strings.Repeat("f", 64)); err == nil {
		t.Fatal("wrong operation cleared intent")
	}
	if _, err = db.Pool.Exec(ctx, `SELECT capacity_resolve_intent($1,$2,$3,$4)`, id, c.Target.Fingerprint(), operation, strings.Repeat("f", 64)); err != nil {
		t.Fatal(err)
	}
	var status, kind string
	var receipts int
	if err = db.Pool.QueryRow(ctx, `SELECT status FROM capacity_intents`).Scan(&status); err != nil || status != "cancelled" {
		t.Fatal(status, err)
	}
	if err = db.Pool.QueryRow(ctx, `SELECT kind FROM platform_change_fence`).Scan(&kind); err != nil || kind != "" {
		t.Fatal(kind, err)
	}
	if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM capacity_operation_recoveries`).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatal(receipts, err)
	}
}

func TestControllerUnresolvedIntentBlocksNewSourceRevisionAndMaintenance(t *testing.T) {
	c, f, db, now, o, controls := controllerFixture(t)
	ctx := context.Background()
	if _, err := c.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(5 * time.Minute)
	o, controls = fresh(o, controls, *now)
	seed(t, db, c.Target, o, controls)
	f.set(o)
	d, err := c.RunOnce(ctx)
	if err != nil || d.Status != "submitted" {
		t.Fatal(d, err)
	}
	oldHash := c.Target.Fingerprint()
	c.Target.SourceRevision = strings.Repeat("b", 40)
	newHash := c.Target.Fingerprint()
	o.TargetFingerprint = newHash
	controls.TargetHash = newHash
	for n := range controls.Qualifications {
		controls.Qualifications[n].TargetFingerprint = newHash
		controls.Qualifications[n].SourceRevision = c.Target.SourceRevision
	}
	seed(t, db, c.Target, o, controls)
	f.set(o)
	_, observesBefore := f.counts()
	d, err = c.RunOnce(ctx)
	if err != nil || d.Reason != "unresolved_other_target_intent" || d.Action != "hold" {
		t.Fatal(d, err)
	}
	if applies, observes := f.counts(); applies != 1 || observes != observesBefore {
		t.Fatal("new source revision bypassed unresolved intent", applies, observes)
	}
	_, err = db.Pool.Exec(ctx, `INSERT INTO capacity_intents(intent_id,decision_id,target_hash,status,intent) SELECT repeat('c',32),$1,$2,'prepared',intent FROM capacity_intents WHERE target_hash=$3`, d.ID, newHash, oldHash)
	if err == nil || !strings.Contains(err.Error(), "capacity_one_active_intent") {
		t.Fatal("database accepted another target's active intent", err)
	}
	g, _, err := maintenance.AcquireMaintenance(ctx, db.Pool, "repair", "fixture-new-source")
	if g != nil {
		g.Close()
	}
	if !errors.Is(err, maintenance.ErrBusy) {
		t.Fatal("maintenance bypassed unresolved worker intent", err)
	}
}

func TestControllerRechecksEvidenceAfterBudgetReadLatency(t *testing.T) {
	for _, mode := range []string{"observation-stale", "cost-expired", "qualification-expired"} {
		t.Run(mode, func(t *testing.T) {
			c, f, db, now, o, controls := controllerFixture(t)
			ctx := context.Background()
			if _, err := c.RunOnce(ctx); err != nil {
				t.Fatal(err)
			}
			*now = now.Add(5 * time.Minute)
			o, controls = fresh(o, controls, *now)
			latency := 2 * time.Second
			wantReason := ""
			switch mode {
			case "observation-stale":
				latency = 10*time.Minute + time.Nanosecond
				wantReason = "target_or_settings_evidence"
			case "cost-expired":
				controls.Cost.At = now.Add(-48*time.Hour + time.Second)
				wantReason = "cost_missing_stale_or_incomplete"
			case "qualification-expired":
				for n := range controls.Qualifications {
					controls.Qualifications[n].ExpiresAt = now.Add(time.Second)
				}
				wantReason = "profile_unqualified"
			}
			seed(t, db, c.Target, o, controls)
			f.set(o)
			reads := 0
			c.BudgetCheck = func(context.Context, Profile, Qualification) error {
				reads++
				*now = now.Add(latency)
				return nil
			}
			d, err := c.RunOnce(ctx)
			if err != nil || reads != 1 || d.Action != "hold" || d.Reason != wantReason {
				t.Fatal(d, reads, err)
			}
			if applies, _ := f.counts(); applies != 0 {
				t.Fatal("stale evidence dispatched", applies)
			}
			var intents int
			if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM capacity_intents`).Scan(&intents); err != nil || intents != 0 {
				t.Fatal("stale evidence committed intent", intents, err)
			}
		})
	}
}
