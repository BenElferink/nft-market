package indexer

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// Native discovery prefetch (#320).
//
// A discovery pull is a strict sequence: open and stream from the provider,
// then an independent stability proof, the fenced SQL commit and the ack. The
// provider is idle while SQL works, and SQL is idle while the provider streams.
// After a pull's stream closes with a candidate ending at E, the engine streams
// the successor segment from E in the background, as one more bounded native
// session, while the pull proves and commits E. The result is inert memory.
//
// The next ordinary discovery pull uses it only when, under the proof gate and
// at that moment, all of these hold:
//   - the retained immutable-checkpoint proof is reusable for the freshly read
//     durable cursor (so E was proved by the producing pull's final proof,
//     committed, acknowledged and lay ImmutableSlots deep);
//   - E is exactly that cursor, under the same source lease, network and watch
//     set, with the same covered slot;
//   - the prefetch finished without error.
//
// It then still runs its own final independent proof and its own fenced
// commit. Any other pull, a failed proof or commit, repair, Close, a lease or
// watch change or a timeout discards it. It never takes the history lock or a
// history row lock, never opens an Ogmios connection, and never fails, delays
// or retries the producing job.

const (
	// prefetchProcessBudget is the bridge child's seven-second process budget
	// plus its exit allowance, after the session is granted.
	prefetchProcessBudget = 9 * time.Second
	// discardWait bounds how long a pull waits, under the gate, for a canceled
	// prefetch to close its session.
	discardWait = 2 * time.Second
)

// prefetchSessionWait bounds the prefetch's place in the shared provider
// session queue. The producing pull released the same UTxO RPC port moments
// earlier, and a released port stays closed for the reconnect grace, so the
// wait covers that grace plus one second. A slot still busy after that is a
// skip, not a wait. It never exceeds the configured queue wait.
func (e *Engine) prefetchSessionWait() time.Duration {
	policy := e.Provider.Config.ProviderAdmission.Defaults()
	return min(policy.ReconnectGrace+time.Second, policy.QueueWait)
}

type nativePrefetch struct {
	cp         provider.Checkpoint // successor checkpoint, producing job's fence
	leaseName  string
	leaseOwner string
	leaseToken int64
	deadline   time.Time
	cancel     context.CancelFunc
	done       chan struct{}

	// Written by the prefetch goroutine before done closes.
	sessionWait time.Duration
	pull        historyPull
	stream      provider.ChainStream
	err         error
	streamDur   time.Duration
	streamSQL   time.Duration
}

type prefetchState struct {
	mu      sync.Mutex
	slot    *nativePrefetch
	once    sync.Once
	turn    chan struct{} // the in-process UTxO RPC stream turn
	lastTip provider.Point
}

func (e *Engine) sourceTurn() chan struct{} {
	e.prefetch.once.Do(func() { e.prefetch.turn = make(chan struct{}, 1) })
	return e.prefetch.turn
}

// takeSourceTurn waits for the in-process native stream turn. Discovery and
// metadata repair take it normally; only the prefetch merely tries.
func (e *Engine) takeSourceTurn(ctx context.Context) (func(), error) {
	turn := e.sourceTurn()
	select {
	case turn <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-turn }) }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (e *Engine) tryTakeSourceTurn() (func(), bool) {
	turn := e.sourceTurn()
	select {
	case turn <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-turn }) }, true
	default:
		return nil, false
	}
}

func (e *Engine) observeIndependentTip(tip provider.Point) {
	e.prefetch.mu.Lock()
	defer e.prefetch.mu.Unlock()
	if tip.Slot > e.prefetch.lastTip.Slot {
		e.prefetch.lastTip = tip
	}
}

// takeNativePrefetch empties the slot. The caller owns the returned prefetch
// and must consume or discard it.
func (e *Engine) takeNativePrefetch() *nativePrefetch {
	e.prefetch.mu.Lock()
	defer e.prefetch.mu.Unlock()
	pf := e.prefetch.slot
	e.prefetch.slot = nil
	return pf
}

// dropNativePrefetch discards any parked prefetch without waiting for it; its
// goroutine closes the provider session and releases the turn on its own.
func (e *Engine) dropNativePrefetch(string) {
	if pf := e.takeNativePrefetch(); pf != nil {
		pf.cancel()
	}
}

// awaitNativePrefetchDiscard discards a parked prefetch and waits until its
// provider session is closed.
func (e *Engine) awaitNativePrefetchDiscard(string) {
	if pf := e.takeNativePrefetch(); pf != nil {
		pf.cancel()
		<-pf.done
	}
}

func poolHasIdleConnection(db *store.DB) bool {
	if db == nil || db.Pool == nil {
		return false
	}
	st := db.Pool.Stat()
	return st.IdleConns() > 0 || st.TotalConns() < st.MaxConns()
}

// startNativePrefetch starts the successor stream from the end of pull, which
// prev delivered, or reports why it did not. The caller holds the proof gate.
func (e *Engine) startNativePrefetch(ctx context.Context, cp provider.Checkpoint, pull historyPull, prev provider.ChainStream) string {
	src, ok := e.ChainSource.(provider.SuccessorChainSource)
	if !ok {
		return ""
	}
	lease := store.WorkerLeaseFromContext(ctx)
	if lease == nil {
		return "skipped:no_lease"
	}
	if pull.rolledBack || len(pull.blocks) == 0 || cp.Point == nil {
		return "skipped:candidate"
	}
	last := pull.blocks[len(pull.blocks)-1]
	e.prefetch.mu.Lock()
	tip := e.prefetch.lastTip
	e.prefetch.mu.Unlock()
	if tip.Slot-last.Slot < provider.ImmutableSlots {
		// Near the head the endpoint may not be immutable, so the next pull
		// could not reuse its proof anyway.
		return "skipped:not_immutable"
	}
	// The broker's SQL pool is small and shared. The prefetch's per-frame
	// admission statements must never take its last free connection.
	if !poolHasIdleConnection(e.DB) {
		return "skipped:pool_busy"
	}
	// A queue wait no longer than the reconnect grace could never be granted
	// right after the producing pull's release.
	sessionWait := e.prefetchSessionWait()
	if sessionWait <= e.Provider.Config.ProviderAdmission.Defaults().ReconnectGrace {
		return "skipped:grace"
	}
	releaseTurn, ok := e.tryTakeSourceTurn()
	if !ok {
		return "skipped:turn_busy"
	}
	succ := provider.Checkpoint{Network: cp.Network, WatchHash: cp.WatchHash, SchemaVersion: cp.SchemaVersion, Height: last.Height,
		Point: &provider.Point{Slot: last.Slot, Hash: last.Hash}, CoveredSlot: last.Slot, Fence: cp.Fence}
	pctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	// The budget bounds a consumer's wait for an in-flight prefetch: the
	// session wait, then the child's process budget.
	budget := sessionWait + prefetchProcessBudget
	pf := &nativePrefetch{cp: succ, leaseName: lease.Name, leaseOwner: lease.Owner, leaseToken: lease.Token,
		deadline: time.Now().Add(budget), cancel: cancel, done: make(chan struct{})}
	// The producing job's context ends with that job, so the prefetch keeps its
	// values (lease, admission class) but is bounded by its own budget. After a
	// lease loss it can only finish into a slot the next owner never matches.
	stopTimer := time.AfterFunc(budget, cancel)
	e.prefetch.mu.Lock()
	old := e.prefetch.slot
	e.prefetch.slot = pf
	e.prefetch.mu.Unlock()
	if old != nil {
		old.cancel()
	}
	go func() {
		defer close(pf.done)
		defer releaseTurn()
		defer stopTimer.Stop()
		defer cancel()
		s, err := src.OpenSuccessor(provider.WithSessionWait(pctx, sessionWait), succ, prev)
		if err != nil {
			pf.err = err
			return
		}
		if w, ok := s.(provider.SessionWaiter); ok {
			pf.sessionWait = w.SessionWait()
		}
		started := time.Now()
		p, pullErr := pullNativeHistoryBounded(pctx, s, succ, nil, nativeDiscoveryUnits, nil)
		closeErr := s.Close()
		pf.streamDur = time.Since(started)
		pf.streamSQL = streamSQLTime(s)
		pf.pull, pf.stream, pf.err = p, s, errors.Join(pullErr, closeErr)
	}()
	return "started"
}

// consumeNativePrefetch returns the prefetched candidate and its closed stream
// when every condition holds, or discards the prefetch and returns why. The
// caller holds the proof gate and has already taken the retained proof.
func (e *Engine) consumeNativePrefetch(ctx context.Context, pf *nativePrefetch, cp provider.Checkpoint, blocks []Block, unitLimit int, target *Block, proof provider.CheckpointProof, reusable bool, tr *historyPullTrace) (historyPull, provider.ChainStream, string) {
	discard := func(reason string) (historyPull, provider.ChainStream, string) {
		// Canceling closes the bridge child at once. Wait briefly for its
		// session to close so this pull's own open rarely queues behind it, but
		// never hold the proof gate on it: the turn bounds any later wait.
		pf.cancel()
		timer := time.NewTimer(discardWait)
		defer timer.Stop()
		select {
		case <-pf.done:
		case <-timer.C:
		case <-ctx.Done():
		}
		return historyPull{}, nil, "discarded:" + reason
	}
	lease := store.WorkerLeaseFromContext(ctx)
	switch {
	case len(blocks) > 0 || target != nil || unitLimit != nativeDiscoveryUnits:
		return discard("other_pull")
	case !reusable:
		return discard("no_proof")
	case lease == nil || lease.Name != pf.leaseName || lease.Owner != pf.leaseOwner || lease.Token != pf.leaseToken:
		return discard("lease")
	case cp.Point == nil || pf.cp.Point == nil || *cp.Point != *pf.cp.Point || cp.Height != pf.cp.Height ||
		proof.Point != *pf.cp.Point || proof.Height != pf.cp.Height:
		return discard("start")
	case cp.Network != pf.cp.Network || cp.WatchHash != pf.cp.WatchHash || cp.SchemaVersion != pf.cp.SchemaVersion || cp.CoveredSlot != pf.cp.CoveredSlot:
		return discard("checkpoint")
	}
	waitStart := time.Now()
	// A finished prefetch always wins: select picks at random among ready
	// cases, and an expired timer must not relabel a result as a timeout.
	select {
	case <-pf.done:
	default:
		timer := time.NewTimer(max(0, time.Until(pf.deadline)))
		defer timer.Stop()
		select {
		case <-pf.done:
		case <-timer.C:
			return discard("timeout")
		case <-ctx.Done():
			return discard("canceled")
		}
	}
	tr.prefetchWait = time.Since(waitStart)
	if pf.err != nil || pf.stream == nil {
		tr.prefetchError = historyErrorClass(pf.err)
		if pf.err != nil && tr.prefetchError == "" {
			tr.prefetchError = "yield"
		}
		return historyPull{}, nil, "discarded:error"
	}
	adopter, ok := pf.stream.(provider.FenceAdopter)
	if !ok || adopter.AdoptFence(cp) != nil {
		return historyPull{}, nil, "discarded:adopt"
	}
	tr.checkpointProof = "reused"
	tr.open = time.Since(tr.started)
	tr.stream = pf.streamDur
	tr.streamSQL = pf.streamSQL
	tr.sessionWait = pf.sessionWait
	return pf.pull, pf.stream, "used"
}

// streamSQLTime reports the admission SQL time a native stream spent, when the
// stream measures it.
func streamSQLTime(s provider.ChainStream) time.Duration {
	if m, ok := s.(provider.StreamSQLTimer); ok {
		return m.StreamSQLTime()
	}
	return 0
}
