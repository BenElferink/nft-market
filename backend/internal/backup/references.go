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

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The manifest v2 writer (#305). Source references stream from SQL in pin-key
// byte order into hashed reference segments, so no step holds the full list.
// Pins are added only for references that no complete backup pins yet; both are
// found by merging the segments with the sorted pin table, never by per-batch joins.

const pinFetchRows = 10000   // rows per FETCH from the pin cursor
const pinInsertRows = 10000  // reference pins per INSERT
const verifyBatchRows = 4096 // references per bounded-concurrency HEAD batch

// referenceQuery lists every source reference in (bucket, key, versionId) byte
// order, the order compareReferences and the v2 reader require. A pack row (kind
// 1) carries its archive manifest body, from which Go derives and checks the pack
// digest exactly as the v1 writer did, including sha256(body) against the row's
// sha256. A manifest row (kind 2) carries that same row's sha256, which the
// schema's CHECK binds to the body and the pack row rechecks, and the body length.
const referenceQuery = `SELECT kind,bucket,object_key,version_id,sha256,size_bytes,body FROM (
 SELECT 0 AS kind,object_bucket AS bucket,object_key,object_version_id AS version_id,content_hash AS sha256,size_bytes,NULL::bytea AS body FROM application.media
 UNION ALL SELECT 1,bucket,pack_object,pack_version_id,sha256,compressed_bytes,body FROM operations.evidence_archive_manifests
 UNION ALL SELECT 2,bucket,manifest_object,manifest_version_id,sha256,octet_length(body)::bigint,NULL FROM operations.evidence_archive_manifests
) r ORDER BY r.bucket COLLATE "C",r.object_key COLLATE "C",r.version_id COLLATE "C"`

// pinCursor lists every version pinned by a complete backup once, in the same
// order, with the lowest and highest digest pinned for it and whether backup $1
// pins it. v1 days pinned every reference again, so grouping first sorts one row
// per version, not one per day. Its snapshot is fixed when declared, so pins
// inserted while it is open never feed back into the merge.
const pinCursor = `DECLARE backup_pins NO SCROLL CURSOR FOR SELECT v.bucket COLLATE "C",v.object_key COLLATE "C",v.version_id COLLATE "C",min(v.sha256),max(v.sha256),bool_or(v.backup_id=$1::uuid) FROM operations.backup_object_versions v JOIN operations.backup_runs b ON b.id=v.backup_id AND b.state='complete' GROUP BY 1,2,3 ORDER BY 1,2,3`

var errConflictingPin = errors.New("conflicting backup pin")

// sqlTx is the part of pgx.Tx the reference stream and pin merge use.
type sqlTx interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// segmentWriter dedupes the sorted reference stream, uploads it as immutable
// segments of at most limit bytes through one reused buffer, and HEAD-checks
// every reference in bounded batches. Its first error is final.
type segmentWriter struct {
	ctx                          context.Context
	objects                      Objects
	bucket, dir                  string
	limit, maxCount, maxSegments int
	verify                       func(context.Context, objectstore.Locator) error
	buf                          []byte
	pending                      []objectstore.Locator
	hash                         hash.Hash
	count                        int
	segments                     []objectstore.Locator
	prev                         objectstore.Locator
}

func newSegmentWriter(ctx context.Context, objects Objects, bucket, dir string, options Options) *segmentWriter {
	limit, count, segments := referenceSegmentBytes, maxReferencesV2, maxReferenceSegments
	if options.segmentBytes > 0 && options.segmentBytes < limit {
		limit = options.segmentBytes
	}
	if options.maxReferences > 0 && options.maxReferences < count {
		count = options.maxReferences
	}
	if options.maxSegments > 0 && options.maxSegments < segments {
		segments = options.maxSegments
	}
	return &segmentWriter{ctx: ctx, objects: objects, bucket: bucket, dir: dir, limit: limit, maxCount: count, maxSegments: segments, verify: options.VerifyReference, hash: sha256.New(), segments: []objectstore.Locator{}}
}

func (w *segmentWriter) add(l objectstore.Locator) error {
	if l.Validate() != nil {
		return errors.New("invalid pinned source object")
	}
	if w.count > 0 {
		switch c := compareReferences(l, w.prev); {
		case c < 0:
			return errors.New("backup source references out of order")
		case c == 0:
			if l.SHA256 != w.prev.SHA256 || l.Size != w.prev.Size {
				return errors.New("conflicting source object digest")
			}
			return nil
		}
	}
	if w.count >= w.maxCount {
		return errors.New("backup source reference bound exceeded")
	}
	line, err := json.Marshal(l)
	if err != nil || len(line)+1 > w.limit {
		return errors.New("invalid pinned source object")
	}
	if len(w.buf)+len(line)+1 > w.limit {
		if err = w.flush(); err != nil {
			return err
		}
	}
	if w.buf == nil {
		w.buf = make([]byte, 0, w.limit)
	}
	w.buf = append(append(w.buf, line...), '\n')
	w.count++
	w.prev = l
	if w.pending = append(w.pending, l); len(w.pending) == verifyBatchRows {
		return w.verifyPending()
	}
	return nil
}

func (w *segmentWriter) verifyPending() error {
	err := verifyReferences(w.ctx, w.pending, w.verify)
	w.pending = w.pending[:0]
	return err
}

func (w *segmentWriter) flush() error {
	if len(w.buf) == 0 {
		return nil
	}
	index := len(w.segments)
	if index >= w.maxSegments {
		return errors.New("backup reference segment bound exceeded")
	}
	digest := sha256.Sum256(w.buf)
	sum := hex.EncodeToString(digest[:])
	key := w.dir + fmt.Sprintf("/references-%06d.ndjson", index)
	loc, err := w.objects.Put(w.ctx, key, bytes.NewReader(w.buf), int64(len(w.buf)), sum, "application/x-ndjson")
	switch {
	case errors.Is(err, objectstore.ErrConflict):
		return fmt.Errorf("backup reference segment %d identity conflict", index)
	case err != nil:
		return fmt.Errorf("backup reference segment %d upload failed", index)
	case loc.Validate() != nil || loc.Bucket != w.bucket || loc.Key != key || loc.Size != int64(len(w.buf)) || loc.SHA256 != sum:
		return fmt.Errorf("backup reference segment %d identity mismatch", index)
	}
	w.hash.Write(w.buf)
	w.segments = append(w.segments, loc)
	w.buf = w.buf[:0]
	return nil
}

// finish uploads the last segment, verifies the last batch and releases the
// buffer. The record is what a v2 manifest of these segments authenticates.
func (w *segmentWriter) finish() (manifestRecord, error) {
	if err := w.flush(); err != nil {
		return manifestRecord{}, err
	}
	if err := w.verifyPending(); err != nil {
		return manifestRecord{}, err
	}
	w.buf, w.pending = nil, nil
	return manifestRecord{Manifest: Manifest{Version: 2}, segments: w.segments, count: w.count, digest: hex.EncodeToString(w.hash.Sum(nil))}, nil
}

// writeReferences streams the snapshot's references into w.
func writeReferences(ctx context.Context, tx sqlTx, w *segmentWriter) (manifestRecord, error) {
	rows, err := tx.Query(ctx, referenceQuery)
	if err != nil {
		return manifestRecord{}, errors.New("backup source references unavailable")
	}
	defer rows.Close()
	for rows.Next() {
		var kind int
		var l objectstore.Locator
		var body []byte
		if err = rows.Scan(&kind, &l.Bucket, &l.Key, &l.VersionID, &l.SHA256, &l.Size, &body); err != nil {
			return manifestRecord{}, errors.New("backup source references unavailable")
		}
		switch kind {
		case 0, 2:
		case 1:
			var m archive.Manifest
			sum := sha256.Sum256(body)
			if json.Unmarshal(body, &m) != nil || hex.EncodeToString(sum[:]) != l.SHA256 || m.Bucket != l.Bucket || m.Object != l.Key || m.VersionID != l.VersionID || m.CompressedLength != uint64(l.Size) {
				return manifestRecord{}, errors.New("archive snapshot identity mismatch")
			}
			l.SHA256 = m.PackSHA256
		default:
			return manifestRecord{}, errors.New("backup source references unavailable")
		}
		if err = w.add(l); err != nil {
			return manifestRecord{}, err
		}
	}
	if rows.Err() != nil {
		return manifestRecord{}, errors.New("backup source references unavailable")
	}
	rows.Close()
	return w.finish()
}

type pinMatch struct{ pinned, own bool }

// pinRow is one pinned version: l.SHA256 is its lowest pinned digest, max its highest.
type pinRow struct {
	l   objectstore.Locator
	max string
	own bool
}

// pinStream reads the declared pin cursor in FETCH batches and checks its order.
type pinStream struct {
	ctx   context.Context
	tx    sqlTx
	batch []pinRow
	i     int
	done  bool
	prev  objectstore.Locator
	seen  bool
}

func (p *pinStream) peek() (*pinRow, error) {
	if p.i < len(p.batch) {
		return &p.batch[p.i], nil
	}
	if p.done {
		return nil, nil
	}
	rows, err := p.tx.Query(p.ctx, fmt.Sprintf("FETCH %d FROM backup_pins", pinFetchRows))
	if err != nil {
		return nil, errors.New("backup pins unavailable")
	}
	defer rows.Close()
	p.batch, p.i = p.batch[:0], 0
	for rows.Next() {
		var r pinRow
		if rows.Scan(&r.l.Bucket, &r.l.Key, &r.l.VersionID, &r.l.SHA256, &r.max, &r.own) != nil {
			return nil, errors.New("backup pins unavailable")
		}
		if p.seen && compareReferences(r.l, p.prev) < 0 {
			return nil, errors.New("backup pins out of order")
		}
		p.prev, p.seen = r.l, true
		p.batch = append(p.batch, r)
	}
	if rows.Err() != nil {
		return nil, errors.New("backup pins unavailable")
	}
	// A short batch is the cursor's last; skip the empty FETCH after it.
	p.done = len(p.batch) < pinFetchRows
	if len(p.batch) == 0 {
		return nil, nil
	}
	return &p.batch[0], nil
}

// mergePins calls fn once per reference of the authenticated record m, in order,
// with whether any complete backup pins that exact version and whether backup id
// itself does. A complete pin of the same version with another digest fails
// closed. Repeated pins of one version (one per earlier backup) collapse into
// one match. It needs an open transaction on tx and leaves no cursor behind.
func mergePins(ctx context.Context, tx sqlTx, objects Objects, m manifestRecord, id string, fn func(objectstore.Locator, pinMatch) error) error {
	if _, err := tx.Exec(ctx, pinCursor, id); err != nil {
		return errors.New("backup pins unavailable")
	}
	pins := &pinStream{ctx: ctx, tx: tx, batch: make([]pinRow, 0, pinFetchRows)}
	err := forEachReference(ctx, objects, m, func(l objectstore.Locator) error {
		var match pinMatch
		for {
			pin, err := pins.peek()
			if err != nil {
				return err
			}
			if pin == nil {
				break
			}
			c := compareReferences(pin.l, l)
			if c > 0 {
				break
			}
			if c == 0 {
				if pin.l.SHA256 != l.SHA256 || pin.max != l.SHA256 {
					return errConflictingPin
				}
				match.pinned = true
				match.own = match.own || pin.own
			}
			pins.i++
		}
		return fn(l, match)
	})
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `CLOSE backup_pins`); err != nil {
		return errors.New("backup pins unavailable")
	}
	return nil
}

// insertPins adds one exact pin per locator for backup id in a single statement.
func insertPins(ctx context.Context, tx sqlTx, id string, pins []objectstore.Locator) error {
	if len(pins) == 0 {
		return nil
	}
	buckets, keys, versions, digests := make([]string, len(pins)), make([]string, len(pins)), make([]string, len(pins)), make([]string, len(pins))
	for i, l := range pins {
		buckets[i], keys[i], versions[i], digests[i] = l.Bucket, l.Key, l.VersionID, l.SHA256
	}
	tag, err := tx.Exec(ctx, `INSERT INTO operations.backup_object_versions(backup_id,bucket,object_key,version_id,sha256) SELECT $1::uuid,* FROM unnest($2::text[],$3::text[],$4::text[],$5::text[])`, id, buckets, keys, versions, digests)
	if err != nil || tag.RowsAffected() != int64(len(pins)) {
		return errors.New("backup retention pin failed")
	}
	return nil
}

// pinNewReferences inserts, in batches, a pin for every reference of m that no
// complete backup pins yet, and returns how many it inserted.
func pinNewReferences(ctx context.Context, tx sqlTx, objects Objects, m manifestRecord, id string) (int, error) {
	added := 0
	batch := make([]objectstore.Locator, 0, pinInsertRows)
	err := mergePins(ctx, tx, objects, m, id, func(l objectstore.Locator, match pinMatch) error {
		if match.pinned {
			return nil
		}
		added++
		if batch = append(batch, l); len(batch) < pinInsertRows {
			return nil
		}
		err := insertPins(ctx, tx, id, batch)
		batch = batch[:0]
		return err
	})
	if err == nil {
		err = insertPins(ctx, tx, id, batch)
	}
	return added, err
}

// qualificationProofV2 checks the committed pins of a v2 point. Every reference
// is retained by a complete pin of the same digest; the point's own rows are
// exactly its first-pinned references plus its chunks, segments and manifest.
func qualificationProofV2(ctx context.Context, tx sqlTx, objects Objects, result Result, m manifestRecord) (*QualificationProof, error) {
	ownReferences := 0
	err := mergePins(ctx, tx, objects, m, result.ID, func(_ objectstore.Locator, match pinMatch) error {
		if !match.pinned {
			return errors.New("backup pins incomplete")
		}
		if match.own {
			ownReferences++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	own := append(append(append([]objectstore.Locator{}, m.Chunks...), m.segments...), result.Manifest)
	buckets, keys, versions, digests := make([]string, len(own)), make([]string, len(own)), make([]string, len(own)), make([]string, len(own))
	for i, l := range own {
		buckets[i], keys[i], versions[i], digests[i] = l.Bucket, l.Key, l.VersionID, l.SHA256
	}
	rows, err := tx.Query(ctx, `SELECT (SELECT count(*) FROM operations.backup_object_versions v JOIN unnest($2::text[],$3::text[],$4::text[],$5::text[]) o(bucket,object_key,version_id,sha256) USING (bucket,object_key,version_id,sha256) WHERE v.backup_id=$1::uuid),(SELECT count(*) FROM operations.backup_object_versions WHERE backup_id=$1::uuid)`, result.ID, buckets, keys, versions, digests)
	if err != nil {
		return nil, errors.New("backup pins unavailable")
	}
	var matched, total int
	if !rows.Next() || rows.Scan(&matched, &total) != nil {
		rows.Close()
		return nil, errors.New("backup pins unavailable")
	}
	rows.Close()
	if rows.Err() != nil {
		return nil, errors.New("backup pins unavailable")
	}
	if matched != len(own) || total != ownReferences+len(own) {
		return nil, errors.New("backup pins mismatch")
	}
	return &QualificationProof{SnapshotAt: m.SnapshotAt, Chunks: len(m.Chunks), SourceReferences: m.count, Pins: total}, nil
}
