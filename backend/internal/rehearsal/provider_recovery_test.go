package rehearsal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecoveryOriginBindsActualPhysicalPortAndRejectsRouting(t *testing.T) {
	p, err := recoveryPort("127.0.0.1:55741")
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256([]byte("ogmios|127.0.0.1:55741"))
	if p.Network != "mainnet" || p.Provider != "ogmios" || p.ID != hex.EncodeToString(want[:]) {
		t.Fatal("fixture origin does not bind production provider's opaque identity", p)
	}
	other, err := recoveryPort("127.0.0.1:55742")
	if err != nil || other.ID == p.ID {
		t.Fatal("new endpoint reused the transferred budget", other, err)
	}
	for _, raw := range []string{"localhost:55741", "127.0.0.2:55741", "[::1]:55741", "http://127.0.0.1:55741", "127.0.0.1:055741", "127.0.0.1:55690", "127.0.0.1:80", "127.0.0.1:65536", "127.0.0.1:55741/path", "127.0.0.1:55741?x=1", "127.0.0.1:55741#other", "credential@127.0.0.1:55741", "", "127.0.0.1"} {
		if _, err := recoveryPort(raw); err == nil {
			t.Fatal("unbound fixture routing accepted", raw)
		}
	}
}

func TestRecoveryWaitHonorsNativeAbsoluteDeadlinesAndBound(t *testing.T) {
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	if waited, err := recoveryWait(context.Background(), now, now.Add(-time.Second)); err != nil || waited != 0 {
		t.Fatal("already-due deadline was delayed/reset", waited, err)
	}
	for _, pair := range [][2]time.Time{{{}, now}, {now, {}}, {now, now.Add(3*time.Second + time.Nanosecond)}} {
		if _, err := recoveryWait(context.Background(), pair[0], pair[1]); err == nil {
			t.Fatal("unknown/excessive native deadline accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := recoveryWait(ctx, now, now.Add(time.Second)); !errors.Is(err, context.Canceled) {
		t.Fatal("deadline cancellation ignored", err)
	}
	if waited, err := recoveryWait(context.Background(), now, now.Add(time.Millisecond)); err != nil || waited < time.Millisecond {
		t.Fatal("future native deadline was bypassed", waited, err)
	}
}

func TestRecoveryReadyClocksPreserveIndependentProducerOrder(t *testing.T) {
	created := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	finished := created.Add(time.Second)
	ready := finished.Add(time.Microsecond)
	for _, clocks := range [][2]time.Time{{ready, ready}, {ready, ready.Add(time.Microsecond)}, {ready.Add(time.Microsecond), ready}, {finished, finished}} {
		if !recoveryReadyClocksValid(created, finished, clocks[0], clocks[1]) {
			t.Fatal("valid independent ready clocks were reordered or rejected", clocks)
		}
	}
	for _, clocks := range [][4]time.Time{
		{{}, finished, ready, ready}, {created, {}, ready, ready},
		{created, finished, {}, ready}, {created, finished, ready, {}},
		{created, created.Add(-time.Nanosecond), ready, ready},
		{created, finished, finished.Add(-time.Nanosecond), ready},
		{created, finished, ready, finished.Add(-time.Nanosecond)},
	} {
		if recoveryReadyClocksValid(clocks[0], clocks[1], clocks[2], clocks[3]) {
			t.Fatal("missing or causally invalid recovery clock accepted", clocks)
		}
	}
}

func TestRecoverySnapshotRejectsLostHistoryDeadlinesSequenceAndDeferredJob(t *testing.T) {
	one := Digest{1, strings.Repeat("a", 64)}
	base := Snapshot{Tables: map[string]Digest{"operations.provider_session_recovery_episodes": {3, one.SHA256}, "operations.provider_session_recovery_attempts": {14, one.SHA256}, "operations.provider_admission_ports": {4, one.SHA256}, "operations.indexer_jobs": one}, Catalog: map[string]Digest{"sequence:provider_session_recovery_episodes_id_seq": one, "sequence:provider_admission_waiters_sequence_seq": one, "constraints": one, "functionACL": one}, Invariants: map[string]Digest{"providerRecovery": one, "providerDeferredJob": one}}
	for _, section := range []string{"table", "catalog", "invariant"} {
		var values map[string]Digest
		switch section {
		case "table":
			values = base.Tables
		case "catalog":
			values = base.Catalog
		case "invariant":
			values = base.Invariants
		}
		for key := range values {
			t.Run(section+"/"+key, func(t *testing.T) {
				b, _ := json.Marshal(base)
				var changed Snapshot
				if err := json.Unmarshal(b, &changed); err != nil {
					t.Fatal(err)
				}
				m := changed.Tables
				if section == "catalog" {
					m = changed.Catalog
				} else if section == "invariant" {
					m = changed.Invariants
				}
				d := m[key]
				d.SHA256 = strings.Repeat("0", 64)
				m[key] = d
				if Equal(base, changed) == nil {
					t.Fatal("changed recovery/deadline/sequence/role/job digest accepted")
				}
				delete(m, key)
				if Equal(base, changed) == nil {
					t.Fatal("omitted recovery state accepted")
				}
			})
		}
	}
}

func TestRecoveryReportRetainsDistinctPreAndPostContinuationSnapshots(t *testing.T) {
	before := Snapshot{Tables: map[string]Digest{"operations.provider_session_recovery_attempts": {14, "before"}}}
	after := Snapshot{Tables: map[string]Digest{"operations.provider_session_recovery_attempts": {15, "after"}}}
	r := Report{SchemaVersion: 1, Kind: "local-pg18-fixture", Snapshot: before, RecoveryMutationControls: []string{"backoff"}, RecoveryContinuation: &RecoveryContinuation{Kind: "local-loopback-restored-recovery", Before: before, After: after, PriorCandidateToken: 43, SuccessorToken: 44, SubmissionDispatches: 1}}
	p := filepath.Join(t.TempDir(), "preparation.json")
	if err := WriteReport(p, r); err != nil {
		t.Fatal(err)
	}
	got, err := ReadReport(p)
	if err != nil || got.RecoveryContinuation == nil {
		t.Fatal("strict report decoder lost new fields", err)
	}
	if got.Snapshot.Tables["operations.provider_session_recovery_attempts"].Rows != 14 || got.RecoveryContinuation.Before.Tables["operations.provider_session_recovery_attempts"].Rows != 14 || got.RecoveryContinuation.After.Tables["operations.provider_session_recovery_attempts"].Rows != 15 || got.RecoveryContinuation.PhysicalClosureProved || got.RecoveryContinuation.ProviderBillingKnown || got.RecoveryContinuation.SubmissionAcknowledged || got.RecoveryContinuation.SubmissionRetrySafe {
		t.Fatal("continuation relabeled original equality or fabricated live/retry proof")
	}
	if data, err := os.ReadFile(p); err != nil || !strings.Contains(string(data), `"providerRecoveryContinuation"`) {
		t.Fatal("continuation not emitted", err)
	}
}
