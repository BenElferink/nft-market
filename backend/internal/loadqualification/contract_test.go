package loadqualification

import (
	"context"
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/rehearsal"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPlanNeverQualifiesTargetProfiles(t *testing.T) {
	p := Planned()
	if p.TargetExecutionAuthorized || len(p.Workloads) != 3 || p.FutureDailyUsers != 10000 || p.ModeledDailySubmissions != 1000 {
		t.Fatal("plan contract changed")
	}
	for _, w := range p.Workloads {
		if w.Executed {
			t.Fatal("future workload presented as executed")
		}
	}
	if p.Workloads[0].RequestsPerSecond != 200 || p.Workloads[0].Seconds != 3600 || p.Workloads[1].RequestsPerSecond != 500 || p.Workloads[1].Seconds != 300 || p.Workloads[2].WorkflowsPerSecond != 2 || p.Workloads[2].Seconds != 300 {
		t.Fatal("canonical planned rates changed")
	}
	m := ProfileMap(nil, false)
	if len(m.Profiles) != 6 || m.ControllerPublication != nil || m.LocalSmokeExecuted || m.LocalSmokeReceiptSHA256 != nil {
		t.Fatal("plan minted execution")
	}
	seen := map[string]bool{}
	for _, p := range m.Profiles {
		key := p.Profile.Key()
		if !p.Profile.Valid() || seen[key] || p.AutomaticSelectionAllowed || p.QualifiedAt != nil || p.TargetFingerprint != nil || p.Status != "unqualified" || len(p.Missing) == 0 {
			t.Fatal("unsafe automatic qualification")
		}
		seen[key] = true
	}
	for _, v := range m.CostComponents {
		if v != nil {
			t.Fatal("unknown cost became known zero")
		}
	}
	receipt := strings.Repeat("a", 64)
	m = ProfileMap(&receipt, true)
	for _, p := range m.Profiles {
		if p.AutomaticSelectionAllowed || p.QualifiedAt != nil {
			t.Fatal("Mac smoke armed a target profile")
		}
	}
	for _, v := range MissingMetrics() {
		if v != nil {
			t.Fatal("unobserved target signal filled")
		}
	}
	if HardLimits().Requests != 160 || HardLimits().Concurrency != 2 || HardLimits().TotalSeconds > 85 || HardLimits().ResponseBytes != 256*1024 {
		t.Fatal("smoke bounds drifted")
	}
}
func TestRejectsNonDisposableInputWithoutPrintingIt(t *testing.T) {
	for _, raw := range []string{"postgresql://secret:never-log@cloud.example/prod", "postgresql://aggro_rehearsal_admin@127.0.0.1:55690/postgres?sslmode=disable", "postgresql://aggro_rehearsal_admin@127.0.0.1:5432/postgres?sslmode=disable&host=example.com"} {
		r := Run(context.Background(), raw)
		if r.LocalExecutionPassed || r.FailureCode != "unsafe_database_url" || len(r.Phases) != 0 {
			t.Fatal("unsafe URL reached smoke")
		}
		b, _ := json.Marshal(r)
		if strings.Contains(string(b), raw) || strings.Contains(string(b), "never-log") {
			t.Fatal("URL leaked to receipt")
		}
	}
}
func TestExclusivePrivateEvidence(t *testing.T) {
	d := t.TempDir()
	if err := os.Chmod(d, 0700); err != nil {
		t.Fatal(err)
	}
	if _, e := WriteJSON(d, "map.json", ProfileMap(nil, false)); e != nil {
		t.Fatal(e)
	}
	st, _ := os.Stat(filepath.Join(d, "map.json"))
	if st.Mode().Perm() != 0600 {
		t.Fatal("public receipt")
	}
	if _, e := WriteJSON(d, "map.json", nil); e == nil {
		t.Fatal("overwrote receipt")
	}
	if _, e := WriteJSON(d, "../escape", nil); e == nil {
		t.Fatal("escaped private directory")
	}
	if err := os.Chmod(d, 0755); err != nil {
		t.Fatal(err)
	}
	if _, e := WriteJSON(d, "unsafe.json", nil); e == nil {
		t.Fatal("accepted public directory")
	}
}
func TestPercentilesAndPartialMeasurements(t *testing.T) {
	if percentile(nil, .95) != nil || *percentile([]float64{10}, .95) != 10 || *percentile([]float64{5, 1, 4, 2, 3}, .95) != 5 {
		t.Fatal("wrong nearest-rank percentile")
	}
	v := 301.0
	f := .94
	m := assess([]Phase{{Name: "popular-cacheable", CachedOnlyP95MS: &v, PopularHitFraction: &f}})
	if m["cachedP95"] != "fail-local" || m["popularCacheHitFraction"] != "fail-local" || m["preparationP95"] != "unmeasured" {
		t.Fatal("failing/absent SLO became a pass")
	}
	if TotalTimeout >= 90*time.Second {
		t.Fatal("command needs a receipt-writing margin before outer deadline")
	}
}

func TestOriginalClaimsCannotDisappearFromInvariantComparison(t *testing.T) {
	before := rehearsal.Snapshot{Invariants: map[string]rehearsal.Digest{"claimsAndWindows": {Rows: 3, SHA256: "original"}}}
	after := rehearsal.Snapshot{Invariants: map[string]rehearsal.Digest{"claimsAndWindows": {Rows: 3, SHA256: "changed"}}}
	if economicEqual(before, after) {
		t.Fatal("original claim/window mutation ignored")
	}
	after.Invariants = map[string]rehearsal.Digest{}
	if economicEqual(before, after) {
		t.Fatal("missing original claim invariant ignored")
	}
}
