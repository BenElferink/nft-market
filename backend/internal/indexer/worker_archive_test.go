package indexer

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
