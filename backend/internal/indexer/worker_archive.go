package indexer

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5/pgconn"
)

type WorkerArchiveMetrics struct {
	Enabled     bool       `json:"enabled"`
	Healthy     bool       `json:"healthy"`
	Failures    uint64     `json:"failures"`
	LastSuccess *time.Time `json:"lastSuccess"`
}

func (s *WorkerStatus) archiveMetrics() WorkerArchiveMetrics {
	m := WorkerArchiveMetrics{Enabled: s.archiveEnabled, Healthy: s.archiveHealthy.Load(), Failures: s.archiveFailures.Load()}
	if at := s.archiveLastSuccess.Load(); at > 0 {
		when := time.Unix(0, at).UTC()
		m.LastSuccess = &when
	}
	return m
}

func maintainWorkerArchive(ctx context.Context, e *Engine, status *WorkerStatus) error {
	var backoff time.Duration
	for ctx.Err() == nil {
		work, stop := context.WithTimeout(ctx, archive.OperationTimeout)
		err := e.ArchiveMaintenance(work)
		stop()
		if ctx.Err() != nil {
			return nil
		}
		if err == nil {
			status.archiveHealthy.Store(true)
			status.archiveLastSuccess.Store(time.Now().UnixNano())
			backoff = 0
			if !pause(ctx, 5*time.Second) {
				return nil
			}
			continue
		}
		status.archiveHealthy.Store(false)
		status.archiveFailures.Add(1)
		// SQL permission/statement failures are not object outages. Never hide a
		// broken persistence boundary by keeping just the indexers running. A
		// deadlock, serialization or lock-wait victim was rolled back whole and
		// is retried like an outage instead of stopping the broker (NFT-461).
		var sqlError *pgconn.PgError
		if errors.As(err, &sqlError) && !retryableArchiveSQL(sqlError.Code) {
			return errors.New("archive SQL persistence failed")
		}
		record, stop := context.WithTimeout(ctx, 5*time.Second)
		m := status.archiveMetrics()
		initial := store.Document{"schemaVersion": 1, "processId": e.ProcessID, "network": e.Provider.Config.Public.Network, "ready": false, "archive": m}
		_, recordErr := e.DB.Pool.Exec(record, `INSERT INTO worker_processes(process_id,network,observed_at,metrics) VALUES($1,$2,clock_timestamp(),$3::jsonb) ON CONFLICT(process_id) DO UPDATE SET metrics=jsonb_set(worker_processes.metrics,'{archive}',$4::jsonb)`, e.ProcessID, e.Provider.Config.Public.Network, store.JSON(initial), store.JSON(m))
		stop()
		if recordErr != nil {
			return errors.New("archive maintenance failure could not be recorded")
		}
		// Raw object/provider errors may include private URLs. The durable outbox
		// and this fixed-code metric retain the failure without exposing them.
		slog.Warn("continuous worker archive maintenance retry", "code", "archive-maintenance-failed", "failures", m.Failures)
		if backoff == 0 {
			backoff = time.Second
		} else {
			backoff = min(30*time.Second, 2*backoff)
		}
		if !pause(ctx, backoff) {
			return nil
		}
	}
	return nil
}

// retryableArchiveSQL reports SQLSTATEs that abort only the victim transaction
// (deadlock_detected, serialization_failure, lock_not_available): retrying the
// whole archive pass is safe and expected to succeed. Query cancellation and
// statement timeouts are not included (NFT-472).
func retryableArchiveSQL(code string) bool {
	switch code {
	case "40P01", "40001", "55P03":
		return true
	}
	return false
}
