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
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
)

const v2ID = "5d0a5e8e-5f3c-4a39-9e43-3b0f3c7b2f04"
const v2Dir = "database/2026-11-25/" + v2ID

func v2Ref(i int) objectstore.Locator {
	return objectstore.Locator{Bucket: "aggro-media-fixture", Key: fmt.Sprintf("media/%06d", i), VersionID: fmt.Sprintf("v+/%d", i), SHA256: fmt.Sprintf("%064x", i), Size: int64(i + 1)}
}

// encodeSegment writes references the way the v2 writer does
// (TestWriterMatchesGoldenSegment).
func encodeSegment(refs ...objectstore.Locator) []byte {
	var b bytes.Buffer
	for _, l := range refs {
		line, _ := json.Marshal(l)
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// putV2 stores a v2 restore point: one dump chunk, the given segment bodies and
// a manifest whose count and digest match them. edit changes the manifest
// struct and editRaw its encoded bytes before the manifest is stored.
func putV2(t *testing.T, objects *memoryObjects, segs [][]byte, edit func(*ManifestV2), editRaw func([]byte) []byte) objectstore.Locator {
	t.Helper()
	ctx := context.Background()
	part, _ := objects.PutBytes(ctx, v2Dir+"/part-000000.dump", []byte("v2 sql archive"), "")
	m := ManifestV2{Version: 2, ID: v2ID, DatabaseIdentity: baseline.Identity, SchemaChecksum: strings.Repeat("a", 64), SnapshotAt: time.Date(2026, 11, 25, 3, 0, 0, 123, time.UTC), Format: "postgresql-18-custom", DumpSHA256: part.SHA256, DumpBytes: part.Size, Chunks: []objectstore.Locator{part}, ReferenceSegments: []objectstore.Locator{}}
	h := sha256.New()
	for i, seg := range segs {
		l, _ := objects.PutBytes(ctx, fmt.Sprintf("%s/references-%06d.ndjson", v2Dir, i), seg, "")
		m.ReferenceSegments = append(m.ReferenceSegments, l)
		m.ReferenceCount += bytes.Count(seg, []byte{'\n'})
		h.Write(seg)
	}
	m.ReferencesSHA256 = hex.EncodeToString(h.Sum(nil))
	if edit != nil {
		edit(&m)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if editRaw != nil {
		edited := editRaw(append([]byte{}, raw...))
		if bytes.Equal(edited, raw) {
			t.Fatal("raw edit did not apply")
		}
		raw = edited
	}
	loc, _ := objects.PutBytes(ctx, v2Dir+"/manifest.json", raw, "")
	return loc
}

func readAll(objects Objects, loc objectstore.Locator) ([]objectstore.Locator, error) {
	var got []objectstore.Locator
	err := ReadReferences(context.Background(), objects, loc, func(l objectstore.Locator) error { got = append(got, l); return nil })
	return got, err
}

func TestV2ManifestReadsAndReconstructs(t *testing.T) {
	refs := []objectstore.Locator{v2Ref(0), v2Ref(1), v2Ref(2), v2Ref(3), v2Ref(4)}
	for name, segs := range map[string][][]byte{
		"no references":  nil,
		"one segment":    {encodeSegment(refs...)},
		"three segments": {encodeSegment(refs[0]), encodeSegment(refs[1], refs[2]), encodeSegment(refs[3:]...)},
	} {
		t.Run(name, func(t *testing.T) {
			objects := &memoryObjects{}
			loc := putV2(t, objects, segs, nil, nil)
			got, err := readAll(objects, loc)
			if err != nil {
				t.Fatal(err)
			}
			want := refs
			if len(segs) == 0 {
				want = nil
			}
			if len(got) != len(want) {
				t.Fatal("v2 references", got)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatal("v2 reference", i, got[i])
				}
			}
			file, err := Reconstruct(context.Background(), objects, loc)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(file)
			file.Close()
			os.Remove(file.Name())
			if string(b) != "v2 sql archive" {
				t.Fatal("v2 dump bytes", string(b))
			}
			m, err := readManifest(context.Background(), objects, loc)
			if err != nil || m.Version != 2 || m.References != nil || m.count != len(got) {
				t.Fatal("v2 record", m, err)
			}
		})
	}
}

func TestV2ManifestTamperRefused(t *testing.T) {
	a, b, c := v2Ref(1), v2Ref(2), v2Ref(3)
	two := [][]byte{encodeSegment(a, b), encodeSegment(c)}
	line := func(l objectstore.Locator) string { j, _ := json.Marshal(l); return string(j) }
	zero := a
	zero.Size = 0
	replace := func(old, new string) func([]byte) []byte {
		return func(r []byte) []byte { return bytes.Replace(r, []byte(old), []byte(new), 1) }
	}
	original := sha256.Sum256(bytes.Join(two, nil))
	segLocs := func(n int) []objectstore.Locator {
		out := make([]objectstore.Locator, n)
		for i := range out {
			out[i] = objectstore.Locator{Bucket: "test-backups", Key: fmt.Sprintf("%s/references-%06d.ndjson", v2Dir, i), VersionID: "opaque-version+fixture", SHA256: strings.Repeat("b", 64), Size: 10}
		}
		return out
	}
	for name, tc := range map[string]struct {
		segs    [][]byte
		edit    func(*ManifestV2)
		editRaw func([]byte) []byte
		want    string
	}{
		"references field":         {two, nil, replace(`"chunks":`, `"references":[],"chunks":`), "invalid backup manifest"},
		"references field only":    {two, nil, replace(`"referenceSegments":`, `"references":`), "invalid backup manifest"},
		"whitespace":               {two, nil, replace(`"version":2,`, `"version": 2,`), "invalid backup manifest"},
		"trailing newline":         {two, nil, func(r []byte) []byte { return append(r, '\n') }, "invalid backup manifest"},
		"other key case":           {two, nil, replace(`"referenceCount"`, `"ReferenceCount"`), "invalid backup manifest"},
		"duplicate key":            {two, nil, replace(`"referenceCount":3`, `"referenceCount":4,"referenceCount":3`), "invalid backup manifest"},
		"segments absent":          {nil, nil, replace(`"referenceSegments":[],`, ``), "invalid backup manifest"},
		"segments null":            {nil, func(m *ManifestV2) { m.ReferenceSegments = nil }, nil, "invalid backup reference segments"},
		"version 3":                {two, func(m *ManifestV2) { m.Version = 3 }, nil, "invalid backup manifest"},
		"other format":             {two, func(m *ManifestV2) { m.Format = "postgresql-17-custom" }, nil, "invalid backup manifest"},
		"dump digest":              {two, func(m *ManifestV2) { m.DumpSHA256 = "x" }, nil, "invalid backup manifest"},
		"id not run directory":     {two, func(m *ManifestV2) { m.ID = "c09e5322-5483-476f-a719-fd177811db66" }, nil, "invalid backup snapshot identity"},
		"non-canonical id":         {two, func(m *ManifestV2) { m.ID = strings.ToUpper(m.ID) }, nil, "invalid backup snapshot identity"},
		"schema checksum":          {two, func(m *ManifestV2) { m.SchemaChecksum = strings.Repeat("A", 64) }, nil, "invalid backup snapshot identity"},
		"chunk name":               {two, func(m *ManifestV2) { m.Chunks[0].Key = v2Dir + "/part-000001.dump" }, nil, "invalid backup chunk sequence"},
		"chunk outside run":        {two, func(m *ManifestV2) { m.Chunks[0].Key = "database/other/part-000000.dump" }, nil, "invalid backup chunk sequence"},
		"count plus one":           {two, func(m *ManifestV2) { m.ReferenceCount++ }, nil, "backup reference count mismatch"},
		"count minus one":          {two, func(m *ManifestV2) { m.ReferenceCount-- }, nil, "backup reference count mismatch"},
		"count above bound":        {two, func(m *ManifestV2) { m.ReferenceCount = maxReferencesV2 + 1 }, nil, "invalid backup reference segments"},
		"negative count":           {two, func(m *ManifestV2) { m.ReferenceCount = -1 }, nil, "invalid backup reference segments"},
		"empty list, count":        {nil, func(m *ManifestV2) { m.ReferenceCount = 1 }, nil, "invalid backup reference segments"},
		"list, zero count":         {two, func(m *ManifestV2) { m.ReferenceCount = 0 }, nil, "invalid backup reference segments"},
		"more segments than refs":  {two, func(m *ManifestV2) { m.ReferenceCount = 1 }, nil, "invalid backup reference segments"},
		"digest format":            {two, func(m *ManifestV2) { m.ReferencesSHA256 = strings.Repeat("A", 64) }, nil, "invalid backup reference segments"},
		"wrong digest":             {two, func(m *ManifestV2) { m.ReferencesSHA256 = strings.Repeat("0", 64) }, nil, "backup references checksum mismatch"},
		"changed segment":          {[][]byte{encodeSegment(a, v2Ref(4)), encodeSegment(v2Ref(5))}, func(m *ManifestV2) { m.ReferencesSHA256 = hex.EncodeToString(original[:]) }, nil, "backup references checksum mismatch"},
		"segment other bucket":     {two, func(m *ManifestV2) { m.ReferenceSegments[0].Bucket = "other-backups" }, nil, "invalid backup reference segments"},
		"segment outside run":      {two, func(m *ManifestV2) { m.ReferenceSegments[0].Key = "database/other/references-000000.ndjson" }, nil, "invalid backup reference segments"},
		"segment name":             {two, func(m *ManifestV2) { m.ReferenceSegments[0].Key = v2Dir + "/refs-000000.ndjson" }, nil, "invalid backup reference segments"},
		"segment index order":      {two, func(m *ManifestV2) { s := m.ReferenceSegments; s[0], s[1] = s[1], s[0] }, nil, "invalid backup reference segments"},
		"segment is a chunk":       {two, func(m *ManifestV2) { m.ReferenceSegments[0] = m.Chunks[0] }, nil, "invalid backup reference segments"},
		"segment is the manifest":  {two, func(m *ManifestV2) { m.ReferenceSegments[0].Key = v2Dir + "/manifest.json" }, nil, "invalid backup reference segments"},
		"segment invalid locator":  {two, func(m *ManifestV2) { m.ReferenceSegments[0].VersionID = "" }, nil, "invalid backup reference segments"},
		"segment above size bound": {two, func(m *ManifestV2) { m.ReferenceSegments[0].Size = referenceSegmentBytes + 1 }, nil, "invalid backup reference segments"},
		"too many segments": {two, func(m *ManifestV2) {
			m.ReferenceSegments = segLocs(maxReferenceSegments + 1)
			m.ReferenceCount = maxReferenceSegments + 1
		}, nil, "invalid backup reference segments"},
		"duplicate line":         {[][]byte{encodeSegment(a, a)}, nil, nil, "backup references out of order at segment 0 line 2"},
		"order across segments":  {[][]byte{encodeSegment(b), encodeSegment(a)}, nil, nil, "backup references out of order at segment 1 line 1"},
		"same key other version": {[][]byte{encodeSegment(objectstore.Locator{Bucket: a.Bucket, Key: a.Key, VersionID: "w", SHA256: a.SHA256, Size: 1}, objectstore.Locator{Bucket: a.Bucket, Key: a.Key, VersionID: "v", SHA256: a.SHA256, Size: 1})}, nil, nil, "backup references out of order at segment 0 line 2"},
		"blank line":             {[][]byte{[]byte(line(a) + "\n\n" + line(b) + "\n")}, nil, nil, "invalid backup reference at segment 0 line 2"},
		"only newline":           {[][]byte{[]byte("\n")}, nil, nil, "invalid backup reference at segment 0 line 1"},
		"missing final newline":  {[][]byte{[]byte(line(a) + "\n" + line(b))}, func(m *ManifestV2) { m.ReferenceCount = 2 }, nil, "invalid backup reference at segment 0 line 2"},
		"crlf":                   {[][]byte{[]byte(line(a) + "\r\n")}, nil, nil, "invalid backup reference at segment 0 line 1"},
		"unknown line field":     {[][]byte{[]byte(strings.TrimSuffix(line(a), "}") + `,"extra":1}` + "\n")}, nil, nil, "invalid backup reference at segment 0 line 1"},
		"line whitespace":        {[][]byte{[]byte(" " + line(a) + "\n")}, nil, nil, "invalid backup reference at segment 0 line 1"},
		"line other key case":    {[][]byte{[]byte(strings.Replace(line(a), `"bucket"`, `"Bucket"`, 1) + "\n")}, nil, nil, "invalid backup reference at segment 0 line 1"},
		"line not json":          {[][]byte{[]byte("not json\n")}, nil, nil, "invalid backup reference at segment 0 line 1"},
		"size-0 locator":         {[][]byte{encodeSegment(a), encodeSegment(zero)}, nil, nil, "invalid backup reference at segment 1 line 1"},
	} {
		t.Run(name, func(t *testing.T) {
			objects := &memoryObjects{}
			loc := putV2(t, objects, tc.segs, tc.edit, tc.editRaw)
			if _, err := readAll(objects, loc); err == nil || err.Error() != tc.want {
				t.Fatalf("ReadReferences: got %v, want %q", err, tc.want)
			}
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			if file, err := Reconstruct(context.Background(), objects, loc); err == nil || err.Error() != tc.want || file != nil {
				t.Fatalf("Reconstruct: got %v, want %q", err, tc.want)
			}
			if left, _ := os.ReadDir(tmp); len(left) != 0 {
				t.Fatal("refused v2 point left a restore file")
			}
		})
	}
	// A segment changed after its locator was recorded fails its own hash.
	objects := &memoryObjects{}
	loc := putV2(t, objects, two, nil, nil)
	objects.data[v2Dir+"/references-000001.ndjson"][5] ^= 1
	if _, err := readAll(objects, loc); err == nil || err.Error() != "backup reference segment 1 unavailable: checksum" {
		t.Fatal("changed segment bytes accepted", err)
	}
}

// streamThenFail writes a segment's bytes and only then fails, as
// objectstore.Store.Copy does when the hash check fails after streaming.
type streamThenFail struct{ *memoryObjects }

func (s streamThenFail) Copy(ctx context.Context, l objectstore.Locator, w io.Writer) error {
	if !strings.HasSuffix(l.Key, ".ndjson") {
		return s.memoryObjects.Copy(ctx, l, w)
	}
	_, _ = w.Write(s.data[l.Key])
	return objectstore.ErrConflict
}

func TestV2SegmentLinesTrustedOnlyAfterCopy(t *testing.T) {
	objects := &memoryObjects{}
	loc := putV2(t, objects, [][]byte{encodeSegment(v2Ref(1), v2Ref(2))}, nil, nil)
	calls := 0
	err := ReadReferences(context.Background(), streamThenFail{objects}, loc, func(objectstore.Locator) error { calls++; return nil })
	if !errors.Is(err, objectstore.ErrConflict) || calls != 0 {
		t.Fatal("lines from an unverified segment reached the caller", calls, err)
	}
	if _, err = Reconstruct(context.Background(), streamThenFail{objects}, loc); !errors.Is(err, objectstore.ErrConflict) {
		t.Fatal("unverified segment reconstructed", err)
	}
}

func TestV2CallbackErrorStopsRead(t *testing.T) {
	objects := &memoryObjects{}
	loc := putV2(t, objects, [][]byte{encodeSegment(v2Ref(1), v2Ref(2)), encodeSegment(v2Ref(3))}, nil, nil)
	stop := errors.New("caller stop")
	calls := 0
	err := ReadReferences(context.Background(), objects, loc, func(objectstore.Locator) error {
		if calls++; calls == 2 {
			return stop
		}
		return nil
	})
	if err != stop || calls != 2 {
		t.Fatal("callback error not returned unchanged", calls, err)
	}
	if err = ReadReferences(context.Background(), objects, loc, nil); err != nil {
		t.Fatal("verify-only read failed", err)
	}
}

// v1 and v2 qualification proofs are exercised against PostgreSQL 18 in
// qualification_test.go; no other manifest version has a proof.
func TestQualificationRefusesUnknownVersion(t *testing.T) {
	if _, err := qualificationProof(context.Background(), nil, nil, Result{}, manifestRecord{Manifest: Manifest{Version: 3}}); err == nil || err.Error() != "qualification manifest version unsupported" {
		t.Fatal("unknown qualification proof attempted", err)
	}
}

// goldenV2Refs covers encodings the canonical checks depend on: HTML-escaped
// characters, U+2028, control characters and non-ASCII keys, "+" and "/" in
// version IDs. Sorted by (bucket, key, versionId) in Go byte order.
func goldenV2Refs() []objectstore.Locator {
	return []objectstore.Locator{
		{Bucket: "aggro-evidence-fixture", Key: "evidence/manifests/" + strings.Repeat("e", 64) + ".json", VersionID: "3HL4kqtJlcpXroDTDmJ+rmSpXd3dIbrHY+MTRCxf3vjVBH40Nr8X8gdRQBpUMLUo", SHA256: strings.Repeat("e", 64), Size: 262144},
		{Bucket: "aggro-media-fixture", Key: "media/<a>&b", VersionID: "v/1+2", SHA256: strings.Repeat("1", 64), Size: 1},
		{Bucket: "aggro-media-fixture", Key: "media/ctl\x01\x7f", VersionID: "v", SHA256: strings.Repeat("2", 64), Size: 2},
		{Bucket: "aggro-media-fixture", Key: "media/sep\u2028\u2029", VersionID: "v", SHA256: strings.Repeat("3", 64), Size: 3},
		{Bucket: "aggro-media-fixture", Key: "media/\u00e9t\u00e9", VersionID: "\u00e9", SHA256: strings.Repeat("4", 64), Size: 4},
	}
}

// TestV2GoldenEncoding fails if encoding/json output drifts between Go releases,
// which would make the canonical checks refuse restore points already written.
func TestV2GoldenEncoding(t *testing.T) {
	refs := goldenV2Refs()
	for i := 1; i < len(refs); i++ {
		if compareReferences(refs[i-1], refs[i]) >= 0 {
			t.Fatal("golden references unsorted", i)
		}
	}
	fresh := &memoryObjects{}
	loc := putV2(t, fresh, [][]byte{encodeSegment(refs...)}, nil, nil)
	golden := &memoryObjects{data: map[string][]byte{}}
	for _, name := range []string{"manifest.json", "part-000000.dump", "references-000000.ndjson"} {
		b, err := os.ReadFile("testdata/v2/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(b, fresh.data[v2Dir+"/"+name]) {
			t.Fatalf("%s encoding drifted from testdata/v2", name)
		}
		golden.data[v2Dir+"/"+name] = b
	}
	got, err := readAll(golden, loc)
	if err != nil || len(got) != len(refs) {
		t.Fatal("golden v2 point unreadable", err)
	}
	for i := range refs {
		if got[i] != refs[i] {
			t.Fatal("golden reference", i, got[i])
		}
	}
}

// A manifest stored under a chunk or segment name collides with that object.
func TestV2ManifestKeyCollisionRefused(t *testing.T) {
	ctx := context.Background()
	for name, want := range map[string]string{"part-000000.dump": "invalid backup chunk sequence", "references-000000.ndjson": "invalid backup reference segments"} {
		objects := &memoryObjects{}
		loc := putV2(t, objects, [][]byte{encodeSegment(v2Ref(1))}, nil, nil)
		collided, _ := objects.PutBytes(ctx, v2Dir+"/"+name, objects.data[loc.Key], "")
		if _, err := readAll(objects, collided); err == nil || err.Error() != want {
			t.Fatalf("manifest at %s: got %v, want %q", name, err, want)
		}
	}
}

// The caller never receives more references than the manifest declares.
func TestV2CountBoundsCallback(t *testing.T) {
	objects := &memoryObjects{}
	loc := putV2(t, objects, [][]byte{encodeSegment(v2Ref(1), v2Ref(2)), encodeSegment(v2Ref(3))}, func(m *ManifestV2) { m.ReferenceCount = 2 }, nil)
	calls := 0
	err := ReadReferences(context.Background(), objects, loc, func(objectstore.Locator) error { calls++; return nil })
	if err == nil || err.Error() != "backup reference count mismatch" || calls != 2 {
		t.Fatal("references beyond the declared count reached the caller", calls, err)
	}
}

// shortWrite reports success after writing only part of a segment.
type shortWrite struct {
	*memoryObjects
	n int
}

func (s shortWrite) Copy(ctx context.Context, l objectstore.Locator, w io.Writer) error {
	if !strings.HasSuffix(l.Key, ".ndjson") {
		return s.memoryObjects.Copy(ctx, l, w)
	}
	_, _ = w.Write(s.data[l.Key][:s.n])
	return nil
}

func TestV2ShortSegmentRefused(t *testing.T) {
	objects := &memoryObjects{}
	loc := putV2(t, objects, [][]byte{encodeSegment(v2Ref(1), v2Ref(2))}, nil, nil)
	full := len(objects.data[v2Dir+"/references-000000.ndjson"])
	for _, n := range []int{0, 1, full / 2, full - 1} {
		calls := 0
		err := ReadReferences(context.Background(), shortWrite{objects, n}, loc, func(objectstore.Locator) error { calls++; return nil })
		if err == nil || !strings.HasPrefix(err.Error(), "invalid backup reference at segment 0 line ") || calls != 0 {
			t.Fatal("short segment accepted", n, calls, err)
		}
	}
}
