package rehearsal

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCutoverIdentityBinding(t *testing.T) {
	want := CutoverIdentity{"123456789", 16384}
	for _, tc := range []struct {
		name string
		got  CutoverIdentity
		ok   bool
	}{
		{"same", want, true}, {"other system", CutoverIdentity{"987654321", 16384}, false},
		{"other database", CutoverIdentity{"123456789", 16385}, false},
		{"unknown", CutoverIdentity{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sameCutoverIdentity(want, tc.got); (got == nil) != tc.ok {
				t.Fatalf("identity guard: %v", got)
			}
		})
	}
}
func checkpointFixture(t *testing.T) CutoverCheckpoint {
	t.Helper()
	inv, e := Inventory()
	if e != nil {
		t.Fatal(e)
	}
	c := CutoverCheckpoint{SchemaVersion: 1, Kind: "local-pg16-frozen-cutover", CapturedAt: time.Now().UTC(), Source: CutoverIdentity{"123", 16384}, Target: CutoverIdentity{"456", 16384}, SourceSnapshot: Snapshot{Tables: map[string]Digest{"public.signed_write_receipts": {1, strings.Repeat("a", 64)}}}, Migrations: inv, DiagnosticBindingSHA256: strings.Repeat("b", 64)}
	c.EmptyTargetControls = []CutoverEmptyControl{{"enum", 20001, 1, true, true, true}, {"domain", 20002, 1, true, true, true}}
	for i, r := range cutoverRoles() {
		c.Actors = append(c.Actors, CutoverActor{Role: r, PID: uint32(i + 1)})
	}
	return c
}
func writeCheckpointFixture(t *testing.T, c CutoverCheckpoint) (string, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "checkpoint.json")
	if e := WriteCutoverJSON(p, c); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	s := sha256.Sum256(b)
	return p, hex.EncodeToString(s[:])
}
func TestCutoverPrivateImmutableCheckpoint(t *testing.T) {
	p, h := writeCheckpointFixture(t, checkpointFixture(t))
	if _, e := ReadCutoverCheckpoint(p, h); e != nil {
		t.Fatal(e)
	}
	if e := WriteCutoverJSON(p, checkpointFixture(t)); e == nil {
		t.Fatal("existing immutable checkpoint overwritten")
	}
	if _, e := ReadCutoverCheckpoint(p, strings.Repeat("0", 64)); e == nil {
		t.Fatal("wrong checkpoint hash accepted")
	}
	if e := os.Chmod(p, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := ReadCutoverCheckpoint(p, h); e == nil {
		t.Fatal("public-readable checkpoint accepted")
	}
}
func TestCutoverCheckpointRejectsIncompleteProvenance(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*CutoverCheckpoint)
	}{
		{"duplicate role", func(c *CutoverCheckpoint) { c.Actors[1].Role = c.Actors[0].Role }},
		{"unobserved process", func(c *CutoverCheckpoint) { c.Actors[0].PID = 0 }},
		{"unknown role", func(c *CutoverCheckpoint) { c.Actors[0].Role = "unexpected" }},
		{"same cluster", func(c *CutoverCheckpoint) { c.Target.SystemID = c.Source.SystemID }},
		{"missing data digest", func(c *CutoverCheckpoint) { c.SourceSnapshot.Tables = nil }},
		{"missing time", func(c *CutoverCheckpoint) { c.CapturedAt = time.Time{} }},
		{"different migration bytes", func(c *CutoverCheckpoint) { c.Migrations[0].SHA256 = strings.Repeat("0", 64) }},
		{"missing enum/domain proof", func(c *CutoverCheckpoint) { c.EmptyTargetControls = nil }},
		{"duplicate enum proof", func(c *CutoverCheckpoint) { c.EmptyTargetControls[1].ObjectKind = "enum" }},
		{"unobserved object", func(c *CutoverCheckpoint) { c.EmptyTargetControls[0].ObjectOID = 0 }},
		{"no namespace dependency", func(c *CutoverCheckpoint) { c.EmptyTargetControls[0].NamespaceDependencies = 0 }},
		{"old guard did not reproduce", func(c *CutoverCheckpoint) { c.EmptyTargetControls[0].LegacyTableFunctionGuardPassed = false }},
		{"enum not refused", func(c *CutoverCheckpoint) { c.EmptyTargetControls[0].GuardRefused = false }},
		{"domain remains present", func(c *CutoverCheckpoint) { c.EmptyTargetControls[1].RemovedBeforeTransfer = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := checkpointFixture(t)
			tc.change(&c)
			p, h := writeCheckpointFixture(t, c)
			if _, e := ReadCutoverCheckpoint(p, h); e == nil {
				t.Fatal("incomplete provenance accepted")
			}
		})
	}
}
func TestCutoverCheckpointStrictJSONAndSymlink(t *testing.T) {
	p, _ := writeCheckpointFixture(t, checkpointFixture(t))
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	for _, suffix := range []string{"{}", "\nnull"} {
		q := filepath.Join(t.TempDir(), "trailing.json")
		v := append(append([]byte{}, b...), []byte(suffix)...)
		if e = os.WriteFile(q, v, 0600); e != nil {
			t.Fatal(e)
		}
		h := sha256.Sum256(v)
		if _, e = ReadCutoverCheckpoint(q, hex.EncodeToString(h[:])); e == nil {
			t.Fatal("trailing JSON accepted")
		}
	}
	q := filepath.Join(t.TempDir(), "link.json")
	if e = os.Symlink(p, q); e != nil {
		t.Fatal(e)
	}
	h := sha256.Sum256(b)
	if _, e = ReadCutoverCheckpoint(q, hex.EncodeToString(h[:])); e == nil {
		t.Fatal("symlink checkpoint accepted")
	}
}
