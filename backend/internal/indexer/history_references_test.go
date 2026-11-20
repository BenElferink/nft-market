package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func TestHistoryReferenceInputWireIdentityAndFailures(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, scenario := range []string{"valid", "missing", "malformed", "duplicate", "overlap", "overlap-duplicate", "overlap-collateral", "self", "bad-hash", "bad-index", "overflow", "collateral"} {
		t.Run(scenario, func(t *testing.T) {
			raw := historyRawTx(b, []any{historyBatchInput(a)}, []any{}, nil)
			reference := store.Document{"transaction": store.Document{"id": strings.Repeat("c", 64)}, "index": json.Number("17")}
			raw["references"] = []any{reference}
			wantError := false
			switch scenario {
			case "missing":
				delete(raw, "references")
			case "malformed":
				raw["references"], wantError = nil, true
			case "duplicate":
				raw["references"], wantError = []any{reference, reference}, true
			case "overlap":
				// Ledger-legal at PV7-8 and PV11+; history is already validated.
				raw["references"] = []any{historyBatchInput(a)}
			case "overlap-duplicate":
				raw["references"], wantError = []any{historyBatchInput(a), historyBatchInput(a)}, true
			case "overlap-collateral":
				raw["spends"], raw["collaterals"] = "collaterals", []any{historyBatchInput(a)}
				raw["references"] = []any{historyBatchInput(a)}
			case "self":
				raw["references"], wantError = []any{historyBatchInput(b)}, true
			case "bad-hash":
				reference["transaction"], wantError = store.Document{"id": "invalid"}, true
			case "bad-index":
				reference["index"], wantError = json.Number("65536"), true
			case "overflow":
				raw["references"], wantError = make([]any, 65536), true
			case "collateral":
				raw["spends"], raw["collaterals"] = "collaterals", []any{}
			}
			decoded, err := decodeHistoryTransaction(raw, Block{}, "mainnet")
			if (err != nil) != wantError {
				t.Fatal(decoded, err)
			}
			if scenario == "valid" && (len(decoded.References) != 1 || decoded.References[0].TxHash != strings.Repeat("c", 64) || decoded.References[0].Index != 17 || !decoded.Successful) {
				t.Fatal("reference identity changed", decoded)
			}
			if scenario == "overlap" && (len(decoded.Inputs) != 1 || decoded.Inputs[0].TxHash != a || len(decoded.References) != 1 || decoded.References[0].TxHash != a || decoded.References[0].Index != 0) {
				t.Fatal("overlapping reference lost", decoded)
			}
			if (scenario == "collateral" || scenario == "overlap-collateral") && (decoded.Successful || len(decoded.References) != 0 || len(decoded.Redeemers) != 0) {
				t.Fatal("phase-2 failure retained ordinary settlement proof", decoded)
			}
		})
	}
}

func TestHistoryReferenceLedgerOrderAndAtomicity(t *testing.T) {
	for _, scenario := range []string{"created-before", "spent-after", "spent-before", "rollback", "spend-and-reference"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			f := tokenRiotIndexerFixture(t)
			config := f.Configuration
			create := historyRawTx(config.TxHash, []any{}, []any{tokenRiotRawOutput(config)}, nil)
			use := historyRawTx(strings.Repeat("a", 64), []any{}, []any{historyRawOutput(historyAddress(t, "1"), "2000000", "", "", "")}, nil)
			use["references"] = []any{store.Document{"transaction": store.Document{"id": config.TxHash}, "index": 0}}
			consume := historyRawTx(strings.Repeat("b", 64), []any{historyBatchInput(config.TxHash)}, []any{}, nil)
			transactions := []store.Document{create, use}
			if scenario == "spent-after" {
				transactions = append(transactions, consume)
			} else if scenario == "spent-before" {
				transactions = []store.Document{create, consume, use}
			}
			if scenario == "spend-and-reference" {
				// One transaction both spends and references the known output.
				both := historyRawTx(strings.Repeat("c", 64), []any{historyBatchInput(config.TxHash)}, []any{}, nil)
				both["references"] = []any{store.Document{"transaction": store.Document{"id": config.TxHash}, "index": 0}}
				transactions = []store.Document{create, both}
			}
			lookups := 0
			crash := errors.New("rollback reference evidence")
			err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				counted := &historyInputCountingTx{Tx: tx}
				if err := e.persistHistoryBlock(ctx, counted, Block{Slot: 100, Hash: strings.Repeat("f", 64), Transactions: transactions}); err != nil {
					return err
				}
				lookups = counted.lookups
				if scenario == "rollback" {
					return crash
				}
				return nil
			})
			wantError := scenario == "spent-before" || scenario == "rollback"
			if (err != nil) != wantError || (!wantError && lookups != 1) {
				t.Fatal("ordered reference lookup", lookups, err)
			}
			var count int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_outputs`).Scan(&count); err != nil || (wantError && count != 0) || (!wantError && count != 1) {
				t.Fatal("reference retention/atomicity", count, err)
			}
			if !wantError {
				var row provider.Match
				var created int32
				var spent *int32
				if err = e.DB.Pool.QueryRow(ctx, `SELECT body,created_tx_index,spent_tx_index FROM chain_history_outputs WHERE outref=$1`, cardano.Ref{TxHash: config.TxHash, Index: 0}.String()).Scan(&row, &created, &spent); err != nil || created != 0 || (scenario == "spent-after" && (spent == nil || *spent != 2)) || (scenario == "spend-and-reference" && (spent == nil || *spent != 1)) || row.Datum != config.DatumCBOR || row.DatumHash != config.DatumHash || row.Value.Assets[cardano.TokenRiotConfigUnit] != "1" {
					t.Fatal("configuration bytes or ledger position changed", row, created, spent, err)
				}
				if scenario == "spend-and-reference" {
					outref := cardano.Ref{TxHash: config.TxHash, Index: 0}.String()
					var spendTx string
					var spending, references []cardano.Ref
					if err = e.DB.Pool.QueryRow(ctx, `SELECT o.spend_tx,t.spending_inputs,t.reference_inputs FROM chain_history_outputs o JOIN chain_history_transactions t ON t.transaction_id=o.spend_tx WHERE o.outref=$1`, outref).Scan(&spendTx, &spending, &references); err != nil || spendTx != strings.Repeat("c", 64) || len(spending) != 1 || spending[0].String() != outref || len(references) != 1 || references[0].String() != outref {
						t.Fatal("overlapping input/reference not persisted", spendTx, spending, references, err)
					}
				}
			}
		})
	}
}
