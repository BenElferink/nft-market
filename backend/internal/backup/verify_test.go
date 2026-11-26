package backup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/objectstore"
)

func TestSweepCycleGrowsInPowersOfTwo(t *testing.T) {
	day := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ n, slice, cycle int }{
		{0, 0, 1}, {1, 0, 1}, {106_000, 0, 1}, {sweepSliceReferences, 0, 1}, {sweepSliceReferences + 1, 0, 2},
		{1_000_000, 0, 4}, {1_000_001, 0, 8}, {2_000_000, 0, 8}, {maxReferencesV2, 0, 64},
		{10, 3, 4}, {12, 3, 4}, {13, 3, 8},
	} {
		s := newSweep(tc.n, tc.slice, day)
		slice := tc.slice
		if slice == 0 {
			slice = sweepSliceReferences
		}
		if s.cycle != uint64(tc.cycle) || (tc.n+tc.cycle-1)/tc.cycle > slice || s.slot != uint64(day.Unix()/86400)%s.cycle {
			t.Fatal("cycle", tc, s)
		}
	}
	if !fullSweep.selected(v2Ref(1)) || newSweep(5, 0, day) != fullSweep {
		t.Fatal("a small snapshot must select every reference")
	}
}

// Every version is HEADed within one cycle at a fixed cycle, and within the
// larger cycle across a doubling or halving. Slices are near N/K.
func TestSweepCoversEveryVersion(t *testing.T) {
	const n, slice = 16_000, 1_000
	refs := make([]objectstore.Locator, n+1)
	for i := range refs {
		refs[i] = synthRef(i)
	}
	day0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	last := make([]int, len(refs))
	for i := range last {
		last[i] = -1
	}
	maxGap := 0
	visit := func(d, count int) {
		s := newSweep(count, slice, day0.AddDate(0, 0, d))
		picked := 0
		for i := range count {
			if !s.selected(refs[i]) {
				continue
			}
			picked++
			if last[i] >= 0 && d-last[i] > maxGap {
				maxGap = d - last[i]
			}
			last[i] = d
		}
		if want := count / int(s.cycle); picked < want*85/100 || picked > want*115/100 {
			t.Fatal("slice size", d, picked, want)
		}
	}
	// Two full cycles at K = 16: each reference is picked exactly once per cycle.
	for d := range 32 {
		visit(d, n)
	}
	for i := range n {
		if last[i] < 16 {
			t.Fatal("reference not swept in its cycle", i)
		}
	}
	if maxGap != 16 {
		t.Fatal("fixed-cycle gap", maxGap)
	}
	// One more reference doubles K to 32. Slots nest, so even across the
	// doubling no gap exceeds the new cycle.
	maxGap = 0
	for d := 32; d < 32+64; d++ {
		visit(d, n+1)
	}
	if maxGap != 32 {
		t.Fatal("doubling gap", maxGap)
	}
	// Shrinking back to K = 16 keeps every gap within the larger cycle.
	maxGap = 0
	for d := 96; d < 96+32; d++ {
		visit(d, n)
	}
	if maxGap > 32 {
		t.Fatal("halving gap", maxGap)
	}
	for i := range n + 1 {
		if last[i] < 32+32 {
			t.Fatal("reference not swept after doubling", i)
		}
	}
}

// verifySet records which references a pass HEADs.
type verifySet struct {
	mu   sync.Mutex
	seen map[objectstore.Locator]bool
	fail objectstore.Locator
}

func (v *verifySet) verify(_ context.Context, l objectstore.Locator) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.seen == nil {
		v.seen = map[objectstore.Locator]bool{}
	}
	v.seen[l] = true
	if l == v.fail {
		return errors.New("missing")
	}
	return nil
}

// noSlot never matches a reference hash in these tests' small sets.
func noSlot(t *testing.T, refs ...objectstore.Locator) sweep {
	t.Helper()
	s := sweep{cycle: 1 << 40}
	for slot := uint64(0); ; slot++ {
		s.slot = slot
		ok := true
		for _, l := range refs {
			ok = ok && !s.selected(l)
		}
		if ok {
			return s
		}
	}
}

func TestVerifyPassHeadsNewAndSweptOnly(t *testing.T) {
	a, b, c, d := v2Ref(1), v2Ref(3), v2Ref(5), v2Ref(7)
	objects := &memoryObjects{}
	m := writeRecord(t, objects, a, b, c, d)
	pinned := func() *fakeTx { return &fakeTx{pins: pinRows(pinRow{l: b}, pinRow{l: d})} }
	// Full sweep: every reference, two of them new.
	v := &verifySet{}
	stats, err := verifyPass(context.Background(), pinned(), objects, m, v2ID, fullSweep, v.verify, nil)
	if err != nil || stats.newReferences != 2 || stats.verified != 4 || len(v.seen) != 4 {
		t.Fatal("full sweep", err, stats, v.seen)
	}
	// Empty slice: only the new references a and c.
	v = &verifySet{}
	stats, err = verifyPass(context.Background(), pinned(), objects, m, v2ID, noSlot(t, a, b, c, d), v.verify, nil)
	if err != nil || stats.newReferences != 2 || stats.verified != 2 || !v.seen[a] || !v.seen[c] || len(v.seen) != 2 {
		t.Fatal("new only", err, stats, v.seen)
	}
	// A slice holding b: a, b and c.
	s := sweep{cycle: 1 << 40, slot: referenceHash(b) & (1<<40 - 1)}
	v = &verifySet{}
	if stats, err = verifyPass(context.Background(), pinned(), objects, m, v2ID, s, v.verify, nil); err != nil || stats.verified != 3 || !v.seen[b] || v.seen[d] {
		t.Fatal("slice", err, stats, v.seen)
	}
	// A failed HEAD of a swept or a new reference fails the pass; an
	// unselected pinned reference is never HEADed.
	for _, fail := range []objectstore.Locator{a, b} {
		v = &verifySet{fail: fail}
		if _, err = verifyPass(context.Background(), pinned(), objects, m, v2ID, s, v.verify, nil); err == nil || err.Error() != "pinned source object verification failed" {
			t.Fatal("failed HEAD accepted", fail, err)
		}
	}
	v = &verifySet{fail: d}
	if _, err = verifyPass(context.Background(), pinned(), objects, m, v2ID, s, v.verify, nil); err != nil {
		t.Fatal("unselected reference HEADed", err)
	}
	// No verifier fails once any reference needs a HEAD; zero references pass.
	for _, s := range []sweep{fullSweep, noSlot(t, a, b, c, d)} {
		if _, err = verifyPass(context.Background(), &fakeTx{pins: pinRows(pinRow{l: a}, pinRow{l: b}, pinRow{l: c}, pinRow{l: d})}, objects, m, v2ID, s, nil, nil); err == nil {
			t.Fatal("references accepted without a verifier", s)
		}
	}
	// After a failed HEAD the merge stops at the next reference: later
	// segments are read only once the failed HEAD has cancelled the pool.
	line, _ := json.Marshal(a)
	oneObjects := &memoryObjects{}
	one, err := writeReferences(context.Background(), &fakeTx{refs: media(a, b, c, d)}, testWriter(oneObjects, Options{segmentBytes: len(line) + 1}))
	if err != nil || len(one.segments) != 4 {
		t.Fatal("need one reference per segment", err, len(one.segments))
	}
	failed := make(chan context.Context, 1)
	gate := &gatedObjects{Objects: oneObjects, first: one.segments[0].Key, failed: failed}
	failFirst := func(ctx context.Context, l objectstore.Locator) error {
		if l == a {
			failed <- ctx
		}
		return errors.New("missing")
	}
	tx := pinned()
	if _, err = verifyPass(context.Background(), tx, gate, one, v2ID, fullSweep, failFirst, nil); err == nil || err.Error() != "pinned source object verification failed" || tx.closes != 0 || gate.after != 1 {
		t.Fatal("merge continued past a failed HEAD", err, tx.closes, gate.after)
	}
	if _, err = verifyPass(context.Background(), &fakeTx{}, objects, writeRecord(t, &memoryObjects{}), v2ID, fullSweep, nil, nil); err != nil {
		t.Fatal("zero references", err)
	}
	// A pin conflict still fails closed, after draining any HEADs.
	other := c
	other.SHA256 = strings.Repeat("e", 64)
	if _, err = verifyPass(context.Background(), &fakeTx{pins: pinRows(pinRow{l: other})}, objects, m, v2ID, fullSweep, (&verifySet{}).verify, nil); !errors.Is(err, errConflictingPin) {
		t.Fatal("conflict", err)
	}
}

func TestVerifyPassWarnsOverBudget(t *testing.T) {
	saved := verifyBudget
	defer func() { verifyBudget = saved }()
	verifyBudget = time.Millisecond
	objects := &memoryObjects{}
	m := writeRecord(t, objects, v2Ref(1), v2Ref(3))
	var warnings []string
	slow := func(context.Context, objectstore.Locator) error { time.Sleep(5 * time.Millisecond); return nil }
	stats, err := verifyPass(context.Background(), &fakeTx{}, objects, m, v2ID, fullSweep, slow, func(s string) { warnings = append(warnings, s) })
	if err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "exceeded its 1ms budget") || stats.verified != 2 {
		t.Fatal("budget warning", err, warnings, stats)
	}
	verifyBudget = time.Hour
	warnings = nil
	if _, err = verifyPass(context.Background(), &fakeTx{}, objects, m, v2ID, fullSweep, okVerify, func(s string) { warnings = append(warnings, s) }); err != nil || warnings != nil {
		t.Fatal("warning within budget", err, warnings)
	}
}

func TestResultVerificationFieldsPrintZero(t *testing.T) {
	seconds, verified := 0.0, 0
	raw, err := json.Marshal(Result{VerifySeconds: &seconds, VerifiedReferences: &verified, SweepCycleDays: 1})
	if err != nil || !strings.Contains(string(raw), `"verifySeconds":0,"verifiedReferences":0,"sweepCycleDays":1`) {
		t.Fatal(string(raw), err)
	}
}

// gatedObjects holds every segment after the first until the failing HEAD's
// pool context is cancelled, so the merge's reaction to it is deterministic.
type gatedObjects struct {
	Objects
	first  string
	failed chan context.Context
	after  int
}

func (g *gatedObjects) Copy(ctx context.Context, l objectstore.Locator, w io.Writer) error {
	if l.Key != g.first {
		g.after++
		<-(<-g.failed).Done()
	}
	return g.Objects.Copy(ctx, l, w)
}
