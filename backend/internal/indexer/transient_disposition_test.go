package indexer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestTransientDispositionErrorClassifier(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"deadline", fmt.Errorf("wrap: %w", context.DeadlineExceeded), true},
		{"canceled", context.Canceled, false},
		{"lock timeout", &pgconn.PgError{Code: "55P03"}, true},
		{"statement timeout", &pgconn.PgError{Code: "57014"}, true},
		{"connection exception", &pgconn.PgError{Code: "08006"}, true},
		{"admin shutdown", &pgconn.PgError{Code: "57P01"}, true},
		{"too many connections", &pgconn.PgError{Code: "53300"}, true},
		{"conn closed", pgconn.ErrConnClosed, true},
		{"eof", fmt.Errorf("read: %w", io.ErrUnexpectedEOF), true},
		{"net error", &net.OpError{Op: "read", Err: errors.New("reset")}, true},
		{"constraint", &pgconn.PgError{Code: "23514"}, false},
		{"syntax", &pgconn.PgError{Code: "42601"}, false},
		{"no rows", pgx.ErrNoRows, false},
		{"lost claim", queue.ErrLostClaim, false},
		{"plain", errors.New("programming error"), false},
	} {
		if got := transientDispositionError(test.err); got != test.want {
			t.Errorf("%s: got %v want %v", test.name, got, test.want)
		}
	}
	if !store.IsLockTimeout(&pgconn.PgError{Code: "55P03"}) {
		t.Fatal("store lock timeout predicate drifted")
	}
}

type dispositionHarness struct {
	e       *Engine
	id      string
	calls   atomic.Int32
	locked  chan struct{}
	release func()
	done    chan error
	reclaim chan struct{}
}

// startDispositionWorker runs the worker over one job whose first Process
// attempt returns processErr while another transaction holds the job row, so the
// following disposition write blocks until its timeout. Later attempts signal
// reclaim.
func startDispositionWorker(t *testing.T, key string, processErr error) *dispositionHarness {
	t.Helper()
	e := integrationEngine(t)
	ctx := context.Background()
	const name = "market-indexer-item"
	if _, err := queue.Enqueue(ctx, e.DB.Pool, name, Work{Kind: "noop"}, key, 0); err != nil {
		t.Fatal(err)
	}
	h := &dispositionHarness{e: e, locked: make(chan struct{}), reclaim: make(chan struct{}), done: make(chan error, 1)}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT id::text FROM indexer_jobs WHERE idempotency_key=$1`, key).Scan(&h.id); err != nil {
		t.Fatal(err)
	}
	e.dispositionTimeoutOverride = 300 * time.Millisecond
	e.processOverride = func(_ context.Context, j *queue.Job) error {
		if j.ID != h.id {
			return nil
		}
		if h.calls.Add(1) > 1 {
			select {
			case <-h.reclaim:
			default:
				close(h.reclaim)
			}
			return nil
		}
		tx, err := e.DB.Pool.Begin(ctx)
		if err != nil {
			t.Error(err)
			return processErr
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM indexer_jobs WHERE id=$1::uuid FOR UPDATE`, h.id); err != nil {
			t.Error(err)
		}
		h.release = func() { tx.Rollback(ctx) }
		close(h.locked)
		return processErr
	}
	workerCtx, stop := context.WithCancel(ctx)
	go func() { h.done <- e.worker(workerCtx, name) }()
	t.Cleanup(func() {
		stop()
		if h.release != nil {
			h.release()
		}
		select {
		case <-h.done:
		case <-time.After(5 * time.Second):
		}
	})
	return h
}

// expectContinues proves the worker survives the failed disposition and that
// the job is reclaimed once its claim lapses.
func (h *dispositionHarness) expectContinues(t *testing.T) {
	t.Helper()
	select {
	case <-h.locked:
	case err := <-h.done:
		t.Fatalf("worker returned before disposition: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("process hook never ran")
	}
	select {
	case err := <-h.done:
		t.Fatalf("worker stopped on transient disposition failure: %v", err)
	case <-time.After(1200 * time.Millisecond): // several disposition timeouts
	}
	h.release()
	if _, err := h.e.DB.Pool.Exec(context.Background(), `UPDATE indexer_jobs SET locked_until=now()-interval '1 second' WHERE id=$1::uuid`, h.id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-h.reclaim:
	case err := <-h.done:
		t.Fatalf("worker stopped before reclaim: %v", err)
	case <-time.After(6 * time.Second):
		t.Fatal("job was not reclaimed after claim expiry")
	}
}

func TestWorkerContinuesAfterTransientDeferralFailure(t *testing.T) {
	h := startDispositionWorker(t, "transient-defer", provider.ErrAdmissionUnavailable)
	h.expectContinues(t)
}

func TestWorkerContinuesAfterTransientFailRecord(t *testing.T) {
	h := startDispositionWorker(t, "transient-fail", errors.New("deterministic job error"))
	h.expectContinues(t)
}

func TestWorkerContinuesAfterTransientAbandon(t *testing.T) {
	h := startDispositionWorker(t, "transient-abandon", provider.ErrChainSourceYield)
	h.expectContinues(t)
}

func TestWorkerStillStopsOnNonTransientDispositionError(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	const name = "market-indexer-item"
	key := "nontransient-fail"
	if _, err := queue.Enqueue(ctx, e.DB.Pool, name, Work{Kind: "noop"}, key, 0); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT id::text FROM indexer_jobs WHERE idempotency_key=$1`, key).Scan(&id); err != nil {
		t.Fatal(err)
	}
	fn := "nft427_reject_" + strings.ReplaceAll(id, "-", "")
	for _, stmt := range []string{
		`CREATE FUNCTION ` + fn + `() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected' USING ERRCODE='23514'; END $$`,
		`CREATE TRIGGER ` + fn + ` BEFORE UPDATE ON indexer_jobs FOR EACH ROW WHEN (OLD.id='` + id + `'::uuid AND NEW.last_error IS NOT NULL) EXECUTE FUNCTION ` + fn + `()`,
	} {
		if _, err := e.DB.Pool.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		e.DB.Pool.Exec(ctx, `DROP TRIGGER IF EXISTS `+fn+` ON indexer_jobs`)
		e.DB.Pool.Exec(ctx, `DROP FUNCTION IF EXISTS `+fn+`()`)
	})
	e.processOverride = func(context.Context, *queue.Job) error { return errors.New("deterministic job error") }
	workerCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	err := e.worker(workerCtx, name)
	var pe *pgconn.PgError
	if err == nil || !errors.As(err, &pe) || pe.Code != "23514" || !strings.Contains(err.Error(), "record failure") {
		t.Fatalf("worker should stop on non-transient disposition error, got %v", err)
	}
}
