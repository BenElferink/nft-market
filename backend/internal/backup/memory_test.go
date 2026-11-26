package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
)

const memoryReferences = 1_000_000
const memoryBudget = 200 << 20

// synthRef is a production-shaped media reference (about 290 bytes per line,
// against about 282 observed); i orders the keys.
func synthRef(i int) objectstore.Locator {
	return objectstore.Locator{Bucket: "aggro-media-374315430813-us-east-2", Key: fmt.Sprintf("cardano/%056x/banner/%032x", i, i), VersionID: fmt.Sprintf("%032x", i), SHA256: fmt.Sprintf("%064x", i), Size: int64(1 + i%5000000)}
}

type synthSegment struct {
	start, lines int
	sha          string
	size         int64
}

// synthObjects keeps only each segment's digest, size and first reference; Copy
// regenerates the bytes from synthRef and checks the digest after writing, as
// objectstore.Store does. Segment bytes never accumulate in memory or on disk.
type synthObjects struct {
	next  int
	segs  map[string]synthSegment
	small map[string][]byte
}

type lineHash struct {
	hash.Hash
	lines int
}

func (h *lineHash) Write(p []byte) (int, error) {
	h.lines += bytes.Count(p, []byte{'\n'})
	return h.Hash.Write(p)
}

func (s *synthObjects) Put(_ context.Context, key string, r io.ReadSeeker, size int64, sha, _ string) (objectstore.Locator, error) {
	h := &lineHash{Hash: sha256.New()}
	n, err := io.Copy(h, r)
	if err != nil || n != size || hex.EncodeToString(h.Sum(nil)) != sha {
		return objectstore.Locator{}, errors.New("synthetic upload mismatch")
	}
	s.segs[key] = synthSegment{start: s.next, lines: h.lines, sha: sha, size: n}
	s.next += h.lines
	return objectstore.Locator{Bucket: "test-backups", Key: key, VersionID: "synthetic", SHA256: sha, Size: n}, nil
}

func (s *synthObjects) PutBytes(_ context.Context, key string, b []byte, _ string) (objectstore.Locator, error) {
	s.small[key] = append([]byte{}, b...)
	sum := sha256.Sum256(b)
	return objectstore.Locator{Bucket: "test-backups", Key: key, VersionID: "synthetic", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(b))}, nil
}

func (s *synthObjects) Copy(_ context.Context, l objectstore.Locator, w io.Writer) error {
	seg, ok := s.segs[l.Key]
	if !ok {
		return errors.New("missing")
	}
	h := sha256.New()
	var n int64
	buf := make([]byte, 0, 64<<10)
	write := func() error {
		h.Write(buf)
		n += int64(len(buf))
		_, err := w.Write(buf)
		buf = buf[:0]
		return err
	}
	for i := seg.start; i < seg.start+seg.lines; i++ {
		line, _ := json.Marshal(synthRef(i))
		if buf = append(append(buf, line...), '\n'); len(buf) >= 60<<10 {
			if err := write(); err != nil {
				return err
			}
		}
	}
	if err := write(); err != nil {
		return err
	}
	if n != l.Size || hex.EncodeToString(h.Sum(nil)) != l.SHA256 {
		return errors.New("checksum")
	}
	return nil
}

type pipelineStats struct {
	PeakGoBytes, MaxRSSBytes                  uint64
	ManifestBytes, Segments, New, Added, Refs int
	Seconds                                   float64
}

// runReferencePipeline runs every reference step of a backup at n references:
// the sorted stream into segments with per-reference verification, the
// pre-dump pin merge, a manifest with 20 dump chunks, and the receipt's merge
// and batched pin inserts. Every second reference is already pinned twice.
func runReferencePipeline(n int) (pipelineStats, error) {
	ctx := context.Background()
	start := time.Now()
	const id = "7d1c7e4a-3c55-4f5e-9d61-0b8a4f1e2c33"
	dir := "database/2026-11-26/" + id
	objects := &synthObjects{segs: map[string]synthSegment{}, small: map[string][]byte{}}
	refs := func(i int) (fakeRef, bool) { return fakeRef{l: synthRef(i)}, i < n }
	pins := func(i int) (pinRow, bool) { return pinRow{l: synthRef(2 * (i / 2))}, 2*(i/2) < n }
	var stats pipelineStats
	m, err := writeReferences(ctx, &fakeTx{refs: refs}, newSegmentWriter(ctx, objects, "test-backups", dir, Options{VerifyReference: okVerify}))
	if err != nil {
		return stats, err
	}
	if err = mergePins(ctx, &fakeTx{pins: pins}, objects, m, id, func(_ objectstore.Locator, match pinMatch) error {
		if !match.pinned {
			stats.New++
		}
		return nil
	}); err != nil {
		return stats, err
	}
	manifest := ManifestV2{Version: 2, ID: id, DatabaseIdentity: baseline.Identity, SchemaChecksum: strings.Repeat("a", 64), SnapshotAt: time.Date(2026, 11, 26, 3, 0, 0, 0, time.UTC), Format: "postgresql-18-custom", DumpSHA256: strings.Repeat("b", 64), ReferenceSegments: m.segments, ReferenceCount: m.count, ReferencesSHA256: m.digest}
	for i := range 20 {
		manifest.Chunks = append(manifest.Chunks, objectstore.Locator{Bucket: "test-backups", Key: fmt.Sprintf("%s/part-%06d.dump", dir, i), VersionID: "3HL4kqtJlcpXroDTDmJ+rmSpXd3dIbrH", SHA256: strings.Repeat("c", 64), Size: ChunkBytes})
		manifest.DumpBytes += ChunkBytes
	}
	body, err := json.Marshal(manifest)
	if err != nil {
		return stats, err
	}
	written, err := readManifestV2(body, objectstore.Locator{Bucket: "test-backups", Key: dir + "/manifest.json"})
	if err != nil {
		return stats, err
	}
	stats.Added, err = pinNewReferences(ctx, &fakeTx{pins: pins}, objects, written, id)
	stats.ManifestBytes, stats.Segments, stats.Refs, stats.Seconds = len(body), len(m.segments), m.count, time.Since(start).Seconds()
	return stats, err
}

// TestReferencePipelineMemory proves #305's bound: 1,000,000 references stay
// under 200 MiB. It measures a fresh child process, so earlier tests' heap can't
// hide the peak. Peak Go memory (sampled, excluding the race detector's shadow
// memory) is always checked; the child's maxrss also when not under -race.
func TestReferencePipelineMemory(t *testing.T) {
	if os.Getenv("BACKUP_MEMORY_CHILD") == "1" {
		var peak atomic.Uint64
		stop := make(chan struct{})
		sampled := make(chan struct{})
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
		n, _ := strconv.Atoi(os.Getenv("BACKUP_MEMORY_REFS"))
		stats, err := runReferencePipeline(n)
		close(stop)
		<-sampled
		if err != nil {
			fmt.Println("pipeline error:", err)
			os.Exit(2)
		}
		var ru syscall.Rusage
		_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
		stats.PeakGoBytes, stats.MaxRSSBytes = peak.Load(), uint64(ru.Maxrss)
		if runtime.GOOS == "linux" {
			stats.MaxRSSBytes *= 1024
		}
		out, _ := json.Marshal(stats)
		fmt.Printf("PIPELINE %s\n", out)
		return
	}
	if testing.Short() {
		t.Skip("1M-reference memory proof skipped in -short")
	}
	// The race detector makes 1M references take minutes; under -race the same
	// pipeline runs at 100k, and the 1M bound is asserted by the plain run.
	refs := memoryReferences
	if raceDetector {
		refs = memoryReferences / 10
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestReferencePipelineMemory$", "-test.count=1")
	cmd.Env = append(os.Environ(), "BACKUP_MEMORY_CHILD=1", "BACKUP_MEMORY_REFS="+strconv.Itoa(refs))
	out, err := cmd.CombinedOutput()
	_, line, found := bytes.Cut(out, []byte("PIPELINE "))
	if err != nil || !found {
		t.Fatalf("child failed: %v\n%s", err, out)
	}
	line, _, _ = bytes.Cut(line, []byte("\n"))
	var stats pipelineStats
	if err = json.Unmarshal(line, &stats); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d references: peak Go %.1f MiB, maxrss %.1f MiB (race %v), manifest %d bytes, %d segments, %.1fs", refs, float64(stats.PeakGoBytes)/(1<<20), float64(stats.MaxRSSBytes)/(1<<20), raceDetector, stats.ManifestBytes, stats.Segments, stats.Seconds)
	if stats.Refs != refs || stats.New != refs/2 || stats.Added != stats.New {
		t.Fatal("pipeline counts", stats)
	}
	if stats.PeakGoBytes == 0 || stats.PeakGoBytes > memoryBudget || (!raceDetector && stats.MaxRSSBytes > memoryBudget) {
		t.Fatal("references exceed 200 MiB", stats)
	}
	// About 30 KB at 1M references, against 282 MB of references inline in v1.
	if segments := (refs*299 + referenceSegmentBytes - 1) / referenceSegmentBytes; stats.ManifestBytes > 32<<10 || stats.Segments < segments-1 || stats.Segments > segments+1 {
		t.Fatal("manifest or segments out of range", stats)
	}
}
