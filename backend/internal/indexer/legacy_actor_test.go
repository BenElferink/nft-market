package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
)

func TestHistoryRequiredExtraSignatoriesWireIdentityAndFailures(t *testing.T) {
	key := strings.Repeat("ab", 28)
	for _, scenario := range []string{"valid", "missing", "empty", "multiple", "malformed", "not-array", "not-key", "uppercase", "duplicate", "bad-key", "overflow", "collateral"} {
		t.Run(scenario, func(t *testing.T) {
			raw := historyRawTx(strings.Repeat("b", 64), []any{}, []any{}, nil)
			raw["requiredExtraSignatories"] = []any{key}
			wantError := false
			switch scenario {
			case "missing":
				delete(raw, "requiredExtraSignatories")
			case "empty":
				raw["requiredExtraSignatories"] = []any{}
			case "multiple":
				raw["requiredExtraSignatories"] = []any{key, strings.Repeat("cd", 28)}
			case "malformed":
				raw["requiredExtraSignatories"], wantError = nil, true
			case "not-array":
				raw["requiredExtraSignatories"], wantError = key, true
			case "not-key":
				raw["requiredExtraSignatories"], wantError = []any{17}, true
			case "uppercase":
				raw["requiredExtraSignatories"], wantError = []any{strings.ToUpper(key)}, true
			case "duplicate":
				raw["requiredExtraSignatories"], wantError = []any{key, key}, true
			case "bad-key":
				raw["requiredExtraSignatories"], wantError = []any{strings.Repeat("ab", 27)}, true
			case "overflow":
				raw["requiredExtraSignatories"], wantError = make([]any, 65536), true
			case "collateral":
				raw["spends"], raw["collaterals"] = "collaterals", []any{}
				raw["requiredExtraSignatories"] = "ignored failed-transaction body"
			}
			decoded, err := decodeHistoryTransaction(raw, Block{}, "mainnet")
			if (err != nil) != wantError {
				t.Fatal(decoded, err)
			}
			if scenario == "valid" && (len(decoded.RequiredExtraSignatories) != 1 || decoded.RequiredExtraSignatories[0] != key) {
				t.Fatal("body actor changed", decoded)
			}
			if (scenario == "missing" || scenario == "collateral") && decoded.RequiredExtraSignatories != nil {
				t.Fatal("unavailable or failed body evidence acquired an actor", decoded)
			}
			if scenario == "empty" && decoded.RequiredExtraSignatories == nil {
				t.Fatal("explicit empty signer list lost its identity")
			}
		})
	}
}

func TestLegacyFillResidualRequiresActualBodyActor(t *testing.T) {
	actor := strings.Repeat("22", 28)
	for _, kind := range []string{"asset", "collection"} {
		for _, scenario := range []string{"valid", "missing-actor", "malformed-actor", "uppercase-actor", "different-actor", "offeror-actor", "missing-seller", "unrelated-change", "split-actor-payout", "actor-is-fixed-payee", "actor-fixed-underpayment"} {
			t.Run(kind+"/"+scenario, func(t *testing.T) {
				e, source, outputs, _ := legacySettlementContext(t, "jpg-legacy-offers", kind, false)
				bodyActor := actor
				want := scenario == "valid" || scenario == "split-actor-payout" || scenario == "actor-is-fixed-payee"
				last := len(outputs) - 1
				switch scenario {
				case "missing-actor":
					bodyActor = ""
				case "malformed-actor":
					bodyActor = "bad"
				case "uppercase-actor":
					bodyActor = strings.Repeat("AB", 28)
				case "different-actor":
					bodyActor = strings.Repeat("66", 28)
				case "offeror-actor":
					order, _ := cardano.ParseLegacyJPGOrder(source.UTxO(), "mainnet")
					bodyActor = order.Owner
				case "missing-seller":
					outputs = outputs[:last]
				case "unrelated-change":
					// Exact deployed-program coverage proves this payout redirection
					// still passes C1 while the sole required signer stays actor.
					outputs[last].Address, _ = cardano.FromKeys(strings.Repeat("66", 28), strings.Repeat("88", 28), "mainnet")
				case "actor-is-fixed-payee", "actor-fixed-underpayment":
					data, _ := cardano.Datum(source.Datum)
					_, fields, _ := cardano.Constr(data)
					rows := fields[1].([]any)
					_, values, _ := cardano.Constr(rows[0])
					rows[0] = cbor.Tag{Number: 121, Content: []any{foreignEvidenceAddress(0x22), values[1]}}
					rebound := legacySettlementRebind(t, source.UTxO(), cbor.Tag{Number: 121, Content: []any{fields[0], rows}})
					source.Datum, source.DatumHash = rebound.Datum, rebound.DatumHash
					outputs[0].Address, _ = cardano.FromKeys(actor, "", "mainnet")
					if scenario == "actor-fixed-underpayment" {
						outputs[last].Value.Coins = json.Number(new(big.Int).Sub(coins(outputs[last].UTxO()), big.NewInt(1)).String())
					}
				case "split-actor-payout":
					extra := outputs[last]
					extra.Index++
					extra.Address, _ = cardano.FromKeys(actor, strings.Repeat("88", 28), "mainnet")
					extra.Value.Coins = "1"
					outputs[last].Value.Coins = json.Number(new(big.Int).Sub(coins(outputs[last].UTxO()), big.NewInt(1)).String())
					outputs = append(outputs, extra)
				}
				proof, err := legacySettlementPureEvidence(e, source, "jpg-v2", outputs, bodyActor)
				if err != nil || (proof.Action == "accept") != want {
					t.Fatal("unbound seller proceeds fabricated or lost fill", proof, err)
				}
			})
		}
	}
}

func TestLegacyFillMissingHistoricalActorRemainsUnproven(t *testing.T) {
	e, source, outputs, _ := legacySettlementContext(t, "jpg-legacy-offers", "asset", false)
	proof, err := e.spendEvidence(context.Background(), source, "jpg-v2", outputs)
	if err != nil || proof.Action != "" {
		t.Fatal("provider-only fill acquired a historical actor", proof, err)
	}
}

func TestLegacyFillHistoricalActorBoundToCanonicalSpend(t *testing.T) {
	for _, scenario := range []string{"valid", "missing", "empty", "multiple", "different", "uppercase", "malformed", "failed", "unknown-ordinal", "wrong-spent-ordinal", "wrong-created-ordinal", "wrong-source", "wrong-redeemer", "wrong-spend-point", "wrong-source-value", "unrelated-change"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			source, _, _ := legacySettlementHistory(t, e, "jpg-legacy-offers", "asset")
			var stored []string
			if err := e.DB.Pool.QueryRow(ctx, `SELECT required_extra_signatories FROM chain_history_transactions WHERE transaction_id=$1`, source.Spent.TxHash).Scan(&stored); err != nil || len(stored) != 1 || stored[0] != strings.Repeat("22", 28) {
				t.Fatal("canonical body actor not retained", stored, err)
			}
			query, arg := "", any(nil)
			switch scenario {
			case "missing":
				query = `UPDATE chain_history_transactions SET required_extra_signatories=NULL WHERE transaction_id=$1`
			case "empty":
				query = `UPDATE chain_history_transactions SET required_extra_signatories='[]' WHERE transaction_id=$1`
			case "multiple":
				query, arg = `UPDATE chain_history_transactions SET required_extra_signatories=$2::jsonb WHERE transaction_id=$1`, `["`+strings.Repeat("22", 28)+`","`+strings.Repeat("66", 28)+`"]`
			case "different", "uppercase":
				key := strings.Repeat("66", 28)
				if scenario == "uppercase" {
					key = strings.Repeat("AB", 28)
				}
				query, arg = `UPDATE chain_history_transactions SET required_extra_signatories=$2::jsonb WHERE transaction_id=$1`, `["`+key+`"]`
			case "malformed":
				query = `UPDATE chain_history_transactions SET required_extra_signatories='[17]' WHERE transaction_id=$1`
			case "failed":
				query = `UPDATE chain_history_transactions SET spends_inputs=false WHERE transaction_id=$1`
			case "unknown-ordinal":
				query = `UPDATE chain_history_transactions SET transaction_index=NULL WHERE transaction_id=$1`
			case "wrong-spent-ordinal":
				query = `UPDATE chain_history_outputs SET spent_tx_index=99 WHERE spend_tx=$1`
			case "wrong-created-ordinal":
				query = `UPDATE chain_history_outputs SET created_tx_index=NULL WHERE spend_tx=$1`
			case "wrong-source":
				source.Index++
			case "wrong-redeemer":
				source.Spent.Redeemer = "d87980"
			case "wrong-spend-point":
				source.Spent.Hash = strings.Repeat("9", 64)
			case "wrong-source-value":
				source.Value.Coins = "1"
			}
			if query != "" {
				args := []any{source.Spent.TxHash}
				if arg != nil {
					args = append(args, arg)
				}
				if _, err := e.DB.Pool.Exec(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			outputs, err := e.historyMatches(ctx, "*@"+source.Spent.TxHash, nil)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "unrelated-change" {
				for index := range outputs {
					if cardano.Enterprise(outputs[index].Address) == historyAddress(t, "2") {
						outputs[index].Address, _ = cardano.FromKeys(strings.Repeat("66", 28), "", "mainnet")
					}
				}
			}
			proof, err := e.spendEvidence(ctx, source, "jpg-v2", outputs)
			if err != nil || (proof.Action == "accept") != (scenario == "valid") {
				t.Fatal("historical actor was not bound to canonical source/spend", proof, err)
			}
			if scenario == "unrelated-change" {
				if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET outputs=$2::jsonb WHERE transaction_id=$1`, source.Spent.TxHash, store.JSON(outputs)); err != nil {
					t.Fatal(err)
				}
			}
			// The full worker must preserve the same decision through durable
			// retries. Local mismatched request copies above are not persisted.
			if scenario == "valid" || query != "" || scenario == "unrelated-change" {
				work := Work{Kind: "spend-tx", Address: source.Address, Venue: "jpg-v2", TxHash: source.Spent.TxHash, Match: &source}
				for range 2 {
					if err := e.Process(ctx, claimWork(t, e, work)); err != nil {
						t.Fatal("actor-bound worker/retry failed", err)
					}
					var sales int
					if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM sales`).Scan(&sales); err != nil || (sales == 1) != (scenario == "valid") || sales > 1 {
						t.Fatal("unproven actor produced or duplicated SQL sale", sales, err)
					}
				}
			}
		})
	}
}

func TestHistoryBodyActorRetentionRollbackAndRetry(t *testing.T) {
	for _, scenario := range []string{"missing", "empty", "actor"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			fixture, source, _, _ := legacySettlementContext(t, "jpg-legacy-offers", "asset", false)
			e.Venues = fixture.Venues
			output := historyRawOutput(source.Address, source.Value.Coins.String(), "", "", "")
			output["datumHash"] = source.DatumHash
			raw := historyRawTx(source.TxHash, []any{}, []any{output}, nil)
			if scenario == "empty" {
				raw["requiredExtraSignatories"] = []any{}
			} else if scenario == "actor" {
				raw["requiredExtraSignatories"] = []any{strings.Repeat("22", 28)}
			}
			block := Block{Slot: 100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{raw}}
			ctx := context.Background()
			crash := errors.New("body actor retention rollback")
			if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				if err := e.persistHistoryBlock(ctx, tx, block); err != nil {
					return err
				}
				return crash
			}); !errors.Is(err, crash) {
				t.Fatal("body actor retention did not reach rollback", err)
			}
			var count int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM chain_history_outputs)+(SELECT count(*) FROM chain_history_transactions)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("partial body actor history survived rollback", count, err)
			}
			persistHistoryFixture(t, e, block)
			var actors []string
			var absent bool
			if err := e.DB.Pool.QueryRow(ctx, `SELECT required_extra_signatories,required_extra_signatories IS NULL FROM chain_history_transactions WHERE transaction_id=$1`, source.TxHash).Scan(&actors, &absent); err != nil || absent != (scenario == "missing") || (scenario == "actor" && (len(actors) != 1 || actors[0] != strings.Repeat("22", 28))) || (scenario != "actor" && len(actors) != 0) {
				t.Fatal("retry changed missing/empty/body actor evidence", actors, absent, err)
			}
		})
	}
}
