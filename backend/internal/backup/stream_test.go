package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
)

func newSink(objects Objects, size int) *chunkSink {
	return &chunkSink{ctx: context.Background(), objects: objects, bucket: "test-backups", dir: "database/day/id", buf: make([]byte, size), hash: sha256.New()}
}

func TestChunkSinkStreamsOrderedChunksAndRoundTrips(t *testing.T) {
	objects := &memoryObjects{}
	sink := newSink(objects, 100)
	dump := make([]byte, 350)
	_, _ = rand.Read(dump)
	for off := 0; off < len(dump); off += 37 { // irregular writes straddle chunk boundaries
		if _, e := sink.Write(dump[off:min(off+37, len(dump))]); e != nil {
			t.Fatal(e)
		}
	}
	if e := sink.flush(); e != nil {
		t.Fatal(e)
	}
	sizes := []int64{100, 100, 100, 50}
	if len(sink.chunks) != len(sizes) {
		t.Fatal("chunk count", len(sink.chunks))
	}
	var joined []byte
	for i, c := range sink.chunks {
		if c.Size != sizes[i] || c.Key != "database/day/id/part-00000"+string(rune('0'+i))+".dump" {
			t.Fatal("chunk", i, c.Key, c.Size)
		}
		joined = append(joined, objects.data[c.Key]...)
	}
	sum := sha256.Sum256(dump)
	if !bytes.Equal(joined, dump) || hex.EncodeToString(sink.hash.Sum(nil)) != hex.EncodeToString(sum[:]) {
		t.Fatal("chunks do not reassemble to the dump hash")
	}
	m := Manifest{Version: 1, ID: "c09e5322-5483-476f-a719-fd177811db66", DatabaseIdentity: baseline.Identity, SchemaChecksum: strings.Repeat("a", 64), SnapshotAt: time.Now(), Format: "postgresql-18-custom", DumpSHA256: hex.EncodeToString(sum[:]), DumpBytes: int64(len(dump)), Chunks: sink.chunks}
	raw, _ := json.Marshal(m)
	loc, _ := objects.PutBytes(context.Background(), "database/day/id/manifest.json", raw, "")
	f, e := Reconstruct(context.Background(), objects, loc)
	if e != nil {
		t.Fatal(e)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	got := make([]byte, len(dump)+1)
	n, _ := f.Read(got)
	if !bytes.Equal(got[:n], dump) {
		t.Fatal("reconstructed bytes differ")
	}
}

func TestChunkSinkExactMultipleHasNoEmptyTrailingChunk(t *testing.T) {
	objects := &memoryObjects{}
	sink := newSink(objects, 10)
	if _, e := sink.Write(make([]byte, 20)); e != nil {
		t.Fatal(e)
	}
	if e := sink.flush(); e != nil || len(sink.chunks) != 2 {
		t.Fatal("trailing chunk", e, len(sink.chunks))
	}
}

func TestChunkSinkClassifiesUploadAndIdentityFailures(t *testing.T) {
	failing := &memoryObjects{fail: true}
	sink := newSink(failing, 4)
	if _, e := sink.Write([]byte("12345")); e == nil || e.Error() != "backup chunk 0 upload failed" {
		t.Fatal("upload failure", e)
	}
	if _, e := sink.Write([]byte("x")); e == nil || sink.flush() == nil {
		t.Fatal("sink error is not sticky")
	}
	wrong := &wrongKeyObjects{}
	sink = newSink(wrong, 4)
	if _, e := sink.Write([]byte("1234")); e == nil || e.Error() != "backup chunk 0 identity mismatch" {
		t.Fatal("identity failure", e)
	}
}

type wrongKeyObjects struct{ memoryObjects }

func (w *wrongKeyObjects) Put(ctx context.Context, key string, r io.ReadSeeker, size int64, sha, mime string) (objectstore.Locator, error) {
	return w.memoryObjects.PutBytes(ctx, key+"-other", make([]byte, size), mime)
}

func TestDumpFailureReportsCauseBeforeSymptom(t *testing.T) {
	sink, bound := &chunkSink{}, &boundedWriter{}
	pgErr := dumpFail("pg_dump exited with code 1: pg_dump: error: boom")
	if e := dumpFailure(context.Background(), pgErr, sink, bound, 7); e.Error() != "PostgreSQL 18 snapshot dump failed: pg_dump exited with code 1: pg_dump: error: boom" {
		t.Fatal(e)
	}
	bound.exceeded = true
	if e := dumpFailure(context.Background(), pgErr, sink, bound, 7); e.Error() != "PostgreSQL 18 snapshot dump exceeded the 7 byte output bound" {
		t.Fatal(e)
	}
	sink.err = errors.New("backup chunk 2 upload failed")
	if e := dumpFailure(context.Background(), pgErr, sink, bound, 7); e != sink.err {
		t.Fatal(e)
	}
	if e := dumpFailure(context.Background(), errors.New("secret dsn postgres://u:p@h"), &chunkSink{}, &boundedWriter{}, 7); strings.Contains(e.Error(), "secret") {
		t.Fatal("unclassified error text leaked", e)
	}
	// A deadline or cancellation is the cause even when the upload or pg_dump failed after it.
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	if e := dumpFailure(expired, pgErr, sink, bound, 7); e.Error() != "backup deadline exceeded or cancelled during snapshot dump" {
		t.Fatal(e)
	}
}

type conflictObjects struct{ memoryObjects }

func (c *conflictObjects) Put(context.Context, string, io.ReadSeeker, int64, string, string) (objectstore.Locator, error) {
	return objectstore.Locator{}, objectstore.ErrConflict
}

func TestChunkSinkReportsImmutableConflictAsIntegrityFailure(t *testing.T) {
	sink := newSink(&conflictObjects{}, 4)
	if _, e := sink.Write([]byte("abcd")); e == nil || e.Error() != "backup chunk 0 identity conflict" {
		t.Fatal(e)
	}
}

func TestPgDumpExitReasonsAreBoundedAndSanitized(t *testing.T) {
	run := func(script string) string {
		stderr := &errorLine{secrets: []string{"hunter2"}}
		cmd := exec.Command("/bin/sh", "-c", script)
		cmd.Stderr = stderr
		return exitReason(cmd.Run(), stderr.String())
	}
	if got := run(`echo "pg_dump: error: first hunter2 failure" >&2; echo "pg_dump: error: second" >&2; exit 3`); got != "pg_dump exited with code 3: pg_dump: error: first [redacted] failure" {
		t.Fatal(got)
	}
	if got := run(`echo "ordinary noise" >&2; kill -9 $$`); got != "pg_dump killed by signal killed" {
		t.Fatal(got)
	}
	long := run(`printf 'pg_dump: error: %0900d\n' 0 >&2; printf '\001ctl' >&2; exit 1`)
	if len(long) > len("pg_dump exited with code 1: ")+maxErrorLine {
		t.Fatal("stderr line unbounded", len(long))
	}
	if got := run(`printf 'pg_dump: error: no newline\001' >&2; exit 2`); got != "pg_dump exited with code 2: pg_dump: error: no newline " {
		t.Fatalf("%q", got)
	}
	if got := run(`exit 4`); got != "pg_dump exited with code 4" {
		t.Fatal(got)
	}
}

func TestHeadPoolBoundedConcurrencyAndFailClosed(t *testing.T) {
	run := func(ctx context.Context, n int, verify func(context.Context, objectstore.Locator) error) error {
		p := newHeadPool(ctx, verify)
		var err error
		for range n {
			if err = p.submit(objectstore.Locator{}); err != nil {
				break
			}
		}
		if e := p.wait(); err == nil {
			err = e
		}
		return err
	}
	var active, peak atomic.Int32
	slow := func(ctx context.Context, _ objectstore.Locator) error {
		n := active.Add(1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(5 * time.Millisecond)
		active.Add(-1)
		return nil
	}
	// All 32 slots fill: the old 8 (really 4 through the S3 transport) is gone.
	if e := run(context.Background(), 200, slow); e != nil || peak.Load() != ReferenceConcurrency {
		t.Fatal("concurrency", e, peak.Load())
	}
	var calls atomic.Int32
	failing := func(ctx context.Context, _ objectstore.Locator) error {
		if calls.Add(1) == 3 {
			return errors.New("boom")
		}
		time.Sleep(time.Millisecond)
		return nil
	}
	if e := run(context.Background(), 200, failing); e == nil || e.Error() != "pinned source object verification failed" || calls.Load() >= 200 {
		t.Fatal("failure accepted or not cancelled", e, calls.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e := run(ctx, 40, slow); e == nil {
		t.Fatal("cancelled context accepted")
	}
	if run(context.Background(), 1, nil) == nil || run(context.Background(), 0, nil) != nil {
		t.Fatal("nil verifier handling")
	}
}
