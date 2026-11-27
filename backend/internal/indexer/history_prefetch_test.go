package indexer

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// prefetchSource adds the SuccessorChainSource capability to the proof
// tracking fixture. OpenSuccessor runs on the prefetch goroutine.
type prefetchSource struct {
	*proofTrackingSource
	mu         sync.Mutex
	successors []*successorStream
	opened     []provider.Checkpoint
	prevs      []provider.ChainStream
	openErr    error
}

func (s *prefetchSource) OpenSuccessor(_ context.Context, cp provider.Checkpoint, prev provider.ChainStream) (provider.ChainStream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opened = append(s.opened, cp)
	s.prevs = append(s.prevs, prev)
	if s.openErr != nil {
		return nil, s.openErr
	}
	if len(s.successors) == 0 {
		return nil, errors.New("fixture has no successor stream")
	}
	st := s.successors[0]
	s.successors = s.successors[1:]
	return st, nil
}

func (s *prefetchSource) openedSuccessors() ([]provider.Checkpoint, []provider.ChainStream) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]provider.Checkpoint(nil), s.opened...), append([]provider.ChainStream(nil), s.prevs...)
}

// waitParkedPrefetch waits until the parked prefetch, if any, has finished.
func waitParkedPrefetch(t *testing.T, e *Engine) {
	t.Helper()
	e.prefetch.mu.Lock()
	pf := e.prefetch.slot
	e.prefetch.mu.Unlock()
	if pf == nil {
		return
	}
	select {
	case <-pf.done:
	case <-time.After(10 * time.Second):
		t.Fatal("prefetch did not finish")
	}
}

// successorStream is a fixture successor: it records adoption and can hold
// Next until canceled.
type successorStream struct {
	*recordingNativeStream
	adopted []provider.Checkpoint
	hold    chan struct{}
}

func (s *successorStream) Next(ctx context.Context) (provider.ChainEvent, error) {
	if s.hold != nil {
		select {
		case <-s.hold:
		case <-ctx.Done():
			return provider.ChainEvent{}, ctx.Err()
		}
	}
	return s.recordingNativeStream.Next(ctx)
}

func (s *successorStream) AdoptFence(cp provider.Checkpoint) error {
	s.adopted = append(s.adopted, cp)
	return nil
}

// newPrefetchRig is a checkpoint rig whose source can prefetch, with the
// independent head far enough ahead that every fixture block is immutable.
func newPrefetchRig(t *testing.T, blocks int) (*checkpointRig, *prefetchSource) {
	t.Helper()
	r := newCheckpointRig(t, blocks)
	r.depth.Store(4 * provider.ImmutableSlots)
	src := &prefetchSource{proofTrackingSource: r.src}
	r.e.ChainSource = src
	r.e.observeIndependentTip(provider.Point{Slot: r.originals[len(r.originals)-1].Point.Slot + 4*provider.ImmutableSlots, Hash: strings.Repeat("c", 64)})
	t.Cleanup(r.e.Close)
	return r, src
}

func (r *checkpointRig) successor(after int, steps ...streamStep) *successorStream {
	return &successorStream{recordingNativeStream: r.stream(r.startPoint(after), true, steps...)}
}

func (r *checkpointRig) process(ctx context.Context) error {
	r.t.Helper()
	return r.e.Process(ctx, claimWork(r.t, r.e, Work{Kind: "chain-discover"}))
}

// The successor streamed during pull 1's proof and commit becomes pull 2's
// input: no second open, the same SQL effects and acknowledgement as an
// ordinary reused-proof pull, under pull 2's own fence and final proof.
func TestNativePrefetchFeedsNextDiscoveryPull(t *testing.T) {
	snapshots := map[string]string{}
	t.Run("prefetch", func(t *testing.T) {
		traces := captureTraces(t)
		r, src := newPrefetchRig(t, 3)
		next := r.successor(1, fwd(1))
		src.successors = append(src.successors, next)
		first := r.stream(r.startPoint(0), true, fwd(0))
		if err := r.pull(first); err != nil {
			t.Fatal(err)
		}
		waitParkedPrefetch(t, r.e)
		opened, prevs := src.openedSuccessors()
		if len(opened) != 1 || *opened[0].Point != r.originals[0].Point || opened[0].Height != r.originals[0].Height || opened[0].CoveredSlot != r.originals[0].Point.Slot || prevs[0] != provider.ChainStream(first) {
			t.Fatalf("successor opened at %+v from %v", opened, prevs)
		}
		sessionsBefore := r.sessions.Load()
		if err := r.process(r.ctx); err != nil {
			t.Fatal(err)
		}
		r.wantOpens("proved")
		if r.sessions.Load() != sessionsBefore+1 {
			t.Fatal("prefetched pull skipped or repeated its final independent proof", r.sessions.Load()-sessionsBefore)
		}
		if r.cursorHeight() != r.decoded[1].Height || len(next.acks) != 1 || len(next.adopted) != 1 {
			t.Fatal("prefetched pull did not commit, adopt and acknowledge", r.cursorHeight(), next.acks, next.adopted)
		}
		if next.adopted[0].Fence == opened[0].Fence || next.acks[0].Fence != next.adopted[0].Fence {
			t.Fatal("acknowledged under the producing job's fence", next.adopted[0].Fence, next.acks[0].Fence)
		}
		lines := traces.lines(t)
		if len(lines) != 2 || lines[0]["prefetch_next"] != "started" || lines[1]["prefetch"] != "used" || lines[1]["checkpoint_proof"] != "reused" {
			t.Fatalf("traces %v", lines)
		}
		snapshots["prefetch"] = r.commitSnapshot(next.acks)
	})
	// The same two pulls without the capability: an ordinary reused-proof open.
	t.Run("ordinary", func(t *testing.T) {
		r := newCheckpointRig(t, 3)
		r.depth.Store(4 * provider.ImmutableSlots)
		if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
			t.Fatal(err)
		}
		second := r.stream(r.startPoint(1), true, fwd(1))
		if err := r.pull(second); err != nil {
			t.Fatal(err)
		}
		r.wantOpens("proved", "reused")
		snapshots["ordinary"] = r.commitSnapshot(second.acks)
	})
	if snapshots["prefetch"] == "" && snapshots["ordinary"] == "" {
		t.Skip("database fixtures skipped")
	}
	if snapshots["prefetch"] == "" || snapshots["prefetch"] != snapshots["ordinary"] {
		t.Fatalf("prefetch changed SQL or ack:\n prefetched: %s\n ordinary:   %s", snapshots["prefetch"], snapshots["ordinary"])
	}
}

// Without a reusable retained proof of its exact start, a prefetch is never
// used; the pull opens and proves normally.
func TestNativePrefetchNeedsReusableProof(t *testing.T) {
	traces := captureTraces(t)
	r, src := newPrefetchRig(t, 3)
	next := r.successor(1, fwd(1))
	src.successors = append(src.successors, next)
	if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
		t.Fatal(err)
	}
	// A different view of the source lease makes the retained proof ineligible.
	if err := r.pullWith(context.Background(), r.stream(r.startPoint(1), true, fwd(1))); err != nil {
		t.Fatal(err)
	}
	r.wantOpens("proved", "proved")
	if len(next.acks) != 0 || len(next.adopted) != 0 || !next.closed {
		t.Fatal("unused prefetch was adopted, acknowledged or left open", next.acks, next.adopted, next.closed)
	}
	lines := traces.lines(t)
	if len(lines) != 2 || lines[1]["prefetch"] != "discarded:no_proof" {
		t.Fatalf("traces %v", lines)
	}
}

// A failed final proof of the producing pull discards its prefetch, which the
// next pull never sees.
func TestNativePrefetchDroppedWhenProducerFails(t *testing.T) {
	traces := captureTraces(t)
	r, src := newPrefetchRig(t, 3)
	next := r.successor(1, fwd(1))
	src.successors = append(src.successors, next)
	r.mode = func(session int32) string {
		if session == 1 {
			return "rejected"
		}
		return "valid"
	}
	if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err == nil {
		t.Fatal("rejected proof committed")
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		if opened, _ := src.openedSuccessors(); len(opened) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("prefetch did not start before the proof")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
		t.Fatal(err)
	}
	r.wantOpens("proved", "proved")
	if len(next.adopted) != 0 || r.cursorHeight() != r.decoded[0].Height {
		t.Fatal("prefetch of a failed pull was used")
	}
	for _, line := range traces.lines(t) {
		if line["prefetch"] != nil {
			t.Fatalf("dropped prefetch reached a later pull: %v", line)
		}
	}
}

// Close cancels an in-flight prefetch, waits for its provider session to
// close, and frees the native stream turn.
func TestNativePrefetchCloseCancelsInFlightStream(t *testing.T) {
	r, src := newPrefetchRig(t, 3)
	next := r.successor(1, fwd(1))
	next.hold = make(chan struct{})
	src.successors = append(src.successors, next)
	if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.e.tryTakeSourceTurn(); ok {
		t.Fatal("prefetch did not hold the native stream turn")
	}
	done := make(chan struct{})
	go func() { r.e.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not cancel the in-flight prefetch")
	}
	if !next.closed {
		t.Fatal("prefetch session left open")
	}
	release, ok := r.e.tryTakeSourceTurn()
	if !ok {
		t.Fatal("native stream turn not released")
	}
	release()
}

// The producing pull never waits for, or fails because of, its prefetch.
func TestNativePrefetchErrorNeverFailsProducer(t *testing.T) {
	traces := captureTraces(t)
	r, src := newPrefetchRig(t, 3)
	src.openErr = errors.Join(provider.ErrChainSourceThrottled, provider.AdmissionError{RetryAfter: 30 * time.Second})
	if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
		t.Fatal("prefetch error failed the producing pull", err)
	}
	if err := r.pull(r.stream(r.startPoint(1), true, fwd(1))); err != nil {
		t.Fatal(err)
	}
	r.wantOpens("proved", "reused")
	lines := traces.lines(t)
	if len(lines) != 2 || lines[1]["prefetch"] != "discarded:error" || r.cursorHeight() != r.decoded[1].Height {
		t.Fatalf("traces %v", lines)
	}
}

func TestNativePrefetchStartSkips(t *testing.T) {
	r, _ := newPrefetchRig(t, 3)
	cp := provider.Checkpoint{Network: "mainnet", Height: r.decoded[0].Height - 1, Point: &provider.Point{Slot: r.decoded[0].Slot - 1, Hash: r.decoded[0].Ancestor}, Fence: provider.Fence{JobID: "j", Token: 1}}
	pull := historyPull{blocks: r.decoded[:1]}
	prev := r.stream(r.startPoint(0), true, fwd(0))
	if got := r.e.startNativePrefetch(context.Background(), cp, pull, prev); got != "skipped:no_lease" {
		t.Fatal(got)
	}
	rolled := pull
	rolled.rolledBack = true
	if got := r.e.startNativePrefetch(r.ctx, cp, rolled, prev); got != "skipped:candidate" {
		t.Fatal(got)
	}
	release, ok := r.e.tryTakeSourceTurn()
	if !ok {
		t.Fatal("turn busy")
	}
	if got := r.e.startNativePrefetch(r.ctx, cp, pull, prev); got != "skipped:turn_busy" {
		t.Fatal(got)
	}
	release()
	near := &Engine{DB: r.e.DB, ChainSource: r.e.ChainSource}
	near.observeIndependentTip(provider.Point{Slot: r.decoded[0].Slot + provider.ImmutableSlots - 1})
	if got := near.startNativePrefetch(r.ctx, cp, pull, prev); got != "skipped:not_immutable" {
		t.Fatal(got)
	}
	tight := &Engine{DB: r.e.DB, ChainSource: r.e.ChainSource, Provider: &provider.Client{}}
	tight.Provider.Config.ProviderAdmission.QueueWait = 2 * time.Second
	tight.observeIndependentTip(provider.Point{Slot: r.decoded[0].Slot + 4*provider.ImmutableSlots})
	if got := tight.startNativePrefetch(r.ctx, cp, pull, prev); got != "skipped:grace" {
		t.Fatal(got)
	}
	plain := &Engine{DB: r.e.DB, ChainSource: &proofTrackingSource{}}
	if got := plain.startNativePrefetch(r.ctx, cp, pull, prev); got != "" {
		t.Fatal(got)
	}
	if r.e.takeNativePrefetch() != nil {
		t.Fatal("a skipped prefetch was parked")
	}
}

// Each consumption condition discards with its own reason.
func TestNativePrefetchConsumeConditions(t *testing.T) {
	lease := &store.WorkerLease{Name: "chain-source:mainnet", Owner: "owner-a", Token: 3}
	ctx := store.WithWorkerLease(context.Background(), lease)
	start := provider.Point{Slot: 100, Hash: strings.Repeat("a", 64)}
	watch := strings.Repeat("b", 64)
	cp := provider.Checkpoint{Network: "mainnet", WatchHash: watch, Height: 10, Point: &start, CoveredSlot: 100, Fence: provider.Fence{JobID: "next", Token: 2}}
	proof := provider.CheckpointProof{Point: start, Height: 10, Tip: provider.Point{Slot: 100 + provider.ImmutableSlots}}
	ok := func() (*nativePrefetch, *successorStream) {
		s := &successorStream{recordingNativeStream: &recordingNativeStream{}}
		s.closed = true
		pf := &nativePrefetch{cp: provider.Checkpoint{Network: "mainnet", WatchHash: watch, Height: 10, Point: &start, CoveredSlot: 100, Fence: provider.Fence{JobID: "producer", Token: 1}},
			leaseName: lease.Name, leaseOwner: lease.Owner, leaseToken: lease.Token, deadline: time.Now().Add(time.Second), done: make(chan struct{}),
			pull: historyPull{blocks: []Block{{Height: 11}}}, stream: s}
		pf.cancel = func() {}
		close(pf.done)
		return pf, s
	}
	type tc struct {
		mutate   func(pf *nativePrefetch, cp *provider.Checkpoint, proof *provider.CheckpointProof, reusable *bool, blocks *[]Block)
		want     string
		adoption bool
	}
	cases := map[string]tc{
		"used": {mutate: func(*nativePrefetch, *provider.Checkpoint, *provider.CheckpointProof, *bool, *[]Block) {}, want: "used", adoption: true},
		"bootstrap": {mutate: func(_ *nativePrefetch, _ *provider.Checkpoint, _ *provider.CheckpointProof, _ *bool, b *[]Block) {
			*b = []Block{{}}
		}, want: "discarded:other_pull"},
		"no proof": {mutate: func(_ *nativePrefetch, _ *provider.Checkpoint, _ *provider.CheckpointProof, r *bool, _ *[]Block) {
			*r = false
		}, want: "discarded:no_proof"},
		"lease": {mutate: func(pf *nativePrefetch, _ *provider.Checkpoint, _ *provider.CheckpointProof, _ *bool, _ *[]Block) {
			pf.leaseToken = 4
		}, want: "discarded:lease"},
		"start": {mutate: func(pf *nativePrefetch, _ *provider.Checkpoint, _ *provider.CheckpointProof, _ *bool, _ *[]Block) {
			pf.cp.Height = 9
		}, want: "discarded:start"},
		"proof point": {mutate: func(_ *nativePrefetch, _ *provider.Checkpoint, p *provider.CheckpointProof, _ *bool, _ *[]Block) {
			p.Point = provider.Point{Slot: 99, Hash: start.Hash}
		}, want: "discarded:start"},
		"covered": {mutate: func(_ *nativePrefetch, c *provider.Checkpoint, _ *provider.CheckpointProof, _ *bool, _ *[]Block) {
			c.CoveredSlot = 101
		}, want: "discarded:checkpoint"},
		"watch": {mutate: func(_ *nativePrefetch, c *provider.Checkpoint, _ *provider.CheckpointProof, _ *bool, _ *[]Block) {
			c.WatchHash = strings.Repeat("c", 64)
		}, want: "discarded:checkpoint"},
		"error": {mutate: func(pf *nativePrefetch, _ *provider.Checkpoint, _ *provider.CheckpointProof, _ *bool, _ *[]Block) {
			pf.err = provider.ErrChainSourceYield
		}, want: "discarded:error"},
		// A prefetch that finished before its consumer arrived is used, or
		// discarded as an error, never relabeled as a timeout.
		"finished after deadline": {mutate: func(pf *nativePrefetch, _ *provider.Checkpoint, _ *provider.CheckpointProof, _ *bool, _ *[]Block) {
			pf.deadline = time.Now().Add(-time.Second)
		}, want: "used", adoption: true},
		"error after deadline": {mutate: func(pf *nativePrefetch, _ *provider.Checkpoint, _ *provider.CheckpointProof, _ *bool, _ *[]Block) {
			pf.deadline = time.Now().Add(-time.Second)
			pf.err = provider.AdmissionError{RetryAfter: time.Second}
		}, want: "discarded:error"},
		"timeout": {mutate: func(pf *nativePrefetch, _ *provider.Checkpoint, _ *provider.CheckpointProof, _ *bool, _ *[]Block) {
			done := make(chan struct{})
			pf.done, pf.deadline = done, time.Now().Add(-time.Second)
			pf.cancel = func() { close(done) }
		}, want: "discarded:timeout"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			pf, s := ok()
			cp, proof, reusable, blocks := cp, proof, true, []Block(nil)
			c.mutate(pf, &cp, &proof, &reusable, &blocks)
			e := &Engine{}
			tr := newHistoryPullTrace("native")
			pull, stream, got := e.consumeNativePrefetch(ctx, pf, cp, blocks, nativeDiscoveryUnits, nil, proof, reusable, tr)
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
			if name == "error after deadline" && tr.prefetchError != "admission" {
				t.Fatalf("prefetch error class %q", tr.prefetchError)
			}
			if c.adoption != (len(s.adopted) == 1) || c.adoption != (stream != nil) || c.adoption != (len(pull.blocks) == 1) {
				t.Fatal("adoption or result does not match outcome", s.adopted, stream, pull.blocks)
			}
			if c.adoption && s.adopted[0].Fence != cp.Fence {
				t.Fatal("adopted fence", s.adopted[0].Fence)
			}
		})
	}
}

// The producing pull released the same UTxO RPC port just before the prefetch
// asks for it, and a released port stays closed for the reconnect grace. The
// prefetch's session wait must outlast that grace, within the queue wait.
func TestNativePrefetchSessionWaitCoversReconnectGrace(t *testing.T) {
	for _, c := range []struct {
		grace, queue, want time.Duration
	}{
		{0, 0, 3 * time.Second},
		{2 * time.Second, 12 * time.Second, 3 * time.Second},
		{5 * time.Second, 12 * time.Second, 6 * time.Second},
		{5 * time.Second, 4 * time.Second, 4 * time.Second},
	} {
		e := &Engine{Provider: &provider.Client{}}
		e.Provider.Config.ProviderAdmission.ReconnectGrace = c.grace
		e.Provider.Config.ProviderAdmission.QueueWait = c.queue
		if got := e.prefetchSessionWait(); got != c.want {
			t.Fatalf("grace %v queue %v: wait %v, want %v", c.grace, c.queue, got, c.want)
		}
	}
}
