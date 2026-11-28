package api

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// databaseReadinessGrace is how long the database may keep failing its probe
// before /health/ready reports it. Render routes nothing to an instance whose
// readiness fails, so with one instance a failing probe is itself an outage
// (#373): a short stall must stay invisible to users.
const databaseReadinessGrace = 30 * time.Second

// databaseReadiness turns database probe results into readiness. A pool whose
// every connection is in use is busy, not down, and never fails readiness.
type databaseReadiness struct {
	mu           sync.Mutex
	everHealthy  bool
	failingSince time.Time
	now          func() time.Time
}

func (d *databaseReadiness) clock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

// observe records one probe result and reports whether readiness fails.
// Before the first healthy probe a failure is reported at once, so a new
// deploy that cannot reach the database never takes traffic.
func (d *databaseReadiness) observe(err error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.clock()
	if err == nil {
		if !d.failingSince.IsZero() {
			slog.Info("database readiness recovered", "failing_ms", now.Sub(d.failingSince).Milliseconds())
		}
		d.everHealthy, d.failingSince = true, time.Time{}
		return nil
	}
	if !d.everHealthy {
		return err
	}
	if d.failingSince.IsZero() {
		d.failingSince = now
		slog.Warn("database readiness probe failing; within grace", "grace_ms", databaseReadinessGrace.Milliseconds(), "error", err)
	}
	if now.Sub(d.failingSince) < databaseReadinessGrace {
		return nil
	}
	return err
}

// poolSaturated reports whether every connection of a bounded pool is in use.
func (s *Server) poolSaturated() bool {
	stat := s.DB.Pool.Stat()
	return stat.MaxConns() > 0 && stat.AcquiredConns() >= stat.MaxConns()
}

// databaseReady probes the database for /health/ready.
func (s *Server) databaseReady(ctx context.Context) error {
	if s.poolSaturated() {
		// Every connection is serving a read: the database is reachable. Waiting
		// for one to free would only fail the probe and drop all traffic.
		return s.readiness.observe(nil)
	}
	err := s.DB.Pool.Ping(ctx)
	if err != nil && errors.Is(err, context.DeadlineExceeded) && s.poolSaturated() {
		// The pool filled while the probe waited for a connection.
		err = nil
	}
	return s.readiness.observe(err)
}
