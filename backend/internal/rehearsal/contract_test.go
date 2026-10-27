package rehearsal

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
)

func TestLocalScopeRejectsRemoteRoutingAndReusedTarget(t *testing.T) {
	good := "postgresql://aggro_rehearsal_admin@127.0.0.1:55192/postgres?sslmode=disable"
	if _, e := LocalURL(good); e != nil {
		t.Fatal(e)
	}
	bad := []string{strings.Replace(good, "127.0.0.1", "prod.internal", 1), strings.Replace(good, "55192", "55690", 1), strings.Replace(good, "@", ":secret@", 1), good + "&host=remote", good + "&sslmode=disable", strings.Replace(good, "/postgres", "/aggro", 1), strings.Replace(good, "sslmode=disable", "sslmode=require", 1)}
	for _, raw := range bad {
		if _, e := LocalURL(raw); e == nil {
			t.Fatal("accepted connection outside disposable fixture scope")
		}
	}
	if Pair(good, good) == nil {
		t.Fatal("same source/target server accepted")
	}
}
func TestInventoryIncludesEveryActualPhaseAndConcurrentName(t *testing.T) {
	inv, e := Inventory()
	if e != nil {
		t.Fatal(e)
	}
	seen := map[string]bool{}
	for _, m := range inv {
		if seen[m.ID] || len(m.SHA256) != 64 {
			t.Fatal(m)
		}
		seen[m.ID] = true
		if strings.HasPrefix(m.ID, "concurrent/") && (m.Index == "" || m.Phase != "concurrent-after-transactional") {
			t.Fatal(m)
		}
	}
	for _, id := range []string{"029_historical_transaction_fee.sql", "030_provider_admission.sql", "031_evidence_archive.sql", "032_evidence_retention.sql", "033_worker_lease.sql", "034_pipeline_stream.sql", "036_capacity_controller.sql", "037_console_runtime.sql", "038_operator_maintenance.sql", "039_operator_capabilities.sql", "040_console_periodic.sql", "041_provider_session_recovery.sql", "042_console_provider_recovery.sql", "concurrent/042_console_provider_deferred_jobs.sql", "concurrent/042_console_provider_recovery_recent.sql"} {
		if !seen[id] {
			t.Fatal("source phase omitted", id)
		}
	}
}
func TestPrivateObjectsPersistImmutableGenerationAndBoundedRanges(t *testing.T) {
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
	got, p, e := reopened.Range(ctx, "private-fixture", "evidence/one", o.Generation, 1, 2)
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
		t.Fatal("generation mismatch accepted", e)
	}
	if _, _, e = f.Range(ctx, "private-fixture", "evidence/one", o.Generation, 3, 2); e == nil {
		t.Fatal("range overflow accepted")
	}
	if e = os.WriteFile(f.path("private-fixture", "evidence/one"), []byte(`{"bucket":"wrong"}`), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e = f.Range(ctx, "private-fixture", "evidence/one", o.Generation, 0, 1); e == nil {
		t.Fatal("changed metadata accepted")
	}
}
func TestArtifactsAndRestoreComparisonFailClosed(t *testing.T) {
	d := Digest{1, "known"}
	base := Snapshot{map[string]Digest{"orders": d, "console_observe.sql_observer": d}, map[string]Digest{"viewDefinitions": d, "columnACL": d, "databaseACL": d}, map[string]Digest{"unknown": d}}
	for _, changed := range []Snapshot{{map[string]Digest{}, base.Catalog, base.Invariants}, {map[string]Digest{"orders": d, "console_observe.sql_observer": {1, "changed"}}, base.Catalog, base.Invariants}, {base.Tables, map[string]Digest{"viewDefinitions": d}, base.Invariants}, {base.Tables, base.Catalog, map[string]Digest{"unknown": {1, "changed"}}}} {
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
	if e := os.WriteFile(target, []byte(`{"schemaVersion":1,"kind":"local-pg16-preparation"} {}`), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := ReadReport(target); e == nil {
		t.Fatal("trailing report content accepted")
	}
	if e := WriteReport(target, Report{}); !os.IsExist(e) {
		t.Fatal("prior artifact overwritten", e)
	}
}
