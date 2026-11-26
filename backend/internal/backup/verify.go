package backup

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/benelferink/nft-market/backend/internal/objectstore"
)

// Bounded source verification (#306). Before the dump, every reference no
// complete backup pins yet is HEAD-checked, plus a rotating slice of the rest.
// While the snapshot has at most sweepSliceReferences references the slice is
// all of them, so every run HEADs every reference. Above that, the cycle K is
// the smallest power of two with ceil(N/K) <= sweepSliceReferences, and day D
// HEADs the references whose hash is D mod K: every pinned version is HEADed
// within K consecutive daily runs, so per-run work stays at the slice size.
// Slots nest (low hash bits), so while K changes as N grows or shrinks, no gap
// exceeds the larger of the two cycles.

// ReferenceConcurrency is the number of HEADs in flight. The source stores
// must allow as many connections per host: S3 serves one request per HTTP/1.1
// connection, so objectstore.Open's default 4 would cap it at 4.
const ReferenceConcurrency = 32

// sweepSliceReferences bounds the swept HEADs of one run. Tune it from the
// receipt's verifySeconds against verifyBudget.
const sweepSliceReferences = 250_000

// verifyBudget is the share of the 45-minute deadline the verification pass is
// expected to use. Exceeding it only warns: integrity is unchanged, and the
// deadline still fails the run closed.
var verifyBudget = 10 * time.Minute // a var only so tests can shorten it

var errVerification = errors.New("pinned source object verification failed")

// sweep selects the references one run HEADs besides the new ones.
type sweep struct{ cycle, slot uint64 }

// fullSweep HEADs every reference (qualification runs and small snapshots).
var fullSweep = sweep{cycle: 1}

// newSweep sizes the cycle for n references and picks day's slot. slice <= 0
// uses sweepSliceReferences.
func newSweep(n, slice int, day time.Time) sweep {
	if slice <= 0 {
		slice = sweepSliceReferences
	}
	k := uint64(1)
	for uint64(n) > k*uint64(slice) {
		k <<= 1
	}
	return sweep{cycle: k, slot: uint64(day.Unix()/86400) & (k - 1)}
}

func (s sweep) selected(l objectstore.Locator) bool {
	return s.cycle == 1 || referenceHash(l)&(s.cycle-1) == s.slot
}

// referenceHash is the first 8 bytes, big-endian, of
// sha256(bucket 0x00 key 0x00 versionId). It depends only on the version's
// identity, so a version keeps its slot for as long as the cycle is unchanged,
// and doubling the cycle splits each slot in two.
func referenceHash(l objectstore.Locator) uint64 {
	b := make([]byte, 0, len(l.Bucket)+len(l.Key)+len(l.VersionID)+2)
	b = append(append(append(append(append(b, l.Bucket...), 0), l.Key...), 0), l.VersionID...)
	sum := sha256.Sum256(b)
	return binary.BigEndian.Uint64(sum[:8])
}

// headPool runs HEADs with bounded concurrency. The first failure cancels the
// rest; wait reports it, or the parent context's end, as errVerification.
type headPool struct {
	ctx     context.Context
	cancel  context.CancelFunc
	verify  func(context.Context, objectstore.Locator) error
	sem     chan struct{}
	wg      sync.WaitGroup
	failed  atomic.Bool
	started int
}

func newHeadPool(ctx context.Context, verify func(context.Context, objectstore.Locator) error) *headPool {
	ctx, cancel := context.WithCancel(ctx)
	return &headPool{ctx: ctx, cancel: cancel, verify: verify, sem: make(chan struct{}, ReferenceConcurrency)}
}

// submit starts one HEAD once a slot is free. It fails without starting one
// when there is no verifier, a HEAD already failed or the context ended.
func (p *headPool) submit(l objectstore.Locator) error {
	if p.verify == nil {
		p.failed.Store(true)
		return errVerification
	}
	select {
	case p.sem <- struct{}{}:
	case <-p.ctx.Done():
		return errVerification
	}
	if p.ctx.Err() != nil {
		<-p.sem
		return errVerification
	}
	p.started++
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer func() { <-p.sem }()
		if p.verify(p.ctx, l) != nil {
			p.failed.Store(true)
			p.cancel()
		}
	}()
	return nil
}

func (p *headPool) wait() error {
	p.wg.Wait()
	failed := p.failed.Load() || p.ctx.Err() != nil
	p.cancel()
	if failed {
		return errVerification
	}
	return nil
}

type verifyStats struct {
	newReferences, verified int
	seconds                 float64
}

// verifyPass is the pre-dump merge of the authenticated references m with the
// complete pins: it counts the references no complete backup pins yet and
// HEADs each of them plus s's slice, failing closed on a pin conflict or any
// HEAD. warn (optional) is told once if the pass outlasts verifyBudget.
func verifyPass(ctx context.Context, tx sqlTx, objects Objects, m manifestRecord, id string, s sweep, verify func(context.Context, objectstore.Locator) error, warn func(string)) (verifyStats, error) {
	start := time.Now()
	var stats verifyStats
	// Fail closed up front: with a sweep slot that misses every pinned
	// reference, no HEAD would otherwise reveal a missing verifier.
	if verify == nil && m.count > 0 {
		return stats, errVerification
	}
	pool := newHeadPool(ctx, verify)
	warned, merged := false, 0
	budget := func() {
		if !warned && warn != nil && time.Since(start) > verifyBudget {
			warned = true
			warn(fmt.Sprintf("source verification exceeded its %s budget: %d HEADs started, %d of %d references merged, %d new, sweep cycle %d days", verifyBudget, pool.started, merged, m.count, stats.newReferences, s.cycle))
		}
	}
	err := mergePins(ctx, tx, objects, m, id, func(l objectstore.Locator, match pinMatch) error {
		// Stop merging as soon as any HEAD has failed.
		if pool.ctx.Err() != nil {
			return errVerification
		}
		merged++
		if !match.pinned {
			stats.newReferences++
		}
		if !match.pinned || s.selected(l) {
			if err := pool.submit(l); err != nil {
				return err
			}
			stats.verified++
		}
		budget()
		return nil
	})
	// Always drain the pool, so no HEAD outlives the pass.
	waitErr := pool.wait()
	stats.seconds = math.Round(time.Since(start).Seconds()*10) / 10
	budget()
	if err == nil {
		err = waitErr
	}
	return stats, err
}
