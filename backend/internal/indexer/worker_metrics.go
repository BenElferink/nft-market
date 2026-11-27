package indexer

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"syscall"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

var workerQueues = []string{"chain-indexer-discover", "chain-indexer-policy", "chain-indexer-asset", "market-indexer", "market-indexer-item"}

type WorkerLeaseMetrics struct {
	Owner     string    `json:"owner"`
	Fence     int64     `json:"fence"`
	Until     time.Time `json:"until"`
	Live      bool      `json:"live"`
	ThisOwner bool      `json:"thisOwner"`
}

type WorkerMetrics struct {
	SchemaVersion     int                  `json:"schemaVersion"`
	ProcessID         string               `json:"processId"`
	Network           string               `json:"network"`
	ObservedAt        time.Time            `json:"observedAt"`
	Ready             bool                 `json:"ready"`
	ChainReady        bool                 `json:"chainReady"`
	MarketReady       bool                 `json:"marketReady"`
	CPUPercent        *float64             `json:"cpuPercent"`
	GoHeapBytes       uint64               `json:"goHeapBytes"`
	GoMemoryBytes     uint64               `json:"goMemoryBytes"`
	SQLConnections    int32                `json:"sqlConnections"`
	SQLMaxConnections int32                `json:"sqlMaxConnections"`
	SourceLease       WorkerLeaseMetrics   `json:"sourceLease"`
	Queues            []queue.Metrics      `json:"queues"`
	Archive           WorkerArchiveMetrics `json:"archive"`
	ChainTip          *WorkerChainTip      `json:"chainTip,omitempty"`
	HistoryCursor     *WorkerHistoryCursor `json:"historyCursor,omitempty"`
	LastPull          *WorkerLastPull      `json:"lastPull,omitempty"`
}

// The durable history cursor, read once per snapshot so every process reports
// committed progress regardless of which one owns the source lease.
type WorkerHistoryCursor struct {
	Height    int64     `json:"height"`
	Slot      int64     `json:"slot"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// The most recent discovery pull observed by this process.
type WorkerLastPull struct {
	StopReason string    `json:"stopReason"`
	Blocks     int       `json:"blocks"`
	TotalMs    int64     `json:"totalMs"`
	FinishedAt time.Time `json:"finishedAt"`
}

type WorkerChainTip struct {
	Slot       int64     `json:"slot"`
	BlockHash  string    `json:"blockHash"`
	ObservedAt time.Time `json:"observedAt"`
}

type cpuSample struct {
	at      time.Time
	seconds float64
}

// Getrusage measures process user+system CPU, including network/SQL work. The
// percentage is relative to one CPU; the first sample remains unknown.
func sampleCPU(previous *cpuSample) (*float64, error) {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return nil, err
	}
	now := time.Now()
	seconds := float64(usage.Utime.Sec+usage.Stime.Sec) + float64(usage.Utime.Usec+usage.Stime.Usec)/1e6
	var percent *float64
	if !previous.at.IsZero() && now.After(previous.at) {
		value := max(0, (seconds-previous.seconds)/now.Sub(previous.at).Seconds()*100)
		percent = &value
	}
	previous.at, previous.seconds = now, seconds
	return percent, nil
}

func collectWorkerMetrics(ctx context.Context, e *Engine, status *WorkerStatus, cpu *cpuSample) (WorkerMetrics, error) {
	m := WorkerMetrics{SchemaVersion: 1, ProcessID: e.ProcessID, Network: e.Provider.Config.Public.Network, ObservedAt: time.Now().UTC(), ChainReady: status.chainReady.Load(), MarketReady: status.marketReady.Load(), Archive: status.archiveMetrics()}
	m.ChainTip = status.chainTip.Load()
	m.LastPull = status.lastPull.Load()
	var err error
	if m.CPUPercent, err = sampleCPU(cpu); err != nil {
		return m, err
	}
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	m.GoHeapBytes, m.GoMemoryBytes = memory.HeapAlloc, memory.Sys
	m.SQLConnections, m.SQLMaxConnections = e.DB.Pool.Stat().TotalConns(), e.DB.Pool.Config().MaxConns
	if m.Queues, err = e.Queue.Metrics(ctx, workerQueues); err != nil {
		return m, err
	}
	err = e.DB.Pool.QueryRow(ctx, `SELECT owner,fence,lease_until,lease_until>clock_timestamp() FROM worker_leases WHERE name=$1`, "chain-source:"+m.Network).Scan(&m.SourceLease.Owner, &m.SourceLease.Fence, &m.SourceLease.Until, &m.SourceLease.Live)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return m, err
	}
	if e.historyEnabled() {
		var cursor WorkerHistoryCursor
		var updated int64
		err = e.DB.Pool.QueryRow(ctx, `SELECT height,slot,updated_at FROM chain_history_cursor WHERE chain='cardano'`).Scan(&cursor.Height, &cursor.Slot, &updated)
		if err == nil {
			cursor.UpdatedAt = time.UnixMilli(updated).UTC()
			m.HistoryCursor = &cursor
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return m, err
		}
	}
	m.SourceLease.ThisOwner = m.SourceLease.Owner == m.ProcessID
	m.Ready = m.ChainReady && m.MarketReady && m.SourceLease.Live
	return m, nil
}

func publishWorkerMetrics(ctx context.Context, e *Engine, status *WorkerStatus) error {
	return publishWorkerMetricsEvery(ctx, e, status, 15*time.Second, 10*time.Second)
}

// publishWorkerMetricsEvery never stops the worker for a failed snapshot. The
// snapshot is observability: a slow or failing database already shows as a
// stale observed_at (the controller rejects old snapshots and the process is
// not ready), so a failed attempt is logged and retried on the next tick.
// Stopping the process would only drop the source lease (#279).
func publishWorkerMetricsEvery(ctx context.Context, e *Engine, status *WorkerStatus, interval, attemptTimeout time.Duration) error {
	cpu := &cpuSample{}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		// A stopped/crashed worker is never kept ready. The controller must also
		// reject snapshots older than its freshness threshold after hard crashes.
		_, _ = e.DB.Pool.Exec(cleanup, `UPDATE worker_processes SET observed_at=clock_timestamp(),metrics=jsonb_set(metrics,'{ready}','false') WHERE process_id=$1`, e.ProcessID)
	}()
	for {
		checkCtx, cancel := context.WithTimeout(ctx, attemptTimeout)
		m, err := collectWorkerMetrics(checkCtx, e, status, cpu)
		if err == nil {
			_, err = e.DB.Pool.Exec(checkCtx, `INSERT INTO worker_processes(process_id,network,observed_at,metrics) VALUES($1,$2,clock_timestamp(),$3::jsonb) ON CONFLICT(process_id) DO UPDATE SET observed_at=EXCLUDED.observed_at,metrics=EXCLUDED.metrics`, e.ProcessID, m.Network, store.JSON(m))
		}
		if err == nil {
			// Keep a bounded operational history; no indexing evidence is deleted.
			_, err = e.DB.Pool.Exec(checkCtx, `DELETE FROM worker_processes WHERE process_id IN(SELECT process_id FROM worker_processes WHERE observed_at<clock_timestamp()-interval '24 hours' ORDER BY observed_at,process_id LIMIT 100 FOR UPDATE SKIP LOCKED)`)
		}
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if fatalSQL(err) {
				return err
			}
			slog.Warn("continuous worker metrics snapshot failed; retrying", "timeout", errors.Is(err, context.DeadlineExceeded), "sqlstate", sqlClass(err))
		} else {
			slog.Info("continuous worker metrics", "snapshot", string(store.JSON(m)))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
