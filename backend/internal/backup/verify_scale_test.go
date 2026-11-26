package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/objectstore"
)

// One in scaleNewEvery references is new; the rest are pinned by earlier backups.
const scaleNewEvery = 200
const scaleHeadLatency = time.Millisecond

type scaleStats struct {
	Refs, New, Verified, Cycle, Slice int
	PeakInFlight                      int32
	MergeSeconds, VerifySeconds       float64
	PeakGoBytes                       uint64
}

// scalePins lists every reference except the new ones (i % scaleNewEvery == 0).
func scalePins(n int) func(int) (pinRow, bool) {
	return func(j int) (pinRow, bool) {
		i := j/(scaleNewEvery-1)*scaleNewEvery + j%(scaleNewEvery-1) + 1
		return pinRow{l: synthRef(i)}, i < n
	}
}

// runVerificationScale writes n synthetic references into segments, then runs
// the pre-dump verification pass twice over the same pins: once with free HEADs
// (the merge's own cost) and once with HEADs of scaleHeadLatency each.
func runVerificationScale(n, slice int) (scaleStats, error) {
	ctx := context.Background()
	const id = "7d1c7e4a-3c55-4f5e-9d61-0b8a4f1e2c33"
	objects := &synthObjects{segs: map[string]synthSegment{}, small: map[string][]byte{}}
	m, err := writeReferences(ctx, &fakeTx{refs: func(i int) (fakeRef, bool) { return fakeRef{l: synthRef(i)}, i < n }}, newSegmentWriter(ctx, objects, "test-backups", "database/2026-11-27/"+id, Options{}))
	if err != nil {
		return scaleStats{}, err
	}
	s := newSweep(n, slice, time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC))
	stats := scaleStats{Refs: m.count, Cycle: int(s.cycle), Slice: slice}
	free, err := verifyPass(ctx, &fakeTx{pins: scalePins(n)}, objects, m, id, s, okVerify, nil)
	if err != nil {
		return stats, err
	}
	stats.MergeSeconds = free.seconds
	var active atomic.Int32
	head := func(context.Context, objectstore.Locator) error {
		now := active.Add(1)
		for p := stats.peak(); now > p && !atomic.CompareAndSwapInt32(&stats.PeakInFlight, p, now); p = stats.peak() {
		}
		time.Sleep(scaleHeadLatency)
		active.Add(-1)
		return nil
	}
	timed, err := verifyPass(ctx, &fakeTx{pins: scalePins(n)}, objects, m, id, s, head, nil)
	if err != nil {
		return stats, err
	}
	if timed.verified != free.verified || timed.newReferences != free.newReferences {
		return stats, fmt.Errorf("passes disagree: %+v %+v", free, timed)
	}
	stats.New, stats.Verified, stats.VerifySeconds = timed.newReferences, timed.verified, timed.seconds
	return stats, nil
}

func (s *scaleStats) peak() int32 { return atomic.LoadInt32(&s.PeakInFlight) }

// TestVerificationBoundedAtScale is #306's acceptance proof: past the v1
// 150,000 cap, at 1M and 2M references, one run's HEADs stay at the new
// references plus one slice of at most sweepSliceReferences, at most 32 run at
// once, the pass stays within #305's 200 MiB, and its time is the merge plus
// the bounded HEADs. Each size runs in a fresh child process.
func TestVerificationBoundedAtScale(t *testing.T) {
	if os.Getenv("BACKUP_VERIFY_CHILD") == "1" {
		n, _ := strconv.Atoi(os.Getenv("BACKUP_VERIFY_REFS"))
		slice, _ := strconv.Atoi(os.Getenv("BACKUP_VERIFY_SLICE"))
		var peak atomic.Uint64
		stop, sampled := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(sampled)
			var ms runtime.MemStats
			for {
				runtime.ReadMemStats(&ms)
				if v := ms.Sys - ms.HeapReleased; v > peak.Load() {
					peak.Store(v)
				}
				select {
				case <-stop:
					return
				case <-time.After(2 * time.Millisecond):
				}
			}
		}()
		stats, err := runVerificationScale(n, slice)
		close(stop)
		<-sampled
		if err != nil {
			fmt.Println("scale error:", err)
			os.Exit(2)
		}
		stats.PeakGoBytes = peak.Load()
		out, _ := json.Marshal(stats)
		fmt.Printf("SCALE %s\n", out)
		return
	}
	if testing.Short() {
		t.Skip("1M/2M-reference verification proof skipped in -short")
	}
	// Under the race detector the sizes and the slice shrink tenfold, keeping
	// the same cycles.
	scale := 1
	if raceDetector {
		scale = 10
	}
	slice := sweepSliceReferences / scale
	var verified []int
	for _, n := range []int{1_000_000 / scale, 2_000_000 / scale} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestVerificationBoundedAtScale$", "-test.count=1")
		cmd.Env = append(os.Environ(), "BACKUP_VERIFY_CHILD=1", "BACKUP_VERIFY_REFS="+strconv.Itoa(n), "BACKUP_VERIFY_SLICE="+strconv.Itoa(slice))
		out, err := cmd.CombinedOutput()
		_, line, found := bytes.Cut(out, []byte("SCALE "))
		if err != nil || !found {
			t.Fatalf("child failed: %v\n%s", err, out)
		}
		line, _, _ = bytes.Cut(line, []byte("\n"))
		var s scaleStats
		if err = json.Unmarshal(line, &s); err != nil {
			t.Fatal(err)
		}
		perCycle := (n + s.Cycle - 1) / s.Cycle
		headSeconds := float64(s.Verified) / ReferenceConcurrency * scaleHeadLatency.Seconds()
		t.Logf("%d references: cycle %d days, %d new, %d HEADs (slice ~%d), peak %d in flight, merge %.1fs, pass %.1fs (HEAD floor %.1fs), peak Go %.1f MiB",
			n, s.Cycle, s.New, s.Verified, perCycle, s.PeakInFlight, s.MergeSeconds, s.VerifySeconds, headSeconds, float64(s.PeakGoBytes)/(1<<20))
		switch {
		case s.Refs != n || s.New != (n+scaleNewEvery-1)/scaleNewEvery:
			t.Fatal("counts", s)
		case perCycle > slice || s.Cycle != int(newSweep(n, slice, time.Time{}).cycle) || s.Cycle < 2:
			t.Fatal("cycle", s)
		// The slice is a hash partition: allow 2% over N/K.
		case s.Verified > s.New+perCycle*102/100 || s.Verified < perCycle*98/100:
			t.Fatal("HEADs per run not bounded by new + slice", s)
		// Never above 32. Without the race detector the merge outpaces the HEADs
		// and fills every slot; under it the merge is the bottleneck.
		case s.PeakInFlight > ReferenceConcurrency || s.PeakInFlight < 2 || !raceDetector && s.PeakInFlight != ReferenceConcurrency:
			t.Fatal("in-flight HEADs", s)
		case s.PeakGoBytes == 0 || s.PeakGoBytes > memoryBudget:
			t.Fatal("verification exceeds 200 MiB", s)
		case s.VerifySeconds > s.MergeSeconds+headSeconds*1.5+1:
			t.Fatal("pass slower than the merge plus bounded HEADs", s)
		}
		verified = append(verified, s.Verified)
	}
	// Doubling the references leaves one run's HEADs about the same.
	if verified[1] > verified[0]*115/100 {
		t.Fatal("HEADs grew with the reference count", verified)
	}
}
