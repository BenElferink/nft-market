package admin

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func observerOwner(n int) string { return fmt.Sprintf("%064x", n) }
func observerLeaseForTest(t *testing.T, db *store.DB, owner string) sqlObserverLease {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	lease, held, err := acquireSQLObserver(ctx, db, owner)
	if err != nil || !held {
		t.Fatalf("lease unavailable: held=%v err=%v", held, err)
	}
	return lease
}
func observerFixtureSample(calls *atomic.Int32) sqlSampleFunc {
	return func(context.Context, *store.DB, string) sqlObservation {
		calls.Add(1)
		return sqlObservation{source: "fixture", status: "ok", data: map[string]any{"ready": 1}}
	}
}

func TestSQLObserverConcurrentWorkersAndRestartPreserveDueTimes(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO worker_processes(process_id,network,observed_at,metrics)
 VALUES('worker-a','mainnet',clock_timestamp(),'{}'),('worker-b','mainnet',clock_timestamp(),'{}')`); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var workers sync.WaitGroup
	start := make(chan struct{})
	failures := make(chan error, 16)
	for i := 1; i <= 16; i++ {
		collector := diagnosticRoleDB(t, db, "aggro_console_collector")
		workers.Add(1)
		go func(owner string) {
			defer workers.Done()
			<-start
			failures <- runSQLObserverPass(ctx, collector, owner, observerFixtureSample(&calls))
		}(observerOwner(i))
	}
	close(start)
	workers.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 3 {
		t.Fatalf("overlapping workers performed %d source reads; want3", calls.Load())
	}
	var snapshots, processes int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.snapshots`).Scan(&snapshots); err != nil || snapshots != 3 {
		t.Fatal("missing coordinated samples", snapshots, err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM worker_processes`).Scan(&processes); err != nil || processes != 2 {
		t.Fatal("process snapshots were consolidated", processes, err)
	}
	var before sqlObserverLease
	if err := db.Pool.QueryRow(ctx, `SELECT fence,pipeline_due,database_due,activity_due,history_due,cleanup_due FROM console_observe.sql_observer`).Scan(&before.fence, &before.due[0], &before.due[1], &before.due[2], &before.due[3], &before.due[4]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE console_observe.sql_observer SET lease_until=clock_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	next := observerLeaseForTest(t, collector, observerOwner(99))
	if next.fence <= before.fence {
		t.Fatal("takeover reused fence")
	}
	for i, at := range before.due {
		if !next.due[i].Equal(at) {
			t.Fatal("takeover reset durable deadline", i)
		}
	}
	if err := runSQLObserverPass(ctx, collector, observerOwner(99), observerFixtureSample(&calls)); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatal("cold restart replayed completed samples", calls.Load())
	}
}

func TestSQLObserverStalePublicationAndExpiredTransactionRollBack(t *testing.T) {
	db := adminIntegrationDB(t)
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	old := observerLeaseForTest(t, collector, observerOwner(1))
	if _, err := db.Pool.Exec(ctx, `UPDATE console_observe.sql_observer SET lease_until=clock_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	current := observerLeaseForTest(t, collector, observerOwner(2))
	called := false
	err := publishSQLObserverTask(ctx, collector, old, 0, func(c context.Context, tx pgx.Tx) (time.Duration, error) {
		called = true
		return 0, saveObservationTo(c, tx, "pipeline", "late", "ok", "", map[string]any{"late": true})
	})
	if !errors.Is(err, errSQLObserverLeaseLost) || called {
		t.Fatal("old owner entered publication", called, err)
	}
	if err = publishSQLObserverTask(ctx, collector, current, 0, func(c context.Context, tx pgx.Tx) (time.Duration, error) {
		return 0, saveObservationTo(c, tx, "pipeline", "current", "ok", "", map[string]any{"ready": 1})
	}); err != nil {
		t.Fatal(err)
	}
	var due time.Time
	if err = db.Pool.QueryRow(ctx, `SELECT pipeline_due FROM console_observe.sql_observer`).Scan(&due); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, `UPDATE console_observe.sql_observer SET lease_until=clock_timestamp()+interval '100 milliseconds'`); err != nil {
		t.Fatal(err)
	}
	err = publishSQLObserverTask(ctx, collector, current, 0, func(c context.Context, tx pgx.Tx) (time.Duration, error) {
		if err := saveObservationTo(c, tx, "pipeline", "expired", "ok", "", map[string]any{"late": true}); err != nil {
			return 0, err
		}
		_, err := tx.Exec(c, `SELECT pg_sleep(0.15)`)
		return 0, err
	})
	if !errors.Is(err, errSQLObserverLeaseLost) {
		t.Fatal("expired write was allowed", err)
	}
	var source string
	var unchanged time.Time
	if err = db.Pool.QueryRow(ctx, `SELECT source FROM console_observe.snapshots WHERE section='pipeline'`).Scan(&source); err != nil || source != "current" {
		t.Fatal("expired transaction changed snapshot", source, err)
	}
	if err = db.Pool.QueryRow(ctx, `SELECT pipeline_due FROM console_observe.sql_observer`).Scan(&unchanged); err != nil || !unchanged.Equal(due) {
		t.Fatal("expired write advanced deadline", unchanged, due, err)
	}
	newer := observerLeaseForTest(t, collector, observerOwner(2))
	if newer.fence <= current.fence {
		t.Fatal("same identity reacquired expired lease without new fence")
	}
}

func TestSQLObserverCancellationAndFailedSourceKeepLastGoodClock(t *testing.T) {
	db := adminIntegrationDB(t)
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var calls atomic.Int32
	if err := runSQLObserverPass(ctx, collector, observerOwner(1), observerFixtureSample(&calls)); err != nil {
		t.Fatal(err)
	}
	first, err := ReadObservation(ctx, db, "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, `UPDATE console_observe.sql_observer SET pipeline_due=clock_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	failed := func(context.Context, *store.DB, string) sqlObservation {
		return sqlObservation{source: "postgresql", status: "unavailable", reason: "Source unavailable"}
	}
	if err = runSQLObserverPass(ctx, collector, observerOwner(1), failed); err != nil {
		t.Fatal(err)
	}
	last, err := ReadObservation(ctx, db, "pipeline")
	if err != nil || last.Status != "partial" || !last.SampledAt.Equal(first.SampledAt) || !last.LastSuccessAt.Equal(*first.LastSuccessAt) || string(last.Data) != string(first.Data) {
		t.Fatal("failure refreshed or erased last-good evidence", last, err)
	}
	if _, err = db.Pool.Exec(ctx, `UPDATE console_observe.sql_observer SET pipeline_due=clock_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	readCtx, stop := context.WithCancel(ctx)
	canceledSample := func(context.Context, *store.DB, string) sqlObservation {
		stop()
		return sqlObservation{source: "canceled", status: "ok", data: map[string]any{"late": true}}
	}
	if err = runSQLObserverPass(readCtx, collector, observerOwner(1), canceledSample); !errors.Is(err, context.Canceled) {
		t.Fatal("read cancellation ignored", err)
	}
	after, _ := ReadObservation(ctx, db, "pipeline")
	if string(after.Data) != string(first.Data) || !after.SampledAt.Equal(first.SampledAt) {
		t.Fatal("canceled sample published")
	}

	lease := observerLeaseForTest(t, collector, observerOwner(1))
	writeCtx, stopWrite := context.WithCancel(ctx)
	err = publishSQLObserverTask(writeCtx, collector, lease, 0, func(c context.Context, tx pgx.Tx) (time.Duration, error) {
		err := saveObservationTo(c, tx, "pipeline", "canceled-write", "ok", "", map[string]any{"late": true})
		stopWrite()
		return 0, err
	})
	if err == nil {
		t.Fatal("canceled publication committed")
	}
	after, err = ReadObservation(ctx, db, "pipeline")
	if err != nil || string(after.Data) != string(first.Data) || !after.SampledAt.Equal(first.SampledAt) {
		t.Fatal("canceled write changed evidence", err)
	}
}

func TestSQLObserverCleanupBatchesResumeAndPreserveValidHistory(t *testing.T) {
	db := adminIntegrationDB(t)
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var calls atomic.Int32
	if err := runSQLObserverPass(ctx, collector, observerOwner(1), observerFixtureSample(&calls)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO console_observe.history(section,sampled_at,data)
 SELECT 'kubernetes',date_trunc('minute',now())-interval '10078 minutes'+g*interval '1 minute','{"keep":true}'::jsonb FROM generate_series(0,10083)g;
 INSERT INTO console_observe.history(section,sampled_at,data)
 SELECT 'backups',date_trunc('minute',now())-g*interval '1 minute','{"sentinel":true}'::jsonb FROM generate_series(0,9)g;
 INSERT INTO console_observe.history(section,sampled_at,data)
 SELECT 'exporter',date_trunc('minute',now())-interval '8 days'-g*interval '1 minute','{}'::jsonb FROM generate_series(0,1799)g;
 INSERT INTO console_observe.history(section,sampled_at,data)
 SELECT 'exporter',date_trunc('minute',now())+interval '1 day'+g*interval '1 minute','{}'::jsonb FROM generate_series(0,699)g;`); err != nil {
		t.Fatal(err)
	}
	var totalDeleted int64
	passes := 0
	for {
		if passes >= 8 {
			t.Fatal("bounded cleanup did not drain backlog")
		}
		var before, after int64
		if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.history`).Scan(&before); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, `UPDATE console_observe.sql_observer SET cleanup_due=clock_timestamp()-interval '1 second'`); err != nil {
			t.Fatal(err)
		}
		if passes == 2 {
			if _, err := db.Pool.Exec(ctx, `UPDATE console_observe.sql_observer SET pipeline_due=clock_timestamp()-interval '1 second',activity_due=clock_timestamp()-interval '1 second'`); err != nil {
				t.Fatal(err)
			}
		}
		if err := runSQLObserverPass(ctx, collector, observerOwner(1), observerFixtureSample(&calls)); err != nil {
			t.Fatal(err)
		}
		if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.history`).Scan(&after); err != nil {
			t.Fatal(err)
		}
		deleted := before - after
		if deleted < 0 || deleted > historyCleanupBatch {
			t.Fatalf("cleanup bound violated: %d", deleted)
		}
		totalDeleted += deleted
		var delay float64
		if err := db.Pool.QueryRow(ctx, `SELECT extract(epoch FROM cleanup_due-clock_timestamp()) FROM console_observe.sql_observer`).Scan(&delay); err != nil {
			t.Fatal(err)
		}
		passes++
		if deleted < historyCleanupBatch {
			if delay < 3590 {
				t.Fatal("drained cleanup did not return to hourly cadence", delay)
			}
			break
		}
		if delay < 0 || delay > 5 {
			t.Fatal("full batch lost bounded catch-up deadline", delay)
		}
	}
	if totalDeleted != 2504 || passes != 6 {
		t.Fatalf("unexpected cleanup: %d rows/%d passes", totalDeleted, passes)
	}
	if calls.Load() != 5 {
		t.Fatal("cleanup starved due samples or duplicated idle work", calls.Load())
	}
	var keep, backups, bad int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.history WHERE section='kubernetes' AND data='{"keep":true}'`).Scan(&keep); err != nil || keep != 10080 {
		t.Fatal("valid newest samples lost", keep, err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.history WHERE section='backups' AND data='{"sentinel":true}'`).Scan(&backups); err != nil || backups != 10 {
		t.Fatal("valid other section lost", backups, err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.history WHERE sampled_at<now()-interval '7 days' OR sampled_at>now()+interval '5 minutes'`).Scan(&bad); err != nil || bad != 0 {
		t.Fatal("expired/future backlog remains", bad, err)
	}
	var old int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.history WHERE section='kubernetes' AND sampled_at<date_trunc('minute',now())-interval '10074 minutes'`).Scan(&old); err != nil || old != 0 {
		t.Fatal("over-cap cleanup removed newest rather than oldest", old, err)
	}
}

func TestSQLObserverExpiredCleanupRollsBack(t *testing.T) {
	db := adminIntegrationDB(t)
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	lease := observerLeaseForTest(t, collector, observerOwner(1))
	if _, err := db.Pool.Exec(ctx, `INSERT INTO console_observe.history(section,sampled_at,data)
 SELECT 'exporter',date_trunc('minute',now())-interval '8 days'-g*interval '1 minute','{}'::jsonb FROM generate_series(0,599)g;
 UPDATE console_observe.sql_observer SET lease_until=clock_timestamp()+interval '100 milliseconds'`); err != nil {
		t.Fatal(err)
	}
	var removed int64
	err := publishSQLObserverTask(ctx, collector, lease, 4, func(c context.Context, tx pgx.Tx) (time.Duration, error) {
		var err error
		removed, err = cleanupHistory(c, tx)
		if err != nil {
			return 0, err
		}
		_, err = tx.Exec(c, `SELECT pg_sleep(0.15)`)
		return 0, err
	})
	if !errors.Is(err, errSQLObserverLeaseLost) || removed != 500 {
		t.Fatal("late cleanup not exercised/rejected", removed, err)
	}
	var count int
	if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.history`).Scan(&count); err != nil || count != 600 {
		t.Fatal("late cleanup deleted history", count, err)
	}
	next := observerLeaseForTest(t, collector, observerOwner(2))
	err = publishSQLObserverTask(ctx, collector, next, 4, func(c context.Context, tx pgx.Tx) (time.Duration, error) {
		_, err := cleanupHistory(c, tx)
		return 0, err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.history`).Scan(&count); err != nil || count != 100 {
		t.Fatal("replacement cleanup did not resume", count, err)
	}
}

func TestSQLObserverLateRoleGrantAndWebIsolation(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := db.Pool.Exec(ctx, `DROP OWNED BY aggro_console_collector;DROP ROLE aggro_console_collector;
 CREATE ROLE aggro_console_collector NOSUPERUSER NOCREATEDB NOCREATEROLE;
 SELECT console_observe.reconcile_grants()`); err != nil {
		t.Fatal(err)
	}
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	observerLeaseForTest(t, collector, observerOwner(1))
	for _, query := range []string{`SELECT * FROM console_auth.sessions`, `UPDATE public.indexer_jobs SET attempts=0`, `DELETE FROM console_observe.sql_observer`, `SELECT console_observe.reconcile_grants()`} {
		diagnosticDenied(t, collector, query)
	}
	web := diagnosticRoleDB(t, db, "aggro_console_web")
	for _, query := range []string{`SELECT * FROM console_observe.sql_observer`, `UPDATE console_observe.sql_observer SET fence=fence+1`, `INSERT INTO console_observe.sql_observer(owner,fence,lease_until) VALUES(repeat('a',64),1,clock_timestamp())`} {
		diagnosticDenied(t, web, query)
	}
}

func TestSQLObserverCoordinationFailureHoldsWithoutStoppingCollector(t *testing.T) {
	db := adminIntegrationDB(t)
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE console_observe.sql_observer RENAME TO held_sql_observer`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- RunSQLCollector(ctx, collector) }()
	select {
	case err := <-done:
		t.Fatal("coordination error stopped worker observer", err)
	case <-time.After(150 * time.Millisecond):
	}
	var count int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.snapshots`).Scan(&count); err != nil || count != 0 {
		t.Fatal("coordination failure published evidence", count, err)
	}
	if _, err := db.Pool.Exec(ctx, `ALTER TABLE console_observe.held_sql_observer RENAME TO sql_observer`); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(7 * time.Second)
	for {
		if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.snapshots WHERE section IN('pipeline','database','databaseActivity')`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("observer did not retry after coordination returned", count)
		}
		time.Sleep(25 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("observer cancellation did not drain")
	}
}

func TestSQLObserverLegacyAndManagedProfilesShareOwnership(t *testing.T) {
	db := adminIntegrationDB(t)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := db.Pool.Exec(ctx, `CREATE TABLE console_observe.test_publications(section text NOT NULL);
 GRANT INSERT ON console_observe.test_publications TO aggro_console_collector;
 CREATE FUNCTION console_observe.test_record_publication() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 INSERT INTO console_observe.test_publications(section) VALUES(NEW.section);RETURN NEW;END $$;
 CREATE TRIGGER test_publication AFTER INSERT OR UPDATE ON console_observe.snapshots FOR EACH ROW EXECUTE FUNCTION console_observe.test_record_publication()`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	legacy := diagnosticRoleDB(t, db, "aggro_console_collector")
	managed := diagnosticRoleDB(t, db, "aggro_console_collector")
	go func() { done <- RunCollector(ctx, legacy) }()
	go func() { done <- RunSQLCollector(ctx, managed) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var count int
		if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.snapshots WHERE section IN('pipeline','database','databaseActivity')`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("mixed-profile source observations unavailable", count)
		}
		time.Sleep(25 * time.Millisecond)
	}
	cancel()
	for range 2 {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("mixed-profile cancellation did not drain")
		}
	}
	var duplicate int
	if err := db.Pool.QueryRow(t.Context(), `SELECT count(*) FROM(SELECT section,count(*) FROM console_observe.test_publications WHERE section IN('pipeline','database','databaseActivity') GROUP BY section HAVING count(*)<>1)s`).Scan(&duplicate); err != nil || duplicate != 0 {
		t.Fatal("profiles duplicated shared SQL publications", duplicate, err)
	}
}

func TestSQLObserverTaskFailureDoesNotStarveOtherWork(t *testing.T) {
	for _, failure := range []string{"source-payload", "history-payload"} {
		t.Run(failure, func(t *testing.T) {
			db := adminIntegrationDB(t)
			collector := diagnosticRoleDB(t, db, "aggro_console_collector")
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			if _, err := db.Pool.Exec(ctx, `INSERT INTO console_observe.history(section,sampled_at,data)
   SELECT 'exporter',date_trunc('minute',now())-interval '8 days'-g*interval '1 minute','{}'::jsonb FROM generate_series(0,649)g`); err != nil {
				t.Fatal(err)
			}
			if failure == "history-payload" {
				if _, err := db.Pool.Exec(ctx, `INSERT INTO console_observe.snapshots(section,source,status,sampled_at,last_success_at,interval_seconds,data)
    VALUES('kubernetes','fixture','ok',clock_timestamp(),clock_timestamp(),30,'[]')`); err != nil {
					t.Fatal(err)
				}
			}
			sample := func(_ context.Context, _ *store.DB, section string) sqlObservation {
				value := sqlObservation{source: "fixture", status: "ok", data: map[string]any{"ready": 1}}
				if failure == "source-payload" && section == "pipeline" {
					value.data = make(chan struct{})
				}
				return value
			}
			if err := runSQLObserverPass(ctx, collector, observerOwner(1), sample); err == nil {
				t.Fatal("bad task did not report its failure")
			}
			var peers, expired int
			if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.snapshots WHERE section IN('database','databaseActivity')`).Scan(&peers); err != nil || peers != 2 {
				t.Fatal("failed task starved independent samples", peers, err)
			}
			if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.history WHERE sampled_at<now()-interval '7 days'`).Scan(&expired); err != nil || expired != 150 {
				t.Fatal("failed task starved cleanup", expired, err)
			}
		})
	}
}
