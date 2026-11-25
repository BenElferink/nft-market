package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/objectstore"
)

// loadV1Fixture stores testdata/v1, written by the v1 writer before #304, in a
// fake object store and returns the manifest's receipt locator.
func loadV1Fixture(t *testing.T) (*memoryObjects, objectstore.Locator) {
	t.Helper()
	var loc objectstore.Locator
	raw, err := os.ReadFile("testdata/v1/locator.json")
	if err != nil || json.Unmarshal(raw, &loc) != nil {
		t.Fatal("fixture locator", err)
	}
	objects := &memoryObjects{data: map[string][]byte{}}
	for _, name := range []string{"manifest.json", "part-000000.dump", "part-000001.dump", "part-000002.dump"} {
		b, err := os.ReadFile(filepath.Join("testdata/v1", name))
		if err != nil {
			t.Fatal(err)
		}
		objects.data[path.Dir(loc.Key)+"/"+name] = b
	}
	return objects, loc
}

func TestV1FixtureReconstructsUnchanged(t *testing.T) {
	ctx := context.Background()
	objects, loc := loadV1Fixture(t)
	file, err := Reconstruct(ctx, objects, loc)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(file)
	file.Close()
	os.Remove(file.Name())
	var want []byte
	for i := range 3 {
		b, _ := os.ReadFile(filepath.Join("testdata/v1", fmt.Sprintf("part-%06d.dump", i)))
		want = append(want, b...)
	}
	sum := sha256.Sum256(got)
	if !bytes.Equal(got, want) || len(got) != 40000 || hex.EncodeToString(sum[:]) != "9270f21ab7db2b567c24cd1c9387e17b9ba03de3b3e4f8d33c0fd3e57f753ad8" {
		t.Fatal("v1 fixture reconstructed differently", len(got))
	}
	m, err := readManifest(ctx, objects, loc)
	if err != nil {
		t.Fatal(err)
	}
	// The v1 struct still encodes exactly what the v1 writer wrote.
	if raw, _ := json.Marshal(m.Manifest); !bytes.Equal(raw, objects.data[loc.Key]) {
		t.Fatal("v1 manifest no longer round-trips")
	}
	var refs []objectstore.Locator
	if err = ReadReferences(ctx, objects, loc, func(l objectstore.Locator) error { refs = append(refs, l); return nil }); err != nil {
		t.Fatal(err)
	}
	want3 := []string{"aggro-evidence-fixture/media/z/last@v3", "aggro-media-fixture/cardano/aaaa/banner/0001@3HL4kqtJlcpXroDTDmJ+rmSpXd3dIbrHY+MTRCxf3vjVBH40Nr8X8gdRQBpUMLUo", "aggro-media-fixture/cardano/bbbb/avatar/0002@null-safe.version-2"}
	if len(refs) != len(want3) {
		t.Fatal("v1 references", refs)
	}
	for i, l := range refs {
		if l.Bucket+"/"+l.Key+"@"+l.VersionID != want3[i] || l != m.References[i] {
			t.Fatal("v1 reference", i, l)
		}
	}
}

func TestV1FixtureTamperRefused(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		edit func(raw []byte) []byte
		want string
	}{
		"v2 field": {func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"chunks":`), []byte(`"referenceSegments":[],"chunks":`), 1)
		}, "invalid backup manifest"},
		"unknown version": {func(b []byte) []byte { return bytes.Replace(b, []byte(`"version":1`), []byte(`"version":3`), 1) }, "invalid backup manifest"},
		"trailing value":  {func(b []byte) []byte { return append(b, []byte(`{}`)...) }, "invalid backup manifest"},
		"other identity": {func(b []byte) []byte {
			return bytes.Replace(b, []byte(`aggro-render-v1`), []byte(`aggro-render-v0`), 1)
		}, "invalid backup manifest"},
		"short dump": {func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"dumpBytes":40000`), []byte(`"dumpBytes":39999`), 1)
		}, "invalid backup chunk sequence"},
		"chunk outside run": {func(b []byte) []byte {
			return bytes.Replace(b, []byte(`/part-000001.dump`), []byte(`x/part-000001.dump`), 1)
		}, "invalid backup chunk sequence"},
		"bad reference": {func(b []byte) []byte { return bytes.Replace(b, []byte(`"size":77`), []byte(`"size":0`), 1) }, "invalid backup reference"},
	} {
		t.Run(name, func(t *testing.T) {
			objects, loc := loadV1Fixture(t)
			raw := tc.edit(append([]byte{}, objects.data[loc.Key]...))
			if bytes.Equal(raw, objects.data[loc.Key]) {
				t.Fatal("edit did not apply")
			}
			loc, _ = objects.PutBytes(ctx, loc.Key, raw, "")
			if _, err := Reconstruct(ctx, objects, loc); err == nil || err.Error() != tc.want {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
	// Bytes that differ from the receipt's digest, or a changed chunk, never restore.
	objects, loc := loadV1Fixture(t)
	objects.data[loc.Key][10] ^= 1
	if _, err := Reconstruct(ctx, objects, loc); err == nil {
		t.Fatal("manifest differing from its receipt accepted")
	}
	objects, loc = loadV1Fixture(t)
	objects.data[path.Dir(loc.Key)+"/part-000001.dump"][0] ^= 1
	if _, err := Reconstruct(ctx, objects, loc); err == nil {
		t.Fatal("changed chunk accepted")
	}
}
