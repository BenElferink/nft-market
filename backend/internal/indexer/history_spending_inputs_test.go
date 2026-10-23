package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func TestCanonicalSpendingRefsRejectsIncompleteOrAmbiguousIdentity(t *testing.T) {
	a := cardano.Ref{TxHash: strings.Repeat("a", 64), Index: 1}
	b := cardano.Ref{TxHash: strings.Repeat("b", 64)}
	for _, scenario := range []string{"valid", "empty", "missing-source", "duplicate", "wire-order", "uppercase", "bad-index", "overflow", "unavailable", "malformed"} {
		t.Run(scenario, func(t *testing.T) {
			refs := []cardano.Ref{a, b}
			switch scenario {
			case "empty":
				refs = []cardano.Ref{}
			case "missing-source":
				refs = refs[1:]
			case "duplicate":
				refs = []cardano.Ref{a, a, b}
			case "wire-order":
				refs = []cardano.Ref{b, a}
			case "uppercase":
				refs[1].TxHash = strings.Repeat("B", 64)
			case "bad-index":
				refs[1].Index = 65536
			case "overflow":
				refs = make([]cardano.Ref, 257)
			}
			raw := store.JSON(refs)
			if scenario == "unavailable" {
				raw = nil
			} else if scenario == "malformed" {
				raw = []byte(`{"inputs":[]}`)
			}
			names, ok := canonicalSpendingRefs(raw, a)
			if ok != (scenario == "valid") || (ok && (len(names) != 2 || names[0] != a.String() || names[1] != b.String())) {
				t.Fatal("ambiguous canonical input evidence", names, ok)
			}
		})
	}
}

func TestCanonicalJPGV2SpendingScriptsRequireCompleteIndexedMap(t *testing.T) {
	a, b, funding := strings.Repeat("a", 64)+"#0", strings.Repeat("b", 64)+"#0", strings.Repeat("f", 64)+"#0"
	for _, scenario := range []string{"pair-with-funding", "wallet-with-funding", "missing", "empty", "non-object", "bad-index", "noncanonical-index", "out-of-range", "wrong-branch", "missing-source", "extra-script"} {
		t.Run(scenario, func(t *testing.T) {
			raw := json.RawMessage(`{"0":"d87a80","1":"d87a80"}`)
			switch scenario {
			case "wallet-with-funding":
				raw = json.RawMessage(`{"1":"d87a80"}`)
			case "missing":
				raw = nil
			case "empty":
				raw = json.RawMessage(`{}`)
			case "non-object":
				raw = json.RawMessage(`[]`)
			case "bad-index":
				raw = json.RawMessage(`{"x":"d87a80"}`)
			case "noncanonical-index":
				raw = json.RawMessage(`{"01":"d87a80"}`)
			case "out-of-range":
				raw = json.RawMessage(`{"3":"d87a80"}`)
			case "wrong-branch":
				raw = json.RawMessage(`{"1":"d87980"}`)
			case "missing-source":
				raw = json.RawMessage(`{"0":"d87a80"}`)
			case "extra-script":
				raw = json.RawMessage(`{"0":"d87a80","1":"d87a80","2":"d87a80"}`)
			}
			_, ok := canonicalJPGV2SpendingScripts(raw, []string{a, b, funding}, cardano.Ref{TxHash: strings.Repeat("b", 64)})
			if ok != (scenario == "pair-with-funding" || scenario == "wallet-with-funding") {
				t.Fatal("ambiguous script input map admitted", string(raw), ok)
			}
		})
	}
}

func TestHistorySpendingInputsRetentionSchemaAndAtomicity(t *testing.T) {
	for _, scenario := range []string{"inputs", "empty", "collateral"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			address := historyAddress(t, "1")
			e.Venues = []Venue{{Venue: "jpg-v3", Address: address}}
			a, b, hash := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
			raw := historyRawTx(hash, []any{historyBatchInput(b), historyBatchInput(a)}, []any{historyRawOutput(address, "2000000", "", "", "")}, nil)
			raw["redeemers"] = []any{historyBatchRedeemer(1, "d87a80")}
			if scenario == "empty" {
				raw["inputs"] = []any{}
				raw["redeemers"] = []any{}
			} else if scenario == "collateral" {
				raw["spends"], raw["collaterals"] = "collaterals", []any{historyBatchInput(a)}
				raw["collateralReturn"] = historyRawOutput(address, "2000000", "", "", "")
			}
			block := Block{Slot: 100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{raw}}
			crash := errors.New("spending inputs retention rollback")
			if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				if err := e.persistHistoryBlock(ctx, tx, block); err != nil {
					return err
				}
				return crash
			}); !errors.Is(err, crash) {
				t.Fatal("retention did not reach rollback", err)
			}
			var count int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM chain_history_transactions)+(SELECT count(*) FROM chain_history_outputs)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("canonical input identity escaped transaction rollback", count, err)
			}
			persistHistoryFixture(t, e, block)
			var stored, redeemers json.RawMessage
			var absent bool
			if err := e.DB.Pool.QueryRow(ctx, `SELECT spending_inputs,spending_redeemers,spending_inputs IS NULL AND spending_redeemers IS NULL FROM chain_history_transactions WHERE transaction_id=$1`, hash).Scan(&stored, &redeemers, &absent); err != nil || absent != (scenario == "collateral") {
				t.Fatal("failed/successful transaction evidence identity changed", string(stored), absent, err)
			}
			if scenario == "inputs" {
				var refs []cardano.Ref
				if err := json.Unmarshal(stored, &refs); err != nil || len(refs) != 2 || refs[0].TxHash != a || refs[1].TxHash != b {
					t.Fatal("wire order was retained instead of ledger input order", string(stored), err)
				}
				var scripts map[int]string
				if err := json.Unmarshal(redeemers, &scripts); err != nil || len(scripts) != 1 || scripts[1] != "d87a80" {
					t.Fatal("complete spend-redeemer index identity changed", string(redeemers), err)
				}
			} else if scenario == "empty" && (string(stored) != "[]" || string(redeemers) != "{}") {
				t.Fatal("known empty inputs became unavailable", string(stored))
			}
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET spending_inputs='{}'::jsonb WHERE transaction_id=$1`, hash); err == nil {
				t.Fatal("schema accepted a non-array canonical input identity")
			}
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET spending_redeemers='[]'::jsonb WHERE transaction_id=$1`, hash); err == nil {
				t.Fatal("schema accepted a non-object script input map")
			}
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET spending_inputs=NULL WHERE transaction_id=$1`, hash); err != nil {
				t.Fatal("additive migration rejected unavailable old evidence", err)
			}
		})
	}
}
