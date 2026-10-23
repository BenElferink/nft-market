package indexer

import (
	"context"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
	"math/big"
	"strings"
	"testing"
	"time"
)

func legacyNamedEvidenceFixture(t *testing.T, profile string) (*Engine, cardano.UTxO, map[uint32]cardano.UTxO, []cardano.UTxO, string) {
	t.Helper()
	e := legacyJPGEngine()
	source := legacySettlementOriginal(t, profile).Source
	source.Ref = cardano.Ref{TxHash: strings.Repeat("88", 32), Index: 1}
	source.Assets = append(source.Assets, cardano.Asset{Unit: strings.Repeat("00", 28), Quantity: "18446744073709551615"}, cardano.Asset{Unit: strings.Repeat("00", 28) + "41", Quantity: "17"})
	order, err := cardano.DecodeForeignOrder(source, "mainnet")
	if err != nil || order.LegacyNamedValue == nil {
		t.Fatal(order, err)
	}
	actor := strings.Repeat("66", 28)
	buyer, _ := cardano.FromKeys(actor, "", "mainnet")
	funding := cardano.UTxO{Ref: cardano.Ref{TxHash: fmt.Sprintf("%064x", 1), Index: 0}, Address: buyer, Lovelace: "1000000000000"}
	inputs := []cardano.UTxO{source, funding}
	outputs := map[uint32]cardano.UTxO{}
	for _, row := range order.LegacyNamedValue.Obligations {
		outputs[uint32(len(outputs))] = cardano.UTxO{Address: row.Address, Lovelace: row.Exact.Lovelace}
	}
	outputs[uint32(len(outputs))] = cardano.UTxO{Address: order.Seller, Lovelace: source.Lovelace, Assets: append([]cardano.Asset{}, source.Assets[1:]...)}
	outputs[uint32(len(outputs))] = cardano.UTxO{Address: buyer, Lovelace: "2000000", Assets: order.LegacyNamedValue.Offered}
	change := new(big.Int).Add(source.Quantity("lovelace"), funding.Quantity("lovelace"))
	for _, out := range outputs {
		change.Sub(change, out.Quantity("lovelace"))
	}
	change.Sub(change, big.NewInt(200000))
	outputs[uint32(len(outputs))] = cardano.UTxO{Address: buyer, Lovelace: change.String()}
	return e, source, outputs, inputs, actor
}
func TestLegacyNamedCompleteSourceSettlement(t *testing.T) {
	for _, profile := range []string{"jpg-legacy-buysell", "genesis-v2", "genesis-v3"} {
		t.Run(profile, func(t *testing.T) {
			e, source, outputs, inputs, actor := legacyNamedEvidenceFixture(t, profile)
			proof := e.legacyNamedSaleEvidence(source, 0, 0, inputs, outputs, actor, "")
			if proof.Action != "buy" || len(proof.Members) != 1 || proof.Members[0].Unit != source.Assets[0].Unit {
				t.Fatal("incidental source units were priced as merchandise", proof)
			}
			for _, mutation := range []string{"refund", "destination", "mint", "source", "actor", "branch"} {
				t.Run(mutation, func(t *testing.T) {
					_, s, o, in, a := legacyNamedEvidenceFixture(t, profile)
					branch := uint64(0)
					switch mutation {
					case "refund":
						for i, out := range o {
							if len(out.Assets) == 2 {
								out.Assets[0].Quantity = "18446744073709551614"
								o[i] = out
								break
							}
						}
					case "destination":
						for i, out := range o {
							if len(out.Assets) == 2 {
								out.Address = in[1].Address
								o[i] = out
								break
							}
						}
					case "mint":
						out := o[0]
						out.Assets = []cardano.Asset{{Unit: strings.Repeat("99", 28), Quantity: "1"}}
						o[0] = out
					case "source":
						in = in[1:]
					case "actor":
						a = strings.Repeat("77", 28)
					case "branch":
						branch = 1
					}
					if got := e.legacyNamedSaleEvidence(s, branch, 0, in, o, a, ""); got.Action != "" {
						t.Fatal("incomplete source settlement counted", mutation, got)
					}
				})
			}
		})
	}
}
func TestLegacyNamedCanonicalRetainedHistory(t *testing.T) {
	for _, profile := range []string{"jpg-legacy-buysell", "genesis-v2", "genesis-v3"} {
		t.Run(profile, func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource = "ogmios"
			_, source, outputs, inputs, actor := legacyNamedEvidenceFixture(t, profile)
			p, _ := cardano.MarketProfileForAddress(source.Address, "mainnet")
			e.Venues = []Venue{{Venue: p.Venue, Address: source.Address}}
			ctx := context.Background()
			create := historyRawTx(source.TxHash, []any{}, []any{historyRawOutput(inputs[1].Address, "2000000", "", "", ""), legacyJPGValueRawOutput(source)}, nil)
			create["datums"] = store.Document{source.DatumHash: source.Datum}
			funding := historyRawTx(inputs[1].TxHash, []any{}, []any{legacyJPGValueRawOutput(inputs[1]), historyRawOutput(source.Address, "2000000", "", "", "")}, nil)
			persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("dd", 32), Transactions: []store.Document{create, funding}})
			produced := []any{}
			for i := 0; i < len(outputs); i++ {
				produced = append(produced, legacyJPGValueRawOutput(outputs[uint32(i)]))
			}
			spent := historyRawTx(strings.Repeat("cc", 32), []any{historyBatchInput(inputs[1].TxHash), store.Document{"transaction": store.Document{"id": source.TxHash}, "index": int64(source.Index)}}, produced, store.Document{})
			spent["requiredExtraSignatories"] = []any{actor}
			spent["fee"] = store.Document{"ada": store.Document{"lovelace": "200000"}}
			spent["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": 1}, "redeemer": cborHex(t, cbor.Tag{Number: 121, Content: []any{}})}}
			persistHistoryFixture(t, e, Block{Slot: 200, Hash: strings.Repeat("ee", 32), Transactions: []store.Document{spent}})
			var match provider.Match
			if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, source.Ref.String()).Scan(&match); err != nil {
				t.Fatal(err)
			}
			retained, err := e.historyMatches(ctx, "*@"+strings.Repeat("cc", 32), nil)
			if err != nil {
				t.Fatal(err)
			}
			proof, err := e.spendEvidence(ctx, match, p.Venue, retained)
			if err != nil || proof.Action != "buy" || len(proof.Members) != 1 {
				t.Fatal("canonical full source proof", proof, err)
			}
			listing, _, err := cardano.DecodeMarket(p.Venue, source, "mainnet", nil)
			if err != nil {
				t.Fatal(err)
			}
			at := time.Unix(200, 0)
			event := aggregateSpendEvent(strings.Repeat("cc", 32), at.Format(time.RFC3339), listing, proof, false)
			sale := saleFromEvent(strings.Repeat("cc", 32), at, event)
			persist := func(tx pgx.Tx) error {
				if err := PersistEvent(ctx, tx, event); err != nil {
					return err
				}
				return store.UpsertSale(ctx, tx, sale)
			}
			forced := errors.New("forced named source rollback")
			if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				if err := persist(tx); err != nil {
					return err
				}
				return forced
			}); !errors.Is(err, forced) {
				t.Fatal(err)
			}
			var count int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM sales`).Scan(&count); err != nil || count != 0 {
				t.Fatal("rollback leaked", count, err)
			}
			for range 2 {
				if err = e.DB.WithTx(ctx, persist); err != nil {
					t.Fatal(err)
				}
			}
			var members int
			var price string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*),COALESCE(sum(price_lovelace::numeric),0)::text FROM sales`).Scan(&count, &price); err != nil {
				t.Fatal(err)
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM sale_members`).Scan(&members); err != nil || members != 1 || count != 1 || price != proof.PriceLovelace {
				t.Fatal("incidental units duplicated order price", members, count, price, err)
			}
		})
	}
}
