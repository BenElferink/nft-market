package indexer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
)

func jpgV3BasketSettlementFixture(t *testing.T) (*Engine, cardano.UTxO, map[uint32]cardano.UTxO, []cardano.UTxO) {
	t.Helper()
	e := legacyJPGEngine()
	source := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("88", 32), Index: 1}, Address: "addr1w8rjw3pawl0kelu4mj3c8x20fsczf5pl744s9mxz9v8n7eg0fcr8k", Lovelace: "2000000", Assets: []cardano.Asset{{Unit: strings.Repeat("33", 28), Quantity: "7"}, {Unit: strings.Repeat("33", 28) + "44", Quantity: "1"}, {Unit: strings.Repeat("44", 28) + "55", Quantity: "9007199254740993"}, {Unit: strings.Repeat("55", 28) + "66", Quantity: "18446744073709551615"}}}
	datum := cbor.Tag{Number: 121, Content: []any{[]any{cbor.Tag{Number: 121, Content: []any{foreignEvidenceAddress(0x22), uint64(1000000)}}, cbor.Tag{Number: 121, Content: []any{foreignEvidenceAddress(0x11), uint64(48000000)}}}, bytes.Repeat([]byte{0x11}, 28)}}
	source.DatumType = "hash"
	source = legacySettlementRebind(t, source, datum)
	order, err := cardano.ForeignJPGV3Basket(source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	outputs := map[uint32]cardano.UTxO{}
	tag, err := cardano.JPGV3PaymentTag(source.Ref)
	if err != nil {
		t.Fatal(err)
	}
	for i, payout := range order.Payouts {
		output := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cc", 32), Index: uint32(i)}, Address: payout.Address, Lovelace: payout.Lovelace.String()}
		if i == 0 {
			output.DatumType = "inline"
			output.Datum = cborHex(t, tag)
		}
		outputs[uint32(i)] = output
	}
	buyer, _ := cardano.FromKeys(strings.Repeat("66", 28), "", "mainnet")
	outputs[3] = cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cc", 32), Index: 3}, Address: order.Seller, Lovelace: source.Lovelace}
	outputs[4] = cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cc", 32), Index: 4}, Address: buyer, Lovelace: "2000000", Assets: append([]cardano.Asset{}, source.Assets...)}
	funding := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("99", 32)}, Address: buyer, Lovelace: "60000000", Assets: []cardano.Asset{}}
	return e, source, outputs, []cardano.UTxO{source, funding}
}
func TestJPGV3BasketSettlementAuthenticatesOrderOnce(t *testing.T) {
	e, source, outputs, inputs := jpgV3BasketSettlementFixture(t)
	proof := e.jpgV3BasketSaleEvidence(source, 0, []any{uint64(0)}, outputs, inputs)
	if proof.Action != "buy" || proof.OrderID != "jpg-v3-ask:"+source.Ref.String() || !reflect.DeepEqual(proof.Members, source.Assets) || proof.PriceLovelace != "50000000" {
		t.Fatal("complete V3 source was not authenticated once", proof)
	}
	listing, _, err := cardano.DecodeMarket("jpg-v3", source, "mainnet", nil)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(100, 0)
	events := EventsFromSpend(strings.Repeat("cc", 32), at, []store.Document{listing}, nil, nil, nil, nil, nil, map[string]SpendEvidence{store.String(listing, "id"): proof})
	if len(events) != 1 || events[0]["priceScope"] != "order" || events[0]["amountLovelace"] != "50000000" {
		t.Fatal("V3 basket duplicated price across membership", events)
	}
	sale := saleFromEvent(strings.Repeat("cc", 32), at, events[0])
	if sale == nil || sale["collectionPolicyId"] != "" || len(sale["members"].([]cardano.Asset)) != 4 {
		t.Fatal("cross-policy V3 total allocated to representative", sale)
	}
}
func TestJPGV3BasketSettlementRejectsPartialOrGrossFungibleEvidence(t *testing.T) {
	for _, name := range []string{"branch", "offset", "order", "tag", "native-in-payout", "missing-member", "partial-quantity", "owner-refund", "gross-existing-holdings", "unknown-funding", "extra-native", "nonconservation"} {
		t.Run(name, func(t *testing.T) {
			e, source, outputs, inputs := jpgV3BasketSettlementFixture(t)
			branch := uint64(0)
			fields := []any{uint64(0)}
			switch name {
			case "branch":
				branch = 1
				fields = nil
			case "offset":
				fields = []any{uint64(1)}
			case "order":
				outputs[1], outputs[2] = outputs[2], outputs[1]
			case "tag":
				out := outputs[0]
				out.Datum = cborHex(t, make([]byte, 32))
				outputs[0] = out
			case "native-in-payout":
				out := outputs[1]
				out.Assets = []cardano.Asset{source.Assets[0]}
				outputs[1] = out
			case "missing-member":
				out := outputs[4]
				out.Assets = append([]cardano.Asset{}, out.Assets[1:]...)
				outputs[4] = out
			case "partial-quantity":
				out := outputs[4]
				out.Assets = append([]cardano.Asset{}, out.Assets...)
				out.Assets[0].Quantity = "6"
				outputs[4] = out
				owner := outputs[3]
				owner.Assets = []cardano.Asset{{Unit: source.Assets[0].Unit, Quantity: "1"}}
				outputs[3] = owner
			case "owner-refund":
				out := outputs[3]
				out.Lovelace = "1999999"
				outputs[3] = out
			case "gross-existing-holdings":
				inputs[1].Assets = []cardano.Asset{{Unit: source.Assets[0].Unit, Quantity: "100"}}
				out := outputs[4]
				out.Assets = append([]cardano.Asset{}, out.Assets...)
				out.Assets[0].Quantity = "100"
				outputs[4] = out
				owner := outputs[3]
				owner.Assets = []cardano.Asset{source.Assets[0]}
				outputs[3] = owner
			case "unknown-funding":
				inputs = inputs[:1]
				out := outputs[4]
				out.Assets = append([]cardano.Asset{}, out.Assets...)
				out.Assets[0].Quantity = "100"
				outputs[4] = out
			case "extra-native":
				out := outputs[4]
				out.Assets = append(out.Assets, cardano.Asset{Unit: strings.Repeat("aa", 28), Quantity: "1"})
				outputs[4] = out
			case "nonconservation":
				out := outputs[4]
				out.Assets = append([]cardano.Asset{}, out.Assets...)
				q, _ := new(big.Int).SetString(out.Assets[2].Quantity, 10)
				out.Assets[2].Quantity = q.Add(q, big.NewInt(1)).String()
				outputs[4] = out
			}
			if proof := e.jpgV3BasketSaleEvidence(source, branch, fields, outputs, inputs); proof.Action != "" {
				t.Fatal("incomplete V3 delivery or payouts became a sale", proof)
			}
		})
	}
}

// A normal retained-history regression; all data is synthetic and local. The
// exact pinned-program acceptance of the real-shaped source is tested by the
// browser suite. This checks the canonical input/mint/ordinal/query boundary.
func TestJPGV3BasketCanonicalHistoryAccountingReplay(t *testing.T) {
	for _, creatorOnly := range []bool{false, true} {
		t.Run(fmt.Sprintf("creator-only=%v", creatorOnly), func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			e.Provider.Config.HistorySource = "ogmios"
			_, source, outputs, inputs := jpgV3BasketSettlementFixture(t)
			e.Venues = []Venue{{Venue: "jpg-v3", Address: source.Address}}
			refUnit := strings.Repeat("bb", 28) + "000643b001"
			if !creatorOnly {
				inputs[1].Assets = []cardano.Asset{{Unit: refUnit, Quantity: "1"}}
			}
			buyer := outputs[4]
			buyer.Assets = append(buyer.Assets, inputs[1].Assets...)
			outputs[4] = buyer
			rawOutput := func(output cardano.UTxO) store.Document {
				row := historyRawOutput(output.Address, output.Lovelace, "", "", "")
				value := mapOf(row["value"])
				for _, asset := range output.Assets {
					if mapOf(value[asset.Unit[:56]]) == nil {
						value[asset.Unit[:56]] = store.Document{}
					}
					mapOf(value[asset.Unit[:56]])[asset.Unit[56:]] = asset.Quantity
				}
				if output.Datum != nil {
					row["datum"] = output.Datum
				}
				return row
			}
			sourceRow := rawOutput(source)
			delete(sourceRow, "datum")
			sourceRow["datumHash"] = source.DatumHash
			create := historyRawTx(source.TxHash, []any{}, []any{historyRawOutput(inputs[1].Address, "2000000", "", "", ""), sourceRow}, nil)
			create["datums"] = store.Document{source.DatumHash: source.Datum}
			fundOutputs := []any{rawOutput(inputs[1])}
			if creatorOnly {
				fundOutputs = append(fundOutputs, historyRawOutput(source.Address, "2000000", "", "", ""))
			}
			fund := historyRawTx(inputs[1].TxHash, []any{}, fundOutputs, nil)
			persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("dd", 32), Transactions: []store.Document{create, fund}})
			produced := []any{}
			for i := 0; i < len(outputs); i++ {
				produced = append(produced, rawOutput(outputs[uint32(i)]))
			}
			spendHash := strings.Repeat("cc", 32)
			spent := historyRawTx(spendHash, []any{store.Document{"transaction": store.Document{"id": source.TxHash}, "index": int64(source.Index)}, historyBatchInput(inputs[1].TxHash)}, produced, nil)
			spent["requiredExtraSignatories"] = []any{strings.Repeat("66", 28)}
			spent["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": 0}, "redeemer": cborHex(t, cbor.Tag{Number: 121, Content: []any{uint64(0)}})}}
			persistHistoryFixture(t, e, Block{Slot: 200, Hash: strings.Repeat("ee", 32), Transactions: []store.Document{spent}})
			var match provider.Match
			if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, source.Ref.String()).Scan(&match); err != nil {
				t.Fatal(err)
			}
			retained, err := e.historyMatches(ctx, "*@"+spendHash, nil)
			if err != nil {
				t.Fatal(err)
			}
			proof, err := e.spendEvidence(ctx, match, "jpg-v3", retained)
			if err != nil || proof.Action != "buy" || len(proof.Members) != 4 || proof.PriceLovelace != "50000000" {
				t.Fatal("complete canonical V3 history was not recognized", proof, err)
			}
			listing, _, err := cardano.DecodeMarket("jpg-v3", source, "mainnet", nil)
			if err != nil {
				t.Fatal(err)
			}
			at := time.Unix(200, 0)
			event := aggregateSpendEvent(spendHash, at.Format(time.RFC3339), listing, proof, false)
			sale := saleFromEvent(spendHash, at, event)
			persist := func(tx pgx.Tx) error {
				if err := PersistEvent(ctx, tx, event); err != nil {
					return err
				}
				return store.UpsertSale(ctx, tx, sale)
			}
			forced := errors.New("forced V3 aggregate rollback")
			if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				if err := persist(tx); err != nil {
					return err
				}
				return forced
			}); !errors.Is(err, forced) {
				t.Fatal(err)
			}
			for range 2 {
				if err = e.DB.WithTx(ctx, persist); err != nil {
					t.Fatal(err)
				}
			}
			var count, members int
			var volume string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM sale_members),(SELECT coalesce(sum(volume_lovelace),0)::text FROM market_volume_totals)`).Scan(&count, &members, &volume); err != nil || count != 1 || members != 4 || volume != "50000000" {
				t.Fatal("V3 replay multiplied canonical order price", count, members, volume, err)
			}

		})
	}
}
