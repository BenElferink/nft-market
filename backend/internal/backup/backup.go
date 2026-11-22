// Package backup creates independently restorable, version-pinned SQL snapshots.
// It exposes no deletion or automatic database restore operation.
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
	"path"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const ChunkBytes int64 = 128 << 20
const MaxDumpBytes int64 = 20 << 30

// Interim bounds until the manifest is split (NFT-373). The byte bound holds
// maxReferences at 328 bytes each, the longest writer-generated locator with a
// 32-character version ID; the job's 512 MiB and 45 minutes bound both.
const MaxManifestBytes = 48 << 20
const maxReferences = 150000
const lockID int64 = 718300049

var ErrBusy = errors.New("another backup is running")

type Objects interface {
	Put(context.Context, string, io.ReadSeeker, int64, string, string) (objectstore.Locator, error)
	PutBytes(context.Context, string, []byte, string) (objectstore.Locator, error)
	Copy(context.Context, objectstore.Locator, io.Writer) error
}
type DumpFunc func(context.Context, *pgx.Conn, string, io.Writer) error

// ValidateQualificationID accepts only a canonical, nonzero UUID. A qualification
// ID names one immutable attempt, never permission to force or replace a dump.
func ValidateQualificationID(id string) error {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed == uuid.Nil || parsed.String() != id {
		return errors.New("qualification requires a canonical nonzero UUID")
	}
	return nil
}

type Options struct {
	QualificationID string
	VerifyReference func(context.Context, objectstore.Locator) error
	Bucket, Prefix  string
	Dump            DumpFunc
	MaxBytes        int64
	chunkBytes      int64 // test-only override below ChunkBytes
}
type Manifest struct {
	Version          int                   `json:"version"`
	ID               string                `json:"id"`
	DatabaseIdentity string                `json:"databaseIdentity"`
	SchemaChecksum   string                `json:"schemaChecksum"`
	SnapshotAt       time.Time             `json:"snapshotAt"`
	Format           string                `json:"format"`
	DumpSHA256       string                `json:"dumpSha256"`
	DumpBytes        int64                 `json:"dumpBytes"`
	Chunks           []objectstore.Locator `json:"chunks"`
	References       []objectstore.Locator `json:"references"`
}
type QualificationProof struct {
	SnapshotAt       time.Time `json:"snapshotAt"`
	Chunks           int       `json:"chunks"`
	SourceReferences int       `json:"sourceReferences"`
	Pins             int       `json:"pins"`
}

type Result struct {
	Qualification   *QualificationProof `json:"qualification,omitempty"`
	ID              string              `json:"id"`
	Manifest        objectstore.Locator `json:"manifest"`
	AlreadyComplete bool                `json:"alreadyComplete"`
	// Sizes of a newly completed run, so the daily log tracks growth toward
	// the manifest's source-reference and dump bounds. Reused receipts omit them.
	SourceReferences int   `json:"sourceReferences,omitempty"`
	DumpBytes        int64 `json:"dumpBytes,omitempty"`
	Chunks           int   `json:"chunks,omitempty"`
}

// Run uses one SQL session plus pg_dump's connection, within the backup cap of 2.
// A session lock serializes scheduled and manual retries. A completed UTC day
// returns its existing daily receipt. A qualification ID is a single attempt:
// only its complete, verified receipt may be reused. Failed/orphan uploads are
// retained fail closed; a pending/failed qualification is never re-executed.
func Run(ctx context.Context, pool *pgxpool.Pool, objects Objects, options Options) (result Result, err error) {
	if pool == nil || objects == nil || options.Dump == nil || options.MaxBytes < 1 || options.MaxBytes > MaxDumpBytes || options.Prefix == "" || !strings.HasSuffix(options.Prefix, "/") || path.Clean(options.Prefix)+"/" != options.Prefix {
		return result, errors.New("invalid backup configuration")
	}
	if options.QualificationID != "" {
		if e := ValidateQualificationID(options.QualificationID); e != nil {
			return result, e
		}
	}
	probe := objectstore.Locator{Bucket: options.Bucket, Key: options.Prefix + "probe", VersionID: "probe", SHA256: strings.Repeat("0", 64), Size: 1}
	if probe.Validate() != nil {
		return result, errors.New("invalid backup object scope")
	}
	conn, e := pool.Acquire(ctx)
	if e != nil {
		return result, errors.New("backup database unavailable")
	}
	defer conn.Release()
	if e = baseline.Verify(ctx, conn, "aggro_render_backup"); e != nil {
		return result, e
	}
	var locked bool
	if e = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, lockID).Scan(&locked); e != nil {
		return result, errors.New("backup lock unavailable")
	}
	if !locked {
		return result, ErrBusy
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, e := conn.Exec(c, `SELECT pg_advisory_unlock($1)`, lockID); e != nil {
			_ = conn.Conn().Close(c)
		}
	}()
	now := time.Now().UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	key := ""
	if options.QualificationID != "" {
		result.ID = options.QualificationID
		key = options.Prefix + "qualification/" + result.ID + "/manifest.json"
		var state, bucket, retainedKey string
		e = conn.QueryRow(ctx, `SELECT state,bucket,object_key FROM operations.backup_runs WHERE id=$1`, result.ID).Scan(&state, &bucket, &retainedKey)
		if e == nil {
			if state != "complete" || bucket != options.Bucket || retainedKey != key {
				return Result{}, errors.New("qualification ID already used or incomplete")
			}
			if e = conn.QueryRow(ctx, `SELECT bucket,object_key,version_id,sha256,size_bytes FROM operations.backup_runs WHERE id=$1 AND state='complete'`, result.ID).Scan(&result.Manifest.Bucket, &result.Manifest.Key, &result.Manifest.VersionID, &result.Manifest.SHA256, &result.Manifest.Size); e != nil {
				return Result{}, errors.New("qualification receipt unavailable")
			}
			manifest, e := readManifest(ctx, objects, result.Manifest)
			if e != nil {
				return Result{}, errors.New("qualification manifest unavailable")
			}
			var checksum string
			if e = conn.QueryRow(ctx, `SELECT sha256 FROM operations.database_identity WHERE singleton`).Scan(&checksum); e != nil || manifest.ID != result.ID || manifest.SchemaChecksum != checksum {
				return Result{}, errors.New("qualification manifest identity mismatch")
			}
			proof, e := qualificationProof(ctx, conn, result, manifest)
			if e != nil {
				return Result{}, e
			}
			result.Qualification = proof
			result.AlreadyComplete = true
			return result, nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return result, errors.New("qualification receipt unavailable")
		}
	} else {
		e = conn.QueryRow(ctx, `SELECT id::text,bucket,object_key,version_id,sha256,size_bytes FROM operations.backup_runs WHERE state='complete' AND started_at >= $1 AND started_at < $2 AND bucket=$3 AND object_key=$4 || id::text || '/manifest.json' ORDER BY completed_at DESC LIMIT 1`, day, day.AddDate(0, 0, 1), options.Bucket, options.Prefix+day.Format("2006-01-02")+"/").Scan(&result.ID, &result.Manifest.Bucket, &result.Manifest.Key, &result.Manifest.VersionID, &result.Manifest.SHA256, &result.Manifest.Size)
		if e == nil {
			if result.Manifest.Validate() != nil || result.Manifest.Size > MaxManifestBytes {
				return Result{}, errors.New("invalid retained backup receipt")
			}
			if e = objects.Copy(ctx, result.Manifest, &boundedWriter{Writer: io.Discard, remaining: MaxManifestBytes}); e != nil {
				return Result{}, errors.New("retained backup manifest unavailable")
			}
			result.AlreadyComplete = true
			return result, nil
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return result, errors.New("backup receipt unavailable")
		}
		result.ID = uuid.NewString()
		key = options.Prefix + day.Format("2006-01-02") + "/" + result.ID + "/manifest.json"
	}
	_, e = conn.Exec(ctx, `INSERT INTO operations.backup_runs(id,database_identity,bucket,object_key) VALUES($1,$2,$3,$4)`, result.ID, baseline.Identity, options.Bucket, key)
	if e != nil {
		return result, errors.New("backup receipt creation failed")
	}
	defer func() {
		if err != nil {
			c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = conn.Exec(c, `UPDATE operations.backup_runs SET state='failed',failure_code='backup_incomplete' WHERE id=$1 AND state='pending'`, result.ID)
		}
	}()
	tx, e := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if e != nil {
		return result, errors.New("backup snapshot unavailable")
	}
	defer rollback(tx)
	var snapshot string
	manifest := Manifest{Version: 1, ID: result.ID, DatabaseIdentity: baseline.Identity, Format: "postgresql-18-custom", References: []objectstore.Locator{}}
	if e = tx.QueryRow(ctx, `SELECT pg_export_snapshot(),clock_timestamp(),sha256 FROM operations.database_identity WHERE singleton`).Scan(&snapshot, &manifest.SnapshotAt, &manifest.SchemaChecksum); e != nil {
		return result, errors.New("backup snapshot identity unavailable")
	}
	manifest.References, e = references(ctx, tx)
	if e != nil {
		return result, e
	}
	if !referencesFit(manifest.References) {
		return result, errors.New("backup source references exceed manifest bound")
	}
	if e = verifyReferences(ctx, manifest.References, options.VerifyReference); e != nil {
		return result, e
	}
	chunkSize := ChunkBytes
	if options.chunkBytes > 0 && options.chunkBytes < ChunkBytes {
		chunkSize = options.chunkBytes
	}
	// The dump streams through one reusable chunk buffer; no full local spool exists.
	sink := &chunkSink{ctx: ctx, objects: objects, bucket: options.Bucket, dir: path.Dir(key), buf: make([]byte, min(chunkSize, options.MaxBytes)), hash: sha256.New()}
	bound := &boundedWriter{Writer: sink, remaining: options.MaxBytes}
	if e = options.Dump(ctx, conn.Conn(), snapshot, bound); e != nil {
		return result, dumpFailure(ctx, e, sink, bound, options.MaxBytes)
	}
	if sink.err != nil || bound.exceeded {
		return result, dumpFailure(ctx, nil, sink, bound, options.MaxBytes)
	}
	manifest.DumpBytes = options.MaxBytes - bound.remaining
	manifest.DumpSHA256 = hex.EncodeToString(sink.hash.Sum(nil))
	if manifest.DumpBytes < 1 {
		return result, errors.New("empty backup dump")
	}
	// Release the repeatable-read snapshot before the final object I/O; its exact
	// references and SQL archive are already captured. GC is disabled for every object store.
	if e = tx.Commit(ctx); e != nil {
		return result, errors.New("backup snapshot completion failed")
	}
	if e = sink.flush(); e != nil {
		return result, dumpFailure(ctx, nil, sink, bound, options.MaxBytes)
	}
	manifest.Chunks = sink.chunks
	// The cron has no GOMEMLIMIT: return the chunk buffer before encoding a
	// manifest that needs about as much memory again.
	sink.buf = nil
	debug.FreeOSMemory()
	body, e := json.Marshal(manifest)
	if e != nil || len(body) > MaxManifestBytes {
		return result, errors.New("backup manifest exceeds bound")
	}
	result.Manifest, e = objects.PutBytes(ctx, key, body, "application/json")
	if e != nil {
		return result, errors.New("backup manifest upload failed")
	}
	digest := sha256.Sum256(body)
	if result.Manifest.Validate() != nil || result.Manifest.Bucket != options.Bucket || result.Manifest.Key != key || result.Manifest.Size != int64(len(body)) || result.Manifest.SHA256 != hex.EncodeToString(digest[:]) {
		return result, errors.New("backup manifest identity mismatch")
	}
	receipt, e := conn.Begin(ctx)
	if e != nil {
		return result, errors.New("backup receipt transaction unavailable")
	}
	defer rollback(receipt)
	pins := append(append([]objectstore.Locator{}, manifest.References...), manifest.Chunks...)
	pins = append(pins, result.Manifest)
	for _, l := range pins {
		if _, e = receipt.Exec(ctx, `INSERT INTO operations.backup_object_versions(backup_id,bucket,object_key,version_id,sha256) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, result.ID, l.Bucket, l.Key, l.VersionID, l.SHA256); e != nil {
			return result, errors.New("backup retention pin failed")
		}
	}
	tag, e := receipt.Exec(ctx, `UPDATE operations.backup_runs SET state='complete',completed_at=clock_timestamp(),version_id=$2,sha256=$3,size_bytes=$4 WHERE id=$1 AND state='pending'`, result.ID, result.Manifest.VersionID, result.Manifest.SHA256, result.Manifest.Size)
	if e != nil || tag.RowsAffected() != 1 {
		return result, errors.New("backup completion receipt failed")
	}
	if e = receipt.Commit(ctx); e != nil {
		return result, errors.New("backup completion commit unavailable")
	}
	if options.QualificationID != "" {
		result.Qualification, e = qualificationProof(ctx, conn, result, manifest)
		if e != nil {
			return Result{}, e
		}
	}
	result.SourceReferences, result.DumpBytes, result.Chunks = len(manifest.References), manifest.DumpBytes, len(manifest.Chunks)
	return result, nil
}

func references(ctx context.Context, tx pgx.Tx) ([]objectstore.Locator, error) {
	out := []objectstore.Locator{}
	seen := map[string]objectstore.Locator{}
	add := func(l objectstore.Locator) error {
		if l.Validate() != nil {
			return errors.New("invalid pinned source object")
		}
		key := l.Bucket + "\x00" + l.Key + "\x00" + l.VersionID
		if prev, ok := seen[key]; ok {
			if prev.SHA256 != l.SHA256 || prev.Size != l.Size {
				return errors.New("conflicting source object digest")
			}
			return nil
		}
		if len(out) >= maxReferences {
			return errors.New("backup source reference bound exceeded")
		}
		seen[key] = l
		out = append(out, l)
		return nil
	}
	rows, e := tx.Query(ctx, `SELECT object_bucket,object_key,object_version_id,content_hash,size_bytes FROM application.media ORDER BY object_bucket,object_key,object_version_id`)
	if e != nil {
		return nil, errors.New("media backup references unavailable")
	}
	for rows.Next() {
		var l objectstore.Locator
		if e = rows.Scan(&l.Bucket, &l.Key, &l.VersionID, &l.SHA256, &l.Size); e != nil {
			rows.Close()
			return nil, e
		}
		if e = add(l); e != nil {
			rows.Close()
			return nil, e
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	rows, e = tx.Query(ctx, `SELECT bucket,pack_object,pack_version_id,manifest_object,manifest_version_id,sha256,body,compressed_bytes FROM operations.evidence_archive_manifests ORDER BY sha256`)
	if e != nil {
		return nil, errors.New("archive backup references unavailable")
	}
	defer rows.Close()
	for rows.Next() {
		var pack, doc objectstore.Locator
		var body []byte
		if e = rows.Scan(&pack.Bucket, &pack.Key, &pack.VersionID, &doc.Key, &doc.VersionID, &doc.SHA256, &body, &pack.Size); e != nil {
			return nil, e
		}
		doc.Bucket = pack.Bucket
		doc.Size = int64(len(body))
		sum := sha256.Sum256(body)
		var m archive.Manifest
		if json.Unmarshal(body, &m) != nil || hex.EncodeToString(sum[:]) != doc.SHA256 || m.Bucket != pack.Bucket || m.Object != pack.Key || m.VersionID != pack.VersionID || m.CompressedLength != uint64(pack.Size) {
			return nil, errors.New("archive snapshot identity mismatch")
		}
		pack.SHA256 = m.PackSHA256
		if e = add(pack); e != nil {
			return nil, e
		}
		if e = add(doc); e != nil {
			return nil, e
		}
	}
	return out, rows.Err()
}

// referencesFit fails an impossible manifest before any upload. It counts only
// the references, so it never rejects a manifest within the bound; the encoded
// manifest is still checked before its own upload.
func referencesFit(refs []objectstore.Locator) bool {
	size := 0
	for _, l := range refs {
		b, err := json.Marshal(l)
		if err != nil {
			return false
		}
		if size += len(b) + 1; size > MaxManifestBytes {
			return false
		}
	}
	return true
}

var errByteBound = errors.New("backup byte bound exceeded")

type boundedWriter struct {
	io.Writer
	remaining int64
	exceeded  bool
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		w.exceeded = true
		return 0, errByteBound
	}
	n, e := w.Writer.Write(p)
	w.remaining -= int64(n)
	return n, e
}

// Reconstruct verifies an exact manifest version and every ordered chunk before
// returning a private temporary file. It never connects to a restore database.
// The caller must close and remove the file; partial files are always removed.
func Reconstruct(ctx context.Context, objects Objects, locator objectstore.Locator) (file *os.File, err error) {
	m, err := readManifest(ctx, objects, locator)
	if err != nil {
		return nil, err
	}
	file, err = os.CreateTemp("", "aggro-restore-*.dump")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			file.Close()
			os.Remove(file.Name())
			file = nil
		}
	}()
	h := sha256.New()
	out := &boundedWriter{Writer: io.MultiWriter(file, h), remaining: m.DumpBytes}
	for _, l := range m.Chunks {
		if err = objects.Copy(ctx, l, out); err != nil {
			return file, err
		}
	}
	if out.remaining != 0 || hex.EncodeToString(h.Sum(nil)) != m.DumpSHA256 {
		return file, errors.New("backup aggregate checksum mismatch")
	}
	_, err = file.Seek(0, io.SeekStart)
	return file, err
}

func readManifest(ctx context.Context, objects Objects, locator objectstore.Locator) (Manifest, error) {
	if objects == nil || locator.Validate() != nil || locator.Size > MaxManifestBytes {
		return Manifest{}, errors.New("invalid backup manifest locator")
	}
	var buf bytes.Buffer
	w := &boundedWriter{Writer: &buf, remaining: MaxManifestBytes}
	if err := objects.Copy(ctx, locator, w); err != nil {
		return Manifest{}, err
	}
	var m Manifest
	d := json.NewDecoder(&buf)
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || d.Decode(new(any)) != io.EOF || m.Version != 1 || m.DatabaseIdentity != baseline.Identity || m.Format != "postgresql-18-custom" || m.DumpBytes < 1 || m.DumpBytes > MaxDumpBytes || len(m.Chunks) == 0 || len(m.Chunks) > int(MaxDumpBytes/ChunkBytes)+1 || len(m.References) > maxReferences {
		return Manifest{}, errors.New("invalid backup manifest")
	}
	if _, e := uuid.Parse(m.ID); e != nil || m.SnapshotAt.IsZero() || len(m.SchemaChecksum) != 64 {
		return Manifest{}, errors.New("invalid backup snapshot identity")
	}
	var total int64
	seen := map[string]bool{}
	for _, l := range append(append([]objectstore.Locator{}, m.Chunks...), m.References...) {
		if l.Validate() != nil {
			return Manifest{}, errors.New("invalid backup reference")
		}
	}
	for _, l := range m.Chunks {
		key := l.Bucket + "\x00" + l.Key + "\x00" + l.VersionID
		if seen[key] || l.Bucket != locator.Bucket || path.Dir(l.Key) != path.Dir(locator.Key) || l.Size > ChunkBytes || total > m.DumpBytes-l.Size {
			return Manifest{}, errors.New("invalid backup chunk sequence")
		}
		seen[key] = true
		total += l.Size
	}
	if total != m.DumpBytes {
		return Manifest{}, errors.New("backup extent mismatch")
	}
	return m, nil
}

// Validate every committed pin, not merely its count. Repeated source locators
// are deduplicated exactly as the SQL primary key deduplicates them.
func qualificationProof(ctx context.Context, conn *pgxpool.Conn, result Result, m Manifest) (*QualificationProof, error) {
	type pin struct{ bucket, key, version string }
	expected := map[pin]string{}
	for _, l := range append(append(append([]objectstore.Locator{}, m.References...), m.Chunks...), result.Manifest) {
		k := pin{l.Bucket, l.Key, l.VersionID}
		if old, ok := expected[k]; ok && old != l.SHA256 {
			return nil, errors.New("conflicting backup pin")
		}
		expected[k] = l.SHA256
	}
	count := len(expected)
	rows, e := conn.Query(ctx, `SELECT bucket,object_key,version_id,sha256 FROM operations.backup_object_versions WHERE backup_id=$1 LIMIT $2`, result.ID, count+1)
	if e != nil {
		return nil, errors.New("backup pins unavailable")
	}
	defer rows.Close()
	for rows.Next() {
		var k pin
		var digest string
		if rows.Scan(&k.bucket, &k.key, &k.version, &digest) != nil {
			return nil, errors.New("backup pin invalid")
		}
		if want, ok := expected[k]; !ok || want != digest {
			return nil, errors.New("backup pins mismatch")
		}
		delete(expected, k)
	}
	if rows.Err() != nil || len(expected) != 0 {
		return nil, errors.New("backup pins incomplete")
	}
	return &QualificationProof{SnapshotAt: m.SnapshotAt, Chunks: len(m.Chunks), SourceReferences: len(m.References), Pins: count}, nil
}

func rollback(tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = tx.Rollback(ctx)
}

// chunkSink hashes the whole dump and uploads each full ChunkBytes buffer as an
// immutable part, reusing one buffer. Its first error is sticky.
type chunkSink struct {
	ctx         context.Context
	objects     Objects
	bucket, dir string
	buf         []byte
	n           int
	hash        hash.Hash
	chunks      []objectstore.Locator
	err         error
}

func (s *chunkSink) Write(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	s.hash.Write(p)
	written := 0
	for len(p) > 0 {
		c := copy(s.buf[s.n:], p)
		s.n += c
		written += c
		p = p[c:]
		if s.n == len(s.buf) {
			if s.flush() != nil {
				return written, s.err
			}
		}
	}
	return written, nil
}

func (s *chunkSink) flush() error {
	if s.err != nil || s.n == 0 {
		return s.err
	}
	data := s.buf[:s.n]
	digest := sha256.Sum256(data)
	sum := hex.EncodeToString(digest[:])
	index := len(s.chunks)
	key := s.dir + fmt.Sprintf("/part-%06d.dump", index)
	loc, e := s.objects.Put(s.ctx, key, bytes.NewReader(data), int64(len(data)), sum, "application/octet-stream")
	if errors.Is(e, objectstore.ErrConflict) {
		s.err = fmt.Errorf("backup chunk %d identity conflict", index)
	} else if e != nil {
		s.err = fmt.Errorf("backup chunk %d upload failed", index)
	} else if loc.Validate() != nil || loc.Bucket != s.bucket || loc.Key != key || loc.Size != int64(len(data)) || loc.SHA256 != sum {
		s.err = fmt.Errorf("backup chunk %d identity mismatch", index)
	} else {
		s.chunks = append(s.chunks, loc)
		s.n = 0
	}
	return s.err
}

// dumpFailure names the cause: an expired deadline or cancellation, then the sink
// or byte bound, fail first; pg_dump's resulting EPIPE or kill is only the symptom.
// Only sanitized DumpError text is shown.
func dumpFailure(ctx context.Context, e error, sink *chunkSink, bound *boundedWriter, max int64) error {
	switch {
	case ctx.Err() != nil:
		return errors.New("backup deadline exceeded or cancelled during snapshot dump")
	case sink.err != nil:
		return sink.err
	case bound.exceeded:
		return fmt.Errorf("PostgreSQL 18 snapshot dump exceeded the %d byte output bound", max)
	}
	var de *DumpError
	if errors.As(e, &de) {
		return fmt.Errorf("PostgreSQL 18 snapshot dump failed: %s", de.Reason)
	}
	return errors.New("PostgreSQL 18 snapshot dump failed")
}

const referenceConcurrency = 8

// verifyReferences checks every pinned source object with bounded concurrency,
// failing closed on the first error or cancellation.
func verifyReferences(ctx context.Context, refs []objectstore.Locator, verify func(context.Context, objectstore.Locator) error) error {
	fail := errors.New("pinned source object verification failed")
	if len(refs) == 0 {
		return nil
	}
	if verify == nil {
		return fail
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	var once sync.Once
	var failed bool
	sem := make(chan struct{}, referenceConcurrency)
	for _, ref := range refs {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if verify(ctx, ref) != nil {
				once.Do(func() { failed = true; cancel() })
			}
		}()
	}
	wg.Wait()
	if failed || ctx.Err() != nil {
		return fail
	}
	return nil
}
