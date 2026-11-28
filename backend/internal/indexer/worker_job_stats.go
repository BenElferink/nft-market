package indexer

import (
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Job outcomes recorded by the queue worker loop. A job ends each attempt in
// exactly one of them.
const (
	jobDone        = "done"
	jobFailed      = "failed"
	jobDeferred    = "deferred"
	jobAbandoned   = "abandoned"
	jobRescheduled = "rescheduled"
)

// knownJobKinds bounds the snapshot's cardinality: a payload kind outside this
// set is reported as "other" rather than as a new key.
var knownJobKinds = map[string]bool{
	"chain-start": true, "chain-discover": true, "chain-metadata-repair": true, venueBackfillKind: true,
	"chain-datum-metadata": true, "policy-status": true, "policy-window": true, "sync-asset": true,
	collectionRefreshKind: true, "market-start": true, "market-window": true, "scan-output": true,
	"spend-tx": true, "sync-market-policy": true,
}

// WorkerJobStats is one queue/kind's attempts since the previous snapshot.
// TotalMs and MaxMs cover the whole attempt (provider I/O, SQL and commit),
// measured from claim to disposition, so TotalMs/attempts is the per-job cost
// that bounds a single worker's throughput.
type WorkerJobStats struct {
	Queue       string `json:"queue"`
	Kind        string `json:"kind"`
	Done        int64  `json:"done"`
	Failed      int64  `json:"failed"`
	Deferred    int64  `json:"deferred"`
	Abandoned   int64  `json:"abandoned"`
	Rescheduled int64  `json:"rescheduled"`
	TotalMs     int64  `json:"totalMs"`
	MaxMs       int64  `json:"maxMs"`
}

// WorkerPoolStats is shared-pool contention since the previous snapshot.
// Acquired is the instantaneous count of checked-out connections (TotalConns
// only counts open ones, idle included). Waits/WaitMs count acquires that found
// no idle connection: they waited for a release or for a new connection to be
// dialed (after idle reaping, for example). Sustained waits with Acquired at
// the maximum mean the pool is the limit.
type WorkerPoolStats struct {
	Acquired int32 `json:"acquired"`
	Waits    int64 `json:"waits"`
	WaitMs   int64 `json:"waitMs"`
}

type jobStatsKey struct{ queue, kind string }

type workerSampler struct {
	mu        sync.Mutex
	jobs      map[jobStatsKey]*WorkerJobStats
	poolWaits int64
	poolWait  time.Duration
	poolSeen  bool
}

func jobKind(payload json.RawMessage) string {
	var w struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(payload, &w) != nil || !knownJobKinds[w.Kind] {
		return "other"
	}
	return w.Kind
}

// recordJob is nil-safe: standalone engines have no WorkerStatus.
func (s *WorkerStatus) recordJob(queue string, payload json.RawMessage, outcome string, elapsed time.Duration) {
	if s == nil {
		return
	}
	key := jobStatsKey{queue, jobKind(payload)}
	ms := elapsed.Milliseconds()
	s.sampler.mu.Lock()
	defer s.sampler.mu.Unlock()
	if s.sampler.jobs == nil {
		s.sampler.jobs = map[jobStatsKey]*WorkerJobStats{}
	}
	stat := s.sampler.jobs[key]
	if stat == nil {
		stat = &WorkerJobStats{Queue: key.queue, Kind: key.kind}
		s.sampler.jobs[key] = stat
	}
	switch outcome {
	case jobDone:
		stat.Done++
	case jobFailed:
		stat.Failed++
	case jobDeferred:
		stat.Deferred++
	case jobAbandoned:
		stat.Abandoned++
	case jobRescheduled:
		stat.Rescheduled++
	}
	stat.TotalMs += ms
	stat.MaxMs = max(stat.MaxMs, ms)
}

// drainJobs returns and resets the interval's job stats, ordered for stable logs.
func (s *WorkerStatus) drainJobs() []WorkerJobStats {
	if s == nil {
		return nil
	}
	s.sampler.mu.Lock()
	jobs := s.sampler.jobs
	s.sampler.jobs = nil
	s.sampler.mu.Unlock()
	out := make([]WorkerJobStats, 0, len(jobs))
	for _, stat := range jobs {
		out = append(out, *stat)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Queue != out[j].Queue {
			return out[i].Queue < out[j].Queue
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// restoreJobs merges an unpublished interval back so a failed snapshot loses
// no attempts; they are reported with the next one.
func (s *WorkerStatus) restoreJobs(jobs []WorkerJobStats) {
	if s == nil || len(jobs) == 0 {
		return
	}
	s.sampler.mu.Lock()
	defer s.sampler.mu.Unlock()
	if s.sampler.jobs == nil {
		s.sampler.jobs = map[jobStatsKey]*WorkerJobStats{}
	}
	for _, j := range jobs {
		key := jobStatsKey{j.Queue, j.Kind}
		stat := s.sampler.jobs[key]
		if stat == nil {
			restored := j
			s.sampler.jobs[key] = &restored
			continue
		}
		stat.Done += j.Done
		stat.Failed += j.Failed
		stat.Deferred += j.Deferred
		stat.Abandoned += j.Abandoned
		stat.Rescheduled += j.Rescheduled
		stat.TotalMs += j.TotalMs
		stat.MaxMs = max(stat.MaxMs, j.MaxMs)
	}
}

// samplePool reports contention since the previous sample. The first sample
// has no baseline, so it reports zero waits rather than the process lifetime.
func (s *WorkerStatus) samplePool(stat *pgxpool.Stat) WorkerPoolStats {
	out := WorkerPoolStats{Acquired: stat.AcquiredConns()}
	if s == nil {
		return out
	}
	waits, wait := stat.EmptyAcquireCount(), stat.EmptyAcquireWaitTime()
	s.sampler.mu.Lock()
	defer s.sampler.mu.Unlock()
	if s.sampler.poolSeen {
		out.Waits = max(0, waits-s.sampler.poolWaits)
		out.WaitMs = max(0, (wait - s.sampler.poolWait).Milliseconds())
	}
	s.sampler.poolWaits, s.sampler.poolWait, s.sampler.poolSeen = waits, wait, true
	return out
}
