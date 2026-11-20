package rehearsal

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
)

func TestPrivateObjectsPersistImmutableVersionAndBoundedRanges(t *testing.T) {
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	f, e := OpenObjects(dir)
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	o, e := f.Create(ctx, "private-fixture", "evidence/one", []byte{1, 2, 3, 4})
	if e != nil {
		t.Fatal(e)
	}
	reopened, e := OpenObjects(dir)
	if e != nil {
		t.Fatal(e)
	}
	got, p, e := reopened.Range(ctx, "private-fixture", "evidence/one", o.VersionID, 1, 2)
	if e != nil || got != o || !bytes.Equal(p, []byte{2, 3}) {
		t.Fatal(got, p, e)
	}
	if duplicate, e := f.Create(ctx, "private-fixture", "evidence/one", []byte{1, 2, 3, 4}); e != nil || duplicate != o {
		t.Fatal(duplicate, e)
	}
	if _, e = f.Create(ctx, "private-fixture", "evidence/one", []byte{4, 3, 2, 1}); !errors.Is(e, archive.ErrConflict) {
		t.Fatal("immutable conflict missing", e)
	}
	if _, _, e = f.Range(ctx, "private-fixture", "evidence/one", "1", 0, 1); !errors.Is(e, evidence.ErrUnavailable) {
		t.Fatal("version mismatch accepted", e)
	}
	if _, _, e = f.Range(ctx, "private-fixture", "evidence/one", o.VersionID, 3, 2); e == nil {
		t.Fatal("range overflow accepted")
	}
	if e = os.WriteFile(f.path("private-fixture", "evidence/one"), []byte(`{"bucket":"wrong"}`), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e = f.Range(ctx, "private-fixture", "evidence/one", o.VersionID, 0, 1); e == nil {
		t.Fatal("changed metadata accepted")
	}
}
func TestArtifactsAndRestoreComparisonFailClosed(t *testing.T) {
	d := Digest{1, "known"}
	base := Snapshot{map[string]Digest{"orders": d, "operations.platform_change_fence": d}, map[string]Digest{"viewDefinitions": d, "columnACL": d, "databaseACL": d}, map[string]Digest{"unknown": d}}
	for _, changed := range []Snapshot{{map[string]Digest{}, base.Catalog, base.Invariants}, {map[string]Digest{"orders": d, "operations.platform_change_fence": {1, "changed"}}, base.Catalog, base.Invariants}, {base.Tables, map[string]Digest{"viewDefinitions": d}, base.Invariants}, {base.Tables, base.Catalog, map[string]Digest{"unknown": {1, "changed"}}}} {
		if Equal(base, changed) == nil {
			t.Fatal("restore drift accepted")
		}
	}
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	if _, e := ArtifactPath(dir, "../overwrite"); e == nil {
		t.Fatal("artifact escaped private output")
	}
	target := filepath.Join(dir, "report.json")
	if e := os.WriteFile(target, []byte(`{"schemaVersion":1,"kind":"local-pg18-fixture"} {}`), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := ReadReport(target); e == nil {
		t.Fatal("trailing report content accepted")
	}
	if e := WriteReport(target, Report{}); !os.IsExist(e) {
		t.Fatal("prior artifact overwritten", e)
	}
}
