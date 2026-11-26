package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// fakeRef is one row of referenceQuery.
type fakeRef struct {
	kind int
	l    objectstore.Locator
	body []byte
}

type fakeRefRows struct {
	pgx.Rows
	next func(int) (fakeRef, bool)
	i    int
	cur  fakeRef
}

func (r *fakeRefRows) Next() bool {
	var ok bool
	r.cur, ok = r.next(r.i)
	r.i++
	return ok
}
func (r *fakeRefRows) Scan(d ...any) error {
	*d[0].(*int) = r.cur.kind
	*d[1].(*string), *d[2].(*string), *d[3].(*string), *d[4].(*string) = r.cur.l.Bucket, r.cur.l.Key, r.cur.l.VersionID, r.cur.l.SHA256
	*d[5].(*int64), *d[6].(*[]byte) = r.cur.l.Size, r.cur.body
	return nil
}
func (r *fakeRefRows) Err() error { return nil }
func (r *fakeRefRows) Close()     {}

type fakePinRows struct {
	pgx.Rows
	tx   *fakeTx
	left int
	cur  pinRow
}

func (r *fakePinRows) Next() bool {
	if r.left == 0 || r.tx.pins == nil {
		return false
	}
	var ok bool
	if r.cur, ok = r.tx.pins(r.tx.pos); ok {
		r.tx.pos++
		r.left--
	}
	return ok
}
func (r *fakePinRows) Scan(d ...any) error {
	high := r.cur.max
	if high == "" {
		high = r.cur.l.SHA256
	}
	*d[0].(*string), *d[1].(*string), *d[2].(*string), *d[3].(*string), *d[4].(*string) = r.cur.l.Bucket, r.cur.l.Key, r.cur.l.VersionID, r.cur.l.SHA256, high
	*d[5].(*bool) = r.cur.own
	return nil
}
func (r *fakePinRows) Err() error { return nil }
func (r *fakePinRows) Close()     {}

// fakeTx serves referenceQuery and the pin cursor from generators and counts
// pin inserts, so the writer and merge run without a database.
type fakeTx struct {
	refs                       func(int) (fakeRef, bool)
	pins                       func(int) (pinRow, bool)
	pos                        int
	open                       bool
	declares, closes, fetches  int
	inserts, inserted, dropped int
	keep                       bool
	kept                       []objectstore.Locator
}

func (f *fakeTx) Query(_ context.Context, sql string, _ ...any) (pgx.Rows, error) {
	switch {
	case sql == referenceQuery && f.refs != nil:
		return &fakeRefRows{next: f.refs}, nil
	case sql == fmt.Sprintf("FETCH %d FROM backup_pins", pinFetchRows) && f.open:
		f.fetches++
		return &fakePinRows{tx: f, left: pinFetchRows}, nil
	}
	return nil, errors.New("unexpected query")
}

func (f *fakeTx) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	switch {
	case sql == pinCursor && !f.open:
		f.open, f.pos = true, 0
		f.declares++
		return pgconn.NewCommandTag("DECLARE CURSOR"), nil
	case sql == "CLOSE backup_pins" && f.open:
		f.open = false
		f.closes++
		return pgconn.NewCommandTag("CLOSE CURSOR"), nil
	case strings.HasPrefix(sql, "INSERT INTO operations.backup_object_versions"):
		b, k, v, s := args[1].([]string), args[2].([]string), args[3].([]string), args[4].([]string)
		f.inserts++
		f.inserted += len(b)
		if f.keep {
			for i := range b {
				f.kept = append(f.kept, objectstore.Locator{Bucket: b[i], Key: k[i], VersionID: v[i], SHA256: s[i]})
			}
		}
		return pgconn.NewCommandTag(fmt.Sprintf("INSERT 0 %d", len(b)-f.dropped)), nil
	}
	return pgconn.CommandTag{}, errors.New("unexpected statement")
}

func refRows(refs ...fakeRef) func(int) (fakeRef, bool) {
	return func(i int) (fakeRef, bool) {
		if i >= len(refs) {
			return fakeRef{}, false
		}
		return refs[i], true
	}
}

func media(refs ...objectstore.Locator) func(int) (fakeRef, bool) {
	rows := make([]fakeRef, len(refs))
	for i, l := range refs {
		rows[i] = fakeRef{l: l}
	}
	return refRows(rows...)
}

func pinRows(pins ...pinRow) func(int) (pinRow, bool) {
	return func(i int) (pinRow, bool) {
		if i >= len(pins) {
			return pinRow{}, false
		}
		return pins[i], true
	}
}

func okVerify(context.Context, objectstore.Locator) error { return nil }

func testWriter(objects Objects, options Options) *segmentWriter {
	if options.VerifyReference == nil {
		options.VerifyReference = okVerify
	}
	return newSegmentWriter(context.Background(), objects, "test-backups", v2Dir, options)
}

func readRecord(t *testing.T, objects Objects, m manifestRecord) []objectstore.Locator {
	t.Helper()
	var got []objectstore.Locator
	if err := forEachReference(context.Background(), objects, m, func(l objectstore.Locator) error { got = append(got, l); return nil }); err != nil {
		t.Fatal("written segments unreadable", err)
	}
	return got
}

func TestWriterSegmentsRoundTrip(t *testing.T) {
	refs := make([]objectstore.Locator, 50)
	for i := range refs {
		refs[i] = v2Ref(10 + i) // equal-length lines
	}
	line, _ := json.Marshal(refs[0])
	lineBytes := len(line) + 1
	for name, limit := range map[string]int{"exactly full segments": 5 * lineBytes, "partial last segment": 7*lineBytes - 1, "one segment": referenceSegmentBytes} {
		t.Run(name, func(t *testing.T) {
			objects := &memoryObjects{}
			m, err := writeReferences(context.Background(), &fakeTx{refs: media(refs...)}, testWriter(objects, Options{segmentBytes: limit}))
			if err != nil {
				t.Fatal(err)
			}
			if m.count != len(refs) || len(m.segments) == 0 {
				t.Fatal("record", m.count, len(m.segments))
			}
			h := sha256.New()
			for i, seg := range m.segments {
				b := objects.data[seg.Key]
				if seg.Key != fmt.Sprintf("%s/references-%06d.ndjson", v2Dir, i) || int(seg.Size) > limit || len(b) == 0 || b[len(b)-1] != '\n' {
					t.Fatal("segment", i, seg.Key, seg.Size)
				}
				h.Write(b)
			}
			if name == "exactly full segments" && len(m.segments) != 10 {
				t.Fatal("empty or extra trailing segment", len(m.segments))
			}
			if hex.EncodeToString(h.Sum(nil)) != m.digest {
				t.Fatal("aggregate digest")
			}
			got := readRecord(t, objects, m)
			if len(got) != len(refs) {
				t.Fatal("round trip", len(got))
			}
			for i := range got {
				if got[i] != refs[i] {
					t.Fatal("reference", i)
				}
			}
		})
	}
}

// The writer's segment bytes are exactly the golden encoding the v2 reader
// fixture (#304) was built from.
func TestWriterMatchesGoldenSegment(t *testing.T) {
	objects := &memoryObjects{}
	m, err := writeReferences(context.Background(), &fakeTx{refs: media(goldenV2Refs()...)}, testWriter(objects, Options{}))
	if err != nil || len(m.segments) != 1 {
		t.Fatal(err)
	}
	golden, err := os.ReadFile("testdata/v2/references-000000.ndjson")
	if err != nil || !bytes.Equal(objects.data[m.segments[0].Key], golden) {
		t.Fatal("writer segment differs from testdata/v2", err)
	}
}

func TestWriterZeroReferences(t *testing.T) {
	objects := &memoryObjects{}
	m, err := writeReferences(context.Background(), &fakeTx{refs: media()}, testWriter(objects, Options{}))
	empty := sha256.Sum256(nil)
	if err != nil || m.segments == nil || len(m.segments) != 0 || m.count != 0 || m.digest != hex.EncodeToString(empty[:]) || len(objects.data) != 0 {
		t.Fatal("zero references", m, err)
	}
}

func TestWriterDedupesAndRefuses(t *testing.T) {
	a, b, c := v2Ref(1), v2Ref(2), v2Ref(3)
	changed := b
	changed.SHA256 = strings.Repeat("f", 64)
	resized := b
	resized.Size++
	invalid := c
	invalid.VersionID = "null"
	objects := &memoryObjects{}
	m, err := writeReferences(context.Background(), &fakeTx{refs: media(a, b, b, b, c)}, testWriter(objects, Options{}))
	if err != nil || m.count != 3 {
		t.Fatal("identical duplicates not collapsed", m.count, err)
	}
	for name, tc := range map[string]struct {
		refs    []objectstore.Locator
		options Options
		want    string
	}{
		"other digest":       {[]objectstore.Locator{a, b, changed}, Options{}, "conflicting source object digest"},
		"other size":         {[]objectstore.Locator{a, b, resized}, Options{}, "conflicting source object digest"},
		"out of order":       {[]objectstore.Locator{b, a}, Options{}, "backup source references out of order"},
		"invalid locator":    {[]objectstore.Locator{a, invalid}, Options{}, "invalid pinned source object"},
		"count bound":        {[]objectstore.Locator{a, b, c}, Options{maxReferences: 2}, "backup source reference bound exceeded"},
		"count at bound":     {[]objectstore.Locator{a, b, b}, Options{maxReferences: 2}, ""},
		"segment bound":      {[]objectstore.Locator{a, b, c}, Options{maxSegments: 2, segmentBytes: 200}, "backup reference segment bound exceeded"},
		"line above segment": {[]objectstore.Locator{a}, Options{segmentBytes: 20}, "invalid pinned source object"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := writeReferences(context.Background(), &fakeTx{refs: media(tc.refs...)}, testWriter(&memoryObjects{}, tc.options))
			if (tc.want == "" && err != nil) || (tc.want != "" && (err == nil || err.Error() != tc.want)) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
	// Upload failures name the segment, as chunk failures do.
	for want, objects := range map[string]Objects{
		"backup reference segment 0 upload failed":     &memoryObjects{fail: true},
		"backup reference segment 0 identity conflict": &conflictObjects{},
		"backup reference segment 0 identity mismatch": &wrongKeyObjects{},
	} {
		if _, err := writeReferences(context.Background(), &fakeTx{refs: media(a)}, testWriter(objects, Options{})); err == nil || err.Error() != want {
			t.Fatalf("got %v, want %q", err, want)
		}
	}
	// Every reference is HEAD-checked; an unverifiable one or no verifier fails.
	failing := Options{VerifyReference: func(_ context.Context, l objectstore.Locator) error {
		if l == c {
			return errors.New("missing")
		}
		return nil
	}}
	if _, err := writeReferences(context.Background(), &fakeTx{refs: media(a, b, c)}, testWriter(&memoryObjects{}, failing)); err == nil || err.Error() != "pinned source object verification failed" {
		t.Fatal("unverifiable reference accepted", err)
	}
	w := newSegmentWriter(context.Background(), &memoryObjects{}, "test-backups", v2Dir, Options{})
	if _, err := writeReferences(context.Background(), &fakeTx{refs: media(a)}, w); err == nil {
		t.Fatal("reference accepted without a verifier")
	}
}

func evidenceRows(t *testing.T, edit func(*archive.Manifest)) (pack, doc fakeRef, packDigest string) {
	t.Helper()
	packDigest = strings.Repeat("c", 64)
	m := archive.Manifest{SchemaVersion: 1, Bucket: "aggro-evidence-fixture", Object: "evidence/packs/" + packDigest + ".gzpack", VersionID: "pack+v", PackSHA256: packDigest, CompressedLength: 4096}
	if edit != nil {
		edit(&m)
	}
	body, _ := json.Marshal(m)
	sum := sha256.Sum256(body)
	docSHA := hex.EncodeToString(sum[:])
	pack = fakeRef{kind: 1, l: objectstore.Locator{Bucket: "aggro-evidence-fixture", Key: "evidence/packs/" + packDigest + ".gzpack", VersionID: "pack+v", SHA256: docSHA, Size: 4096}, body: body}
	doc = fakeRef{kind: 2, l: objectstore.Locator{Bucket: "aggro-evidence-fixture", Key: "evidence/manifests/" + docSHA + ".json", VersionID: "doc+v", SHA256: docSHA, Size: int64(len(body))}}
	return pack, doc, packDigest
}

func TestWriterEvidenceRows(t *testing.T) {
	pack, doc, packDigest := evidenceRows(t, nil)
	objects := &memoryObjects{}
	m, err := writeReferences(context.Background(), &fakeTx{refs: refRows(doc, pack)}, testWriter(objects, Options{}))
	if err != nil {
		t.Fatal(err)
	}
	got := readRecord(t, objects, m)
	if len(got) != 2 || got[0] != doc.l || got[1].SHA256 != packDigest || got[1].Key != pack.l.Key || got[1].Size != 4096 {
		t.Fatal("evidence references", got)
	}
	for name, row := range map[string]fakeRef{
		"pack digest field": func() fakeRef {
			p, _, _ := evidenceRows(t, func(m *archive.Manifest) { m.Object = "evidence/packs/other.gzpack" })
			return p
		}(),
		"compressed length": func() fakeRef {
			p, _, _ := evidenceRows(t, func(m *archive.Manifest) { m.CompressedLength = 1 })
			return p
		}(),
		"body digest":   func() fakeRef { p := pack; p.l.SHA256 = strings.Repeat("0", 64); return p }(),
		"body not json": func() fakeRef { p := pack; p.body = []byte("x"); return p }(),
		"unknown kind":  func() fakeRef { p := pack; p.kind = 3; return p }(),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := writeReferences(context.Background(), &fakeTx{refs: refRows(doc, row)}, testWriter(&memoryObjects{}, Options{})); err == nil {
				t.Fatal("bad evidence row accepted")
			}
		})
	}
}

func writeRecord(t *testing.T, objects Objects, refs ...objectstore.Locator) manifestRecord {
	t.Helper()
	m, err := writeReferences(context.Background(), &fakeTx{refs: media(refs...)}, testWriter(objects, Options{segmentBytes: 400}))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMergePinsMatchesSortedPins(t *testing.T) {
	a, b, c, d := v2Ref(1), v2Ref(3), v2Ref(5), v2Ref(7)
	objects := &memoryObjects{}
	m := writeRecord(t, objects, a, b, c, d)
	unreferenced := v2Ref(4)
	tx := &fakeTx{pins: pinRows(pinRow{l: v2Ref(0)}, pinRow{l: a}, pinRow{l: a, own: true}, pinRow{l: a}, pinRow{l: unreferenced}, pinRow{l: c, own: true}, pinRow{l: v2Ref(9)})}
	var got []pinMatch
	if err := mergePins(context.Background(), tx, objects, m, v2ID, func(_ objectstore.Locator, match pinMatch) error { got = append(got, match); return nil }); err != nil {
		t.Fatal(err)
	}
	want := []pinMatch{{true, true}, {false, false}, {true, true}, {false, false}}
	if len(got) != len(want) || tx.declares != 1 || tx.closes != 1 || tx.open {
		t.Fatal("merge", got, tx.declares, tx.closes)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatal("match", i, got[i])
		}
	}
	other := c
	other.SHA256 = strings.Repeat("e", 64)
	for name, tc := range map[string]struct {
		pins []pinRow
		want string
	}{
		"other digest":   {[]pinRow{{l: a}, {l: other}}, "conflicting backup pin"},
		"other highest":  {[]pinRow{{l: c, max: other.SHA256}}, "conflicting backup pin"},
		"other lowest":   {[]pinRow{{l: other, max: c.SHA256}}, "conflicting backup pin"},
		"one of many":    {[]pinRow{{l: c}, {l: other}, {l: c}}, "conflicting backup pin"},
		"pins unordered": {[]pinRow{{l: c}, {l: a}}, "backup pins out of order"},
	} {
		t.Run(name, func(t *testing.T) {
			tx := &fakeTx{pins: pinRows(tc.pins...)}
			if err := mergePins(context.Background(), tx, objects, m, v2ID, func(objectstore.Locator, pinMatch) error { return nil }); err == nil || err.Error() != tc.want {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
	// A reference changed after upload never reaches the merge as trusted.
	seg := m.segments[0].Key
	objects.data[seg][3] ^= 1
	if err := mergePins(context.Background(), &fakeTx{}, objects, m, v2ID, func(objectstore.Locator, pinMatch) error { return nil }); err == nil {
		t.Fatal("changed segment merged")
	}
	objects.data[seg][3] ^= 1
}

// Many earlier v1 days pin the same versions; the merge reads them in FETCH
// batches and inserts only the versions no complete backup pins.
func TestPinNewReferencesAcrossBatches(t *testing.T) {
	const n, days = 25000, 3
	refs := make([]objectstore.Locator, n)
	for i := range refs {
		refs[i] = v2Ref(i)
	}
	objects := &memoryObjects{}
	m, err := writeReferences(context.Background(), &fakeTx{refs: media(refs...)}, testWriter(objects, Options{}))
	if err != nil {
		t.Fatal(err)
	}
	// References 0..19999 are pinned by each of three days; the last 5,000 are new.
	pins := make([]pinRow, 0, 20000*days)
	for i := range 20000 {
		for range days {
			pins = append(pins, pinRow{l: refs[i]})
		}
	}
	tx := &fakeTx{pins: pinRows(pins...), keep: true}
	added, err := pinNewReferences(context.Background(), tx, objects, m, v2ID)
	if err != nil || added != 5000 || tx.inserted != 5000 || tx.inserts != 1 || tx.fetches != len(pins)/pinFetchRows+1 {
		t.Fatal("new references", added, tx.inserted, tx.inserts, tx.fetches, err)
	}
	for i, l := range tx.kept {
		if want := refs[20000+i]; l.Key != want.Key || l.SHA256 != want.SHA256 {
			t.Fatal("inserted pin", i, l)
		}
	}
	// With nothing pinned, inserts are batched.
	tx = &fakeTx{}
	if added, err = pinNewReferences(context.Background(), tx, objects, m, v2ID); err != nil || added != n || tx.inserts != 3 || tx.inserted != n {
		t.Fatal("batched inserts", added, tx.inserts, err)
	}
	// An insert that writes fewer rows than asked fails closed.
	tx = &fakeTx{dropped: 1}
	if _, err = pinNewReferences(context.Background(), tx, objects, m, v2ID); err == nil || err.Error() != "backup retention pin failed" {
		t.Fatal("short insert accepted", err)
	}
}

func TestNewReferencesZeroIsReported(t *testing.T) {
	zero := 0
	raw, err := json.Marshal(Result{SourceReferences: 3, DumpBytes: 1, Chunks: 1, NewReferences: &zero, ReferenceSegments: 1})
	if err != nil || !bytes.Contains(raw, []byte(`"newReferences":0`)) || !bytes.Contains(raw, []byte(`"referenceSegments":1`)) {
		t.Fatalf("receipt %s", raw)
	}
}

// Objects whose Copy streams a changed segment but reports success never
// make the writer's record trusted: the aggregate digest still binds it.
type changedCopy struct{ *memoryObjects }

func (c changedCopy) Copy(ctx context.Context, l objectstore.Locator, w io.Writer) error {
	b := append([]byte{}, c.data[l.Key]...)
	b[0] ^= 1
	_, err := w.Write(b)
	return err
}

func TestMergeRefusesChangedSegmentBytes(t *testing.T) {
	objects := &memoryObjects{}
	m := writeRecord(t, objects, v2Ref(1), v2Ref(2))
	if err := mergePins(context.Background(), &fakeTx{}, changedCopy{objects}, m, v2ID, func(objectstore.Locator, pinMatch) error { return nil }); err == nil {
		t.Fatal("changed segment bytes merged")
	}
}
