package indexer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

const sourceLeaseTTL = time.Minute
const sourceLeaseRenew = 10 * time.Second
const sourceLeaseRenewAttemptTimeout = 10 * time.Second
const workerDrainTimeout = 35 * time.Second

var ErrWorkerDrainTimeout = errors.New("worker pipelines exceeded shutdown deadline")

func NewProcessID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

type WorkerStatus struct {
	chainTip           atomic.Pointer[WorkerChainTip]
	lastPull           atomic.Pointer[WorkerLastPull]
	chainReady         atomic.Bool
	marketReady        atomic.Bool
	archiveEnabled     bool
	archiveHealthy     atomic.Bool
	archiveFailures    atomic.Uint64
	archiveLastSuccess atomic.Int64
	sampler            workerSampler
}

// Retain the independently authenticated node head, never a native replay
// cursor. Publishing diagnostics must not open another provider connection.
func (s *WorkerStatus) observeChainTip(tip provider.Point) {
	if s != nil {
		s.chainTip.Store(&WorkerChainTip{Slot: tip.Slot, BlockHash: tip.Hash, ObservedAt: time.Now().UTC()})
	}
}

// Cached by the indexer after every pull, so snapshots add no SQL load. Pulls
// run only on the source-lease owner; other processes report none.
func (s *WorkerStatus) observePull(p WorkerLastPull) {
	if s != nil {
		s.lastPull.Store(&p)
	}
}

func (s *WorkerStatus) setReady(pipeline string, ready bool) {
	if pipeline == "chain" {
		s.chainReady.Store(ready)
	} else if pipeline == "market" {
		s.marketReady.Store(ready)
	}
}

type namedPipeline struct {
	name string
	run  func(context.Context) error
}

// supervise gives each pipeline its own cancellation scope, then drains every
// started pipeline on startup/runtime failure or SIGTERM. An engine exclusively
// owns its Run/Close lifetime; the supervisor never closes a running engine.
func supervise(ctx context.Context, pipelines []namedPipeline, drain time.Duration) error {
	if len(pipelines) == 0 || drain <= 0 {
		return errors.New("invalid worker supervisor")
	}
	results := make(chan error, len(pipelines))
	cancels := make([]context.CancelFunc, 0, len(pipelines))
	for _, p := range pipelines {
		child, cancel := context.WithCancel(ctx)
		cancels = append(cancels, cancel)
		go func() {
			err := p.run(child)
			if err == nil && child.Err() == nil {
				err = errors.New("pipeline stopped unexpectedly")
			}
			if err != nil {
				err = fmt.Errorf("%s: %w", p.name, err)
			}
			results <- err
		}()
	}
	var first error
	remaining := len(pipelines)
	select {
	case <-ctx.Done():
	case first = <-results:
		remaining--
	}
	for _, cancel := range cancels {
		cancel()
	}
	timer := time.NewTimer(drain)
	defer timer.Stop()
	for remaining > 0 {
		select {
		case err := <-results:
			remaining--
			if first == nil && err != nil && !errors.Is(err, context.Canceled) {
				first = err
			}
		case <-timer.C:
			return errors.Join(first, ErrWorkerDrainTimeout)
		}
	}
	if ctx.Err() != nil && errors.Is(first, context.Canceled) {
		return nil
	}
	return first
}

// RunContinuous runs the continuously scheduled pipelines and private metrics
// publisher without an HTTP request. Pool/provider admission is shared; mutable
// engine state, proof sessions, queue claims and contexts are independent.
func RunContinuous(ctx context.Context, chain, market *Engine) error {
	return RunContinuousWithDrain(ctx, chain, market, workerDrainTimeout)
}

// RunContinuousWithDrain applies an explicitly shorter platform allowance while
// retaining the legacy 35s lifecycle for existing callers.
func RunContinuousWithDrain(ctx context.Context, chain, market *Engine, drain time.Duration) error {
	if drain <= 0 || drain > workerDrainTimeout {
		return errors.New("invalid continuous worker drain allowance")
	}
	if chain == nil || market == nil || chain == market || chain.DB == nil || chain.DB != market.DB || chain.Provider == nil || market.Provider == nil || chain.Provider == market.Provider {
		return errors.New("continuous worker requires two independent engines/providers and one shared database pool")
	}
	if chain.DB.Pool.Config().MaxConns > 4 {
		return errors.New("continuous worker SQL pool exceeds four connections")
	}
	if chain.Provider.Config.Public.Network != market.Provider.Config.Public.Network {
		return errors.New("continuous worker networks differ")
	}
	processID, err := NewProcessID()
	if err != nil {
		return err
	}
	status := &WorkerStatus{archiveEnabled: chain.ArchiveMaintenance != nil}
	chain.ProcessID, market.ProcessID = processID, processID
	chain.WorkerStatus, market.WorkerStatus = status, status
	// Queue is a value receiver, so even its metrics reader copies all fields.
	// Finish immutable configuration before any engine or publisher starts.
	chain.Queue.SourceLeaseRequired, market.Queue.SourceLeaseRequired = true, true
	chain.continuousWorker, market.continuousWorker = true, true
	pipelines := []namedPipeline{
		{"chain", func(ctx context.Context) error { return chain.Run(ctx, "chain") }},
		{"market", func(ctx context.Context) error { return market.Run(ctx, "market") }},
		{"metrics", func(ctx context.Context) error { return publishWorkerMetrics(ctx, chain, status) }},
	}
	if status.archiveEnabled {
		pipelines = append(pipelines, namedPipeline{"archive", func(ctx context.Context) error { return maintainWorkerArchive(ctx, chain, status) }})
	}
	return supervise(ctx, pipelines, drain)
}

// sourceWorker alone owns discovery, root cursor scheduling and metadata
// repairs. Standby processes continue catalog/market projection claims while
// waiting to acquire this lease; they do not open a competing chain stream.
func (e *Engine) sourceWorker(ctx context.Context, name string) error {
	idle := idleBackoff{}
	for ctx.Err() == nil {
		acquireCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		acquiredAt := time.Now()
		lease, err := e.DB.AcquireWorkerLease(acquireCtx, "chain-source:"+e.Provider.Config.Public.Network, e.ProcessID, sourceLeaseTTL)
		timedOut := acquireCtx.Err() != nil && ctx.Err() == nil
		cancel()
		// A per-attempt timeout means the row is busy or held, not a failure.
		if errors.Is(err, store.ErrWorkerLeaseHeld) || (err != nil && timedOut && errors.Is(err, context.DeadlineExceeded)) {
			if err != nil && !errors.Is(err, store.ErrWorkerLeaseHeld) {
				slog.Warn("chain source acquire timed out; retrying", "network", e.Provider.Config.Public.Network)
			}
			if !pause(ctx, idle.next()) {
				return nil
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("acquire chain source: %w", err)
		}
		leaseCtx, cancel := context.WithCancel(store.WithWorkerLease(provider.WithAdmissionClass(ctx, provider.AdmissionIngestion), lease))
		if err := e.Queue.RecoverSourceClaims(leaseCtx); err != nil {
			cancel()
			releaseCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = lease.Release(releaseCtx)
			stop()
			if store.IsLockTimeout(err) && ctx.Err() == nil {
				// A stale backend still holds a job row; stay standby.
				slog.Warn("chain source recovery blocked by lock timeout; retrying", "network", e.Provider.Config.Public.Network)
				if !pause(ctx, idle.next()) {
					return nil
				}
				continue
			}
			return err
		}
		renewResult := make(chan error, 1)
		go func() { renewResult <- renewSourceLease(leaseCtx, cancel, lease, defaultLeaseRenewal, acquiredAt) }()
		err = e.worker(leaseCtx, name)
		cancel()
		renewErr := <-renewResult
		releaseCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		releaseErr := lease.Release(releaseCtx)
		stop()
		if ctx.Err() != nil {
			return nil
		}
		return errors.Join(err, renewErr, releaseErr)
	}
	return nil
}

// leaseRenewer is the part of store.WorkerLease the renewal loop needs.
type leaseRenewer interface {
	Renew(ctx context.Context, ttl time.Duration) error
}

// leaseRenewal holds the renewal timing so tests can shrink it. The retry
// budget is ttl-2*interval measured from the start of the last successful
// renewal (the database sets the deadline at statement execution, no earlier
// than that start). attemptTimeout must not exceed interval, so a final
// attempt begun inside the budget ends before the lease deadline.
type leaseRenewal struct {
	ttl            time.Duration
	interval       time.Duration
	attemptTimeout time.Duration
	backoff        time.Duration // first retry delay; doubles each attempt
	now            func() time.Time
}

var defaultLeaseRenewal = leaseRenewal{
	ttl:            sourceLeaseTTL,
	interval:       sourceLeaseRenew,
	attemptTimeout: sourceLeaseRenewAttemptTimeout,
	backoff:        time.Second,
	now:            time.Now,
}

// renewSourceLease renews every interval until ctx ends (returns nil) or the
// lease is lost or unrenewable (cancels the pipelines via cancel and returns
// the error).
//
// store.ErrWorkerLeaseLost (row missing, other owner, different fence or
// expired deadline) is a definitive loss and cancels at once. Every other
// error (attempt timeout, pool or network failure, 55P03) is transient: it is
// retried with backoff, and nothing is cancelled until ttl-2*interval has
// passed since the start of the last successful attempt (initially
// acquiredAt, taken just before AcquireWorkerLease). Success resets the budget.
// An invalid policy (attemptTimeout > interval, or no budget) is rejected.
//
// Safety: protected commits end in a locking Assert that rechecks owner, fence
// and deadline against the database clock. Work that continues while renewal
// is being retried therefore cannot commit after the lease is lost; the worst
// case is wasted work.
func renewSourceLease(ctx context.Context, cancel context.CancelFunc, l leaseRenewer, p leaseRenewal, acquiredAt time.Time) error {
	budget := p.ttl - 2*p.interval
	if p.attemptTimeout > p.interval || p.attemptTimeout <= 0 || p.interval <= 0 || budget <= 0 {
		cancel()
		return errors.New("invalid source lease renewal policy")
	}
	lastOK := acquiredAt
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		backoff := p.backoff
		for attempt := 1; ; attempt++ {
			started := p.now()
			attemptCtx, stop := context.WithTimeout(ctx, p.attemptTimeout)
			err := l.Renew(attemptCtx, p.ttl)
			stop()
			if err == nil {
				lastOK = started
				break
			}
			if ctx.Err() != nil {
				return nil
			}
			remaining := budget - p.now().Sub(lastOK)
			if errors.Is(err, store.ErrWorkerLeaseLost) || remaining <= 0 {
				cancel()
				return err
			}
			slog.Warn("chain source lease renewal failed; retrying", "attempt", attempt, "remaining_budget", remaining, "error", err)
			if !pause(ctx, min(backoff, remaining)) {
				return nil
			}
			backoff *= 2
		}
	}
}

// A quiet queue makes at most one claim every two seconds; fresh work resets
// immediately to 100 ms. This never pauses the continuously scheduled source.
type idleBackoff struct{ delay time.Duration }

func (b *idleBackoff) next() time.Duration {
	if b.delay == 0 {
		b.delay = 100 * time.Millisecond
	} else {
		b.delay = min(2*time.Second, 2*b.delay)
	}
	return b.delay
}
func (b *idleBackoff) reset() { b.delay = 0 }
