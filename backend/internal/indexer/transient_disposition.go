package indexer

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5/pgconn"
)

// defaultDispositionTimeout bounds one queue disposition write (and the
// failure record that precedes Fail), independent of pipeline cancellation.
const defaultDispositionTimeout = 5 * time.Second

func (e *Engine) dispositionTimeout() time.Duration {
	if e.dispositionTimeoutOverride > 0 {
		return e.dispositionTimeoutOverride
	}
	return defaultDispositionTimeout
}

func (e *Engine) runProcess(ctx context.Context, j *queue.Job) error {
	if e.processOverride != nil {
		return e.processOverride(ctx, j)
	}
	return e.Process(ctx, j)
}

// transientDispositionError reports infrastructure failures of a queue
// disposition write (timeout, saturated or broken connection, lock wait,
// statement timeout). The claim is fenced by locked_until, so the job is simply
// reclaimed after its visibility expires; stopping the broker would add nothing.
// Callers apply it only while the parent context is still live, so
// DeadlineExceeded here is the disposition's own timeout.
func transientDispositionError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || store.IsLockTimeout(err) {
		return true
	}
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		// 57014 query_canceled (statement_timeout); class 08 connection
		// exceptions; 57P01-03 server shutdown/crash; 53300 too_many_connections.
		return pe.Code == "57014" || strings.HasPrefix(pe.Code, "08") || pe.Code == "57P01" || pe.Code == "57P02" || pe.Code == "57P03" || pe.Code == "53300"
	}
	var connect *pgconn.ConnectError
	if errors.As(err, &connect) || errors.Is(err, pgconn.ErrConnClosed) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) || pgconn.Timeout(err)
}

// dispositionFailed handles a failed queue disposition write. It returns nil
// when the loop may continue (lost claim, or a transient failure whose claim
// will expire) and the error to stop the pipeline with otherwise.
func dispositionFailed(name string, j *queue.Job, disposition string, disposErr, cause error) error {
	if disposErr == nil || errors.Is(disposErr, queue.ErrLostClaim) {
		return nil
	}
	if transientDispositionError(disposErr) {
		slog.Warn("queue disposition failed; claim will expire", "queue", name, "job", j.ID, "disposition", disposition, "error", disposErr, "cause", cause)
		return nil
	}
	return disposErr
}
