package indexer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestWorkerArchiveOutageRecordsSafeMetricAndRetries(t *testing.T) {
	e := integrationEngine(t)
	e.ProcessID = "archive-retry-fixture"
	state := &WorkerStatus{archiveEnabled: true}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var calls atomic.Int32
	e.ArchiveMaintenance = func(context.Context) error {
		if calls.Add(1) == 1 {
			return errors.New("object failure with private-token and private-url")
		}
		return nil
	}
	done := make(chan error, 1)
	started := time.Now()
	go func() { done <- maintainWorkerArchive(ctx, e, state) }()
	for !state.archiveHealthy.Load() {
		if !pause(ctx, 10*time.Millisecond) {
			t.Fatal("archive did not retry")
		}
	}
	if calls.Load() != 2 || time.Since(started) < time.Second {
		t.Fatalf("retry was unbounded/immediate calls=%d elapsed=%s", calls.Load(), time.Since(started))
	}
	var raw string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT metrics::text FROM worker_processes WHERE process_id=$1`, e.ProcessID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "private-") || !strings.Contains(raw, `"failures": 1`) {
		t.Fatalf("unsafe or missing failure metric: %s", raw)
	}
	if m := state.archiveMetrics(); !m.Healthy || m.Failures != 1 || m.LastSuccess == nil {
		t.Fatalf("bad recovery metric: %+v", m)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestWorkerArchiveSQLFailureStopsWithSafeError(t *testing.T) {
	e := &Engine{ArchiveMaintenance: func(context.Context) error { return &pgconn.PgError{Code: "42501", Message: "private-secret"} }}
	err := maintainWorkerArchive(context.Background(), e, &WorkerStatus{archiveEnabled: true})
	if err == nil || strings.Contains(err.Error(), "private-secret") || !strings.Contains(err.Error(), "SQL persistence") {
		t.Fatal(err)
	}
}

func TestWorkerArchiveRetryableSQLStates(t *testing.T) {
	for code, want := range map[string]bool{"40P01": true, "40001": true, "55P03": true, "57014": true, "57P01": true, "08006": true, "08P01": false, "53300": true, "42501": false, "23505": false, "28000": false} {
		if retryableArchiveSQL(code) != want {
			t.Fatal(code, want)
		}
	}
}

func TestWorkerArchiveDeadlockVictimRetriesWithoutStopping(t *testing.T) {
	e := integrationEngine(t)
	e.ProcessID = "archive-deadlock-fixture"
	state := &WorkerStatus{archiveEnabled: true}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var calls atomic.Int32
	e.ArchiveMaintenance = func(context.Context) error {
		if calls.Add(1) == 1 {
			return fmt.Errorf("archive selection: %w", &pgconn.PgError{Code: "40P01", Message: "deadlock detected"})
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- maintainWorkerArchive(ctx, e, state) }()
	for !state.archiveHealthy.Load() {
		select {
		case err := <-done:
			t.Fatal("deadlock victim stopped archive maintenance", err)
		default:
		}
		if !pause(ctx, 10*time.Millisecond) {
			t.Fatal("archive did not retry the deadlock victim")
		}
	}
	if m := state.archiveMetrics(); calls.Load() != 2 || m.Failures != 1 {
		t.Fatalf("deadlock retry not recorded: calls=%d %+v", calls.Load(), m)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestWorkerFatalSQLWalksJoinedErrors(t *testing.T) {
	retry := &pgconn.PgError{Code: "40P01"}
	fatal := &pgconn.PgError{Code: "42501"}
	for name, c := range map[string]struct {
		err  error
		want bool
	}{
		"nil": {nil, false}, "timeout": {context.DeadlineExceeded, false}, "retryable": {fmt.Errorf("x: %w", retry), false},
		"fatal": {fmt.Errorf("x: %w", fatal), true}, "joined fatal second": {errors.Join(retry, fatal), true}, "joined retryable": {errors.Join(retry, context.DeadlineExceeded), false},
	} {
		if fatalSQL(c.err) != c.want {
			t.Fatal(name)
		}
	}
}

// failMetricWrites makes every worker_processes write for processID raise the
// given SQLSTATE, as a database that is slow, down or misconfigured would.
func failMetricWrites(t *testing.T, e *Engine, processID, sqlstate string) {
	t.Helper()
	ctx := context.Background()
	for _, q := range []string{
		fmt.Sprintf(`CREATE OR REPLACE FUNCTION fail_metric_write_279() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture' USING ERRCODE='%s'; END $$`, sqlstate),
		fmt.Sprintf(`CREATE TRIGGER fail_metric_write_279 BEFORE INSERT OR UPDATE ON worker_processes FOR EACH ROW WHEN (NEW.process_id='%s') EXECUTE FUNCTION fail_metric_write_279()`, processID),
	} {
		if _, err := e.DB.Pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = e.DB.Pool.Exec(context.Background(), `DROP TRIGGER IF EXISTS fail_metric_write_279 ON worker_processes`)
		_, _ = e.DB.Pool.Exec(context.Background(), `DROP FUNCTION IF EXISTS fail_metric_write_279()`)
	})
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A transient error recording the archive failure metric (statement timeout)
// must log and keep retrying the archive; it must not stop the broker (#279).
func TestWorkerArchiveTransientMetricWriteFailureKeepsRetrying(t *testing.T) {
	e := integrationEngine(t)
	e.ProcessID = "archive-record-transient-fixture"
	failMetricWrites(t, e, e.ProcessID, "57014")
	logs := &syncBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	var calls atomic.Int32
	e.ArchiveMaintenance = func(context.Context) error {
		if calls.Add(1) <= 2 {
			return errors.New("object outage")
		}
		return nil
	}
	state := &WorkerStatus{archiveEnabled: true}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- maintainWorkerArchive(ctx, e, state) }()
	for !state.archiveHealthy.Load() {
		select {
		case err := <-done:
			t.Fatal("transient metric write failure stopped archive maintenance: ", err)
		default:
		}
		if !pause(ctx, 10*time.Millisecond) {
			t.Fatal("archive did not keep retrying")
		}
	}
	if calls.Load() != 3 || !strings.Contains(logs.String(), "archive-maintenance-record-failed") {
		t.Fatalf("calls=%d logs=%s", calls.Load(), logs.String())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A non-retryable SQL error on the failure metric write is a broken
// persistence boundary and still stops the worker.
func TestWorkerArchiveFatalMetricWriteFailureStops(t *testing.T) {
	e := integrationEngine(t)
	e.ProcessID = "archive-record-fatal-fixture"
	failMetricWrites(t, e, e.ProcessID, "42501")
	e.ArchiveMaintenance = func(context.Context) error { return errors.New("object outage") }
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := maintainWorkerArchive(ctx, e, &WorkerStatus{archiveEnabled: true})
	if err == nil || !strings.Contains(err.Error(), "could not be recorded") {
		t.Fatal(err)
	}
}
