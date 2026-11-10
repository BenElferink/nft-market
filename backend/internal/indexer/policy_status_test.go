package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func policyFixture(t testing.TB, value any) (string, string) {
	t.Helper()
	raw, err := cardano.Encode(value)
	if err != nil {
		t.Fatal(err)
	}
	var script common.NativeScript
	if err = cardano.Decode(raw, &script); err != nil {
		t.Fatal(err)
	}
	return script.Hash().String(), hex.EncodeToString(raw)
}

func TestPolicyStatusExpiryBoundaryAndFutureOpening(t *testing.T) {
	now := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	slot, _ := provider.CurrentSlot("mainnet", now)
	for _, tc := range []struct {
		name   string
		script any
		locked bool
		expiry bool
	}{
		{"future", []any{5, slot + 1}, false, true},
		{"exact-boundary", []any{5, slot}, true, true},
		{"past", []any{5, slot - 1}, true, true},
		{"after-future-is-open", []any{4, slot + 100}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, wire := policyFixture(t, tc.script)
			got := policyStatus(p, wire, "mainnet", now)
			if got["policyLocked"] != tc.locked || (got["policyExpiresAt"] != nil) != tc.expiry {
				t.Fatalf("wrong status %v", got)
			}
		})
	}
}

func TestHistoryMintPublishesPolicyBeforeCatalogFinalization(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p, wire := policyFixture(t, []any{1, []any{[]any{0, make([]byte, 28)}, []any{5, 30000000}}})
	raw := historyRawTx(strings.Repeat("b", 64), []any{}, []any{}, store.Document{p: store.Document{"41": json.Number("1")}})
	raw["scripts"] = store.Document{p: store.Document{"language": "native", "cbor": wire}}
	persistHistoryFixture(t, e, Block{Slot: 23000000, Transactions: []store.Document{raw}})
	row, err := e.DB.Collection(ctx, p)
	if err != nil || row["policyLocked"] != true || row["policyExpiresAt"] == nil || row["policyCheckedAt"] == nil || row["assetsComplete"] != false || row["catalogCursorSlot"] != nil {
		t.Fatalf("policy did not flow through native projection: %v %v", row, err)
	}
	// Hash mismatch is optional unknown evidence, never a fabricated lock.
	p2 := strings.Repeat("c", 56)
	raw = historyRawTx(strings.Repeat("d", 64), []any{}, []any{}, store.Document{p2: store.Document{"41": json.Number("1")}})
	raw["scripts"] = store.Document{p2: store.Document{"language": "native", "cbor": wire}}
	persistHistoryFixture(t, e, Block{Slot: 23000001, Transactions: []store.Document{raw}})
	row, err = e.DB.Collection(ctx, p2)
	if err != nil || row["policyLocked"] != nil {
		t.Fatalf("mismatched policy classified: %v %v", row, err)
	}
}

func TestPolicyStatusRefreshBoundedAndIndependent(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.KoiosURL = "https://koios.fixture"
	scripts := map[string]store.Document{}
	for n := 0; n < 18; n++ {
		key := make([]byte, 28)
		key[0] = byte(n)
		p, _ := policyFixture(t, []any{0, key})
		if err := store.EnsureCollection(ctx, e.DB.Pool, p); err != nil {
			t.Fatal(err)
		}
		scripts[p] = store.Document{"type": "sig", "keyHash": hex.EncodeToString(key)}
	}
	calls := 0
	e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(r *http.Request) (*http.Response, error) {
		calls++
		b, _ := io.ReadAll(r.Body)
		if len(b) > 1024 {
			t.Fatalf("public payload exceeds limit: %d", len(b))
		}
		var body struct {
			Hashes []string `json:"_script_hashes"`
		}
		if err := json.Unmarshal(b, &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Hashes) != 16 {
			t.Fatal("unbounded refresh", len(body.Hashes))
		}
		rows := []store.Document{}
		for _, p := range body.Hashes {
			rows = append(rows, store.Document{"script_hash": p, "value": scripts[p]})
		}
		return upstreamJSON(rows), nil
	})}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "policy-status"})); err != nil {
		t.Fatal(err)
	}
	var known, pending, history int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM collections WHERE policy_locked=false AND body ? 'policyCheckedAt'),(SELECT count(*) FROM indexer_jobs WHERE queue='chain-indexer-policy' AND payload->>'kind'='policy-status' AND finished_at IS NULL AND run_at>now()),(SELECT count(*) FROM chain_history_cursor)`).Scan(&known, &pending, &history); err != nil {
		t.Fatal(err)
	}
	if known != 16 || pending != 1 || calls != 1 || history != 0 {
		t.Fatalf("refresh changed scope: known=%d pending=%d calls=%d history=%d", known, pending, calls, history)
	}
}

func TestPolicyStatusUnknownClearsOnlyUnverifiedLegacyFlag(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.KoiosURL = "https://koios.fixture"
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 0, 0)
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE collections SET policy_locked=true,body=body||'{"policyLocked":true}'::jsonb`); err != nil {
		t.Fatal(err)
	}
	e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(*http.Request) (*http.Response, error) { return upstreamJSON([]store.Document{}), nil })}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "policy-status"})); err != nil {
		t.Fatal(err)
	}
	row, err := e.DB.Collection(ctx, p)
	if err != nil || row["policyLocked"] != nil || row["policyCheckedAt"] == nil {
		t.Fatalf("unverified legacy flag survived: %v %v", row, err)
	}
	var pending int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE finished_at IS NULL`).Scan(&pending); err != nil || pending != 0 {
		t.Fatal("unknown did not cool down", pending, err)
	}
}

func TestPolicyStatusOutageDefersWithoutBlockingFailures(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.KoiosURL = "https://koios.fixture"
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 0, 0)
	e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	job := claimWork(t, e, Work{Kind: "policy-status"})
	if err := e.Process(ctx, job); err != nil {
		t.Fatal(err)
	}
	var pending, failures int
	var later bool
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM indexer_jobs WHERE id=$1 AND finished_at IS NULL AND attempts=0),(SELECT count(*) FROM queue_failures),(SELECT run_at>now()+interval '4 minutes' FROM indexer_jobs WHERE id=$1)`, job.ID).Scan(&pending, &failures, &later); err != nil {
		t.Fatal(err)
	}
	row, err := e.DB.Collection(ctx, p)
	if err != nil || pending != 1 || failures != 0 || !later || row["policyCheckedAt"] != nil {
		t.Fatal("optional outage poisoned state", pending, failures, later, row, err)
	}
}
