package indexer

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// freshnessWarningEvery rate-limits the freshness warning to one line per
// five minutes; every snapshot still carries the numbers.
const freshnessWarningEvery = 5 * time.Minute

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
	// Additive (schema version 1): shared-pool contention and per-queue job
	// cost since the previous snapshot, and market freshness (#388).
	SQLPool         WorkerPoolStats        `json:"sqlPool"`
	Jobs            []WorkerJobStats       `json:"jobs"`
	MarketFreshness *WorkerMarketFreshness `json:"marketFreshness,omitempty"`
}

// WorkerMarketFreshness compares what the market projection can show with the
// chain tip. With history ingestion the market reads only retained history, so
// HistoryLagSeconds (tip slot minus covered slot, one slot per second) bounds
// how stale every sale, listing and offer is. ActivityLagSeconds is the tip's
// time minus the newest recorded activity; it also grows on quiet venues, so
// it is evidence, not the alert.
type WorkerMarketFreshness struct {
	CoveredSlot        *int64     `json:"coveredSlot"`
	CoveredAt          *time.Time `json:"coveredAt"`
	NewestActivityAt   *time.Time `json:"newestActivityAt"`
	NewestSaleAt       *time.Time `json:"newestSaleAt"`
	HistoryLagSeconds  *int64     `json:"historyLagSeconds"`
	ActivityLagSeconds *int64     `json:"activityLagSeconds"`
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
	stat := e.DB.Pool.Stat()
	m.SQLConnections, m.SQLMaxConnections = stat.TotalConns(), e.DB.Pool.Config().MaxConns
	m.SQLPool = status.samplePool(stat)
	// Drained here, restored by the publisher if this snapshot is not written.
	m.Jobs = status.drainJobs()
	if m.Queues, err = e.Queue.Metrics(ctx, workerQueues); err != nil {
		return m, err
	}
	err = e.DB.Pool.QueryRow(ctx, `SELECT owner,fence,lease_until,lease_until>clock_timestamp() FROM worker_leases WHERE name=$1`, "chain-source:"+m.Network).Scan(&m.SourceLease.Owner, &m.SourceLease.Fence, &m.SourceLease.Until, &m.SourceLease.Live)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return m, err
	}
	var covered *int64
	if e.historyEnabled() {
		var cursor WorkerHistoryCursor
		var updated, coveredSlot int64
		err = e.DB.Pool.QueryRow(ctx, `SELECT height,slot,updated_at,covered_slot FROM chain_history_cursor WHERE chain='cardano'`).Scan(&cursor.Height, &cursor.Slot, &updated, &coveredSlot)
		if err == nil {
			cursor.UpdatedAt = time.UnixMilli(updated).UTC()
			m.HistoryCursor = &cursor
			covered = &coveredSlot
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return m, err
		}
	}
	if m.MarketFreshness, err = marketFreshness(ctx, e, m.ChainTip, covered); err != nil {
		return m, err
	}
	m.SourceLease.ThisOwner = m.SourceLease.Owner == m.ProcessID
	m.Ready = m.ChainReady && m.MarketReady && m.SourceLease.Live
	return m, nil
}

// marketFreshness reads the newest activity and sale through their
// (chain, time DESC) indexes: two index-only top-1 probes per snapshot.
func marketFreshness(ctx context.Context, e *Engine, tip *WorkerChainTip, covered *int64) (*WorkerMarketFreshness, error) {
	var activityMs, saleMs *int64
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT max(at_ms) FROM activity WHERE chain='cardano'),(SELECT max(sold_at_ms) FROM sales WHERE chain='cardano')`).Scan(&activityMs, &saleMs); err != nil {
		return nil, err
	}
	network := e.Provider.Config.Public.Network
	f := &WorkerMarketFreshness{CoveredSlot: covered}
	if covered != nil {
		at := SlotTime(*covered, network)
		f.CoveredAt = &at
	}
	if activityMs != nil {
		at := time.UnixMilli(*activityMs).UTC()
		f.NewestActivityAt = &at
	}
	if saleMs != nil {
		at := time.UnixMilli(*saleMs).UTC()
		f.NewestSaleAt = &at
	}
	if tip != nil && tip.Slot > 0 {
		if covered != nil {
			lag := max(0, tip.Slot-*covered)
			f.HistoryLagSeconds = &lag
		}
		if f.NewestActivityAt != nil {
			lag := max(0, int64(SlotTime(tip.Slot, network).Sub(*f.NewestActivityAt)/time.Second))
			f.ActivityLagSeconds = &lag
		}
	}
	return f, nil
}

// freshnessLimit is the market freshness target: live work at most an hour
// behind (#388, carried from #323).
const freshnessLimit = time.Hour

// freshnessWarnings names each freshness target the snapshot misses. They are
// logged as one alertable warning so a stale market cannot go unnoticed.
func freshnessWarnings(m WorkerMetrics) []string {
	out := []string{}
	if f := m.MarketFreshness; f != nil && f.HistoryLagSeconds != nil && time.Duration(*f.HistoryLagSeconds)*time.Second > freshnessLimit {
		out = append(out, "history_behind_tip")
	}
	for _, q := range m.Queues {
		if q.Queue == "market-indexer-item" && time.Duration(q.OldestAgeSeconds*float64(time.Second)) > freshnessLimit {
			out = append(out, "market_items_behind")
		}
	}
	return out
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
	var lastFreshnessWarning time.Time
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
		written := false
		if err == nil {
			_, err = e.DB.Pool.Exec(checkCtx, `INSERT INTO worker_processes(process_id,network,observed_at,metrics) VALUES($1,$2,clock_timestamp(),$3::jsonb) ON CONFLICT(process_id) DO UPDATE SET observed_at=EXCLUDED.observed_at,metrics=EXCLUDED.metrics`, e.ProcessID, m.Network, store.JSON(m))
			written = err == nil
		}
		if err == nil {
			// Keep a bounded operational history; no indexing evidence is deleted.
			_, err = e.DB.Pool.Exec(checkCtx, `DELETE FROM worker_processes WHERE process_id IN(SELECT process_id FROM worker_processes WHERE observed_at<clock_timestamp()-interval '24 hours' ORDER BY observed_at,process_id LIMIT 100 FOR UPDATE SKIP LOCKED)`)
		}
		cancel()
		if err != nil {
			if !written {
				status.restoreJobs(m.Jobs)
			}
			if ctx.Err() != nil {
				return nil
			}
			if fatalSQL(err) {
				return err
			}
			slog.Warn("continuous worker metrics snapshot failed; retrying", "timeout", errors.Is(err, context.DeadlineExceeded), "sqlstate", sqlClass(err))
		} else {
			slog.Info("continuous worker metrics", "snapshot", string(store.JSON(m)))
			if missed := freshnessWarnings(m); len(missed) > 0 && time.Since(lastFreshnessWarning) >= freshnessWarningEvery {
				lastFreshnessWarning = time.Now()
				attrs := []any{"missed", strings.Join(missed, ","), "limit_seconds", int64(freshnessLimit / time.Second)}
				if f := m.MarketFreshness; f != nil && f.HistoryLagSeconds != nil {
					attrs = append(attrs, "history_lag_seconds", *f.HistoryLagSeconds)
				}
				for _, q := range m.Queues {
					if q.Queue == "market-indexer-item" {
						attrs = append(attrs, "item_oldest_seconds", int64(q.OldestAgeSeconds), "item_runnable", q.Runnable)
					}
				}
				slog.Warn("market freshness behind", attrs...)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
