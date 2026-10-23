package indexer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
)

func legacyJPGValueEvidenceFixture(t *testing.T, form string, mintReceipt bool) (*Engine, cardano.UTxO, map[uint32]cardano.UTxO, []cardano.UTxO, string, string, *big.Int) {
	t.Helper()
	e := legacyJPGEngine()
	e.Provider.Config.Public.Release = &config.Release{Network: "mainnet", ServiceFeeVersion: "holder-v1", FeeAuthorizationKeyHash: strings.Repeat("55", 28)}
	source := legacySettlementOriginal(t, "jpg-legacy-offers").Source
	source.Ref = cardano.Ref{TxHash: strings.Repeat("88", 32), Index: 1}
	actor := strings.Repeat("66", 28)
	buyer, _ := cardano.FromKeys(actor, "", "mainnet")
	assets := []cardano.Asset{{Unit: strings.Repeat("33", 28), Quantity: "7"}, {Unit: strings.Repeat("33", 28) + "01", Quantity: "1"}, {Unit: strings.Repeat("44", 28), Quantity: "9007199254740993"}, {Unit: strings.Repeat("55", 28), Quantity: "18446744073709551615"}}
	value := func(ada, q, wildcard any, policy byte) any {
		m := map[any]any{}
		if ada != nil {
			m[cbor.ByteString("")] = cbor.Tag{Number: 121, Content: []any{uint64(0), map[any]any{cbor.ByteString(""): ada}}}
		}
		if q != nil {
			m[cbor.ByteString(string(bytes.Repeat([]byte{policy}, 28)))] = cbor.Tag{Number: 121, Content: []any{wildcard, map[any]any{cbor.ByteString(""): q}}}
		}
		return m
	}
	row := func(key byte, expected any) any {
		return cbor.Tag{Number: 121, Content: []any{foreignEvidenceAddress(key), expected}}
	}
	var rows []any
	source.Lovelace = "2000000"
	if form == "ada" {
		rows = []any{row(0x11, value(uint64(40000000), nil, nil, 0))}
	} else if form == "aggregate" {
		rows = []any{row(0x11, value(uint64(4000000), uint64(^uint64(0)), uint64(1), 0xaa))}
	} else {
		rows = []any{row(0x11, value(uint64(4000000), uint64(7), uint64(2), 0xaa)), row(0x22, value(uint64(3000000), uint64(9007199254740993), uint64(0), 0xbb))}
	}
	if form == "offer" {
		assets, source.Lovelace = nil, "60000000"
	}
	source.Assets = assets
	source = legacySettlementRebind(t, source, cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x11}, 28), rows}})
	order, err := cardano.ParseLegacyJPGValueOrder(source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	selections := []cardano.MarketOrderPaymentSelection{}
	if form != "ada" {
		selected := cardano.Asset{Unit: strings.Repeat("aa", 28) + "42", Quantity: "2"}
		if form == "aggregate" {
			selected = cardano.Asset{Unit: strings.Repeat("aa", 28), Quantity: "1"}
		}
		selections = append(selections, cardano.MarketOrderPaymentSelection{PayoutIndex: 0, PolicyID: strings.Repeat("aa", 28), Assets: []cardano.Asset{selected}})
	}
	payments, err := cardano.ResolveMarketOrderPayments(order.Manifest, selections)
	if err != nil {
		t.Fatal(err)
	}
	outputs := map[uint32]cardano.UTxO{}
	appendOutput := func(out cardano.UTxO) {
		i := uint32(len(outputs))
		out.Ref = cardano.Ref{TxHash: strings.Repeat("cc", 32), Index: i}
		sort.Slice(out.Assets, func(i, j int) bool { return out.Assets[i].Unit < out.Assets[j].Unit })
		outputs[i] = out
	}
	inputs := []cardano.UTxO{source}
	for _, pay := range payments {
		chunks, err := cardano.SplitMarketOrderPayment(pay)
		if err != nil {
			t.Fatal(err)
		}
		for _, chunk := range chunks {
			coins := chunk.Value.Lovelace
			if coins == "0" {
				coins = "2000000"
			}
			appendOutput(cardano.UTxO{Address: chunk.Address, Lovelace: coins, Assets: append([]cardano.Asset{}, chunk.Value.Assets...)})
			inputs = append(inputs, cardano.UTxO{Ref: cardano.Ref{TxHash: fmt.Sprintf("%064x", len(inputs))}, Address: buyer, Lovelace: "100000000", Assets: append([]cardano.Asset{}, chunk.Value.Assets...)})
		}
	}
	receiptUnit := ""
	if order.Kind == "ask" {
		appendOutput(cardano.UTxO{Address: order.Manifest.RefundAddress, Lovelace: source.Lovelace})
		delivery := append([]cardano.Asset{}, source.Assets...)
		if mintReceipt {
			receipt, _ := cardano.NewLegacyFeeReceipt(strings.Repeat("55", 28), source.Ref)
			receiptUnit = receipt.Unit
			delivery = append(delivery, cardano.Asset{Unit: receipt.Unit, Quantity: "1"})
		}
		appendOutput(cardano.UTxO{Address: buyer, Lovelace: "3000000", Assets: delivery})
	} else {
		appendOutput(cardano.UTxO{Address: buyer, Lovelace: order.Residual.String()})
	}
	fee, change := big.NewInt(200000), new(big.Int)
	for _, in := range inputs {
		change.Add(change, in.Quantity("lovelace"))
	}
	for _, out := range outputs {
		change.Sub(change, out.Quantity("lovelace"))
	}
	change.Sub(change, fee)
	appendOutput(cardano.UTxO{Address: buyer, Lovelace: change.String()})
	return e, source, outputs, inputs, actor, receiptUnit, fee
}

func TestLegacyJPGValueEconomicHistoryAndOneOrderAccounting(t *testing.T) {
	for _, form := range []string{"ada", "native", "aggregate", "offer"} {
		for _, receipt := range []bool{false, true} {
			if form == "offer" && receipt {
				continue
			}
			t.Run(fmt.Sprintf("%s/receipt=%v", form, receipt), func(t *testing.T) {
				e, source, outputs, inputs, actor, unit, fee := legacyJPGValueEvidenceFixture(t, form, receipt)
				proof := e.legacyJPGValueSaleEvidence(source, 1, 0, outputs, inputs, actor, unit, fee)
				action, count, amount := "buy", 4, "7000000"
				if form == "ada" {
					amount = "40000000"
				}
				if form == "aggregate" {
					amount = "4000000"
				}
				if form == "offer" {
					action, count, amount = "accept", 3, "60000000"
				}
				if proof.Action != action || len(proof.Members) != count || proof.PriceLovelace != amount || proof.OrderID != "jpg-legacy-offers:"+source.Ref.String() {
					t.Fatal("complete canonical Value economics lost", proof)
				}
				if form == "aggregate" && proof.PriceAssets[0].Quantity != "18446744073709551616" {
					t.Fatal("aggregate native price truncated", proof)
				}
				listing, offer, err := cardano.DecodeMarket("jpg-v2", source, "mainnet", nil)
				if err != nil {
					t.Fatal(err)
				}
				if form == "offer" {
					listing = offer
				}
				at := time.Unix(200, 0)
				event := aggregateSpendEvent(strings.Repeat("cc", 32), at.Format(time.RFC3339), listing, proof, form == "offer")
				sale := saleFromEvent(strings.Repeat("cc", 32), at, event)
				if event["amountLovelace"] != amount || event["priceScope"] != "order" || sale == nil || sale["collectionPolicyId"] != "" || !reflect.DeepEqual(sale["members"], proof.Members) {
					t.Fatal("one source price was allocated across members", event, sale)
				}
			})
		}
	}
}

func TestLegacyJPGValueHistoryRejectsGrossFundingAndPartialEconomics(t *testing.T) {
	for _, name := range []string{"branch", "fields", "actor", "owner-refund", "native-underpayment", "missing-member", "gross-holdings", "wrong-receipt", "extra-mint-output", "unknown-input", "maker-funding", "offer-fee-unknown", "offer-fee-inferred", "offer-source-diversion", "offer-minimum-padding", "offer-self-funded-target"} {
		t.Run(name, func(t *testing.T) {
			form, receipt := "native", true
			if strings.HasPrefix(name, "offer-") {
				form, receipt = "offer", false
			}
			e, source, outputs, inputs, actor, unit, fee := legacyJPGValueEvidenceFixture(t, form, receipt)
			branch, fields := uint64(1), 0
			switch name {
			case "branch":
				branch = 0
			case "fields":
				fields = 1
			case "actor":
				actor = strings.Repeat("77", 28)
			case "owner-refund":
				out := outputs[2]
				out.Lovelace = "1999999"
				outputs[2] = out
			case "native-underpayment":
				out := outputs[0]
				out.Assets = append([]cardano.Asset{}, out.Assets...)
				out.Assets[0].Quantity = "6"
				outputs[0] = out
			case "missing-member":
				out := outputs[3]
				out.Assets = append([]cardano.Asset{}, out.Assets[1:]...)
				outputs[3] = out
			case "gross-holdings":
				inputs[1].Assets = append(inputs[1].Assets, source.Assets[0])
				out := outputs[2]
				out.Assets = []cardano.Asset{source.Assets[0]}
				outputs[2] = out
			case "wrong-receipt":
				unit = strings.Repeat("ff", 28) + strings.Repeat("ee", 32)
			case "extra-mint-output":
				out := outputs[3]
				out.Assets = append(out.Assets, cardano.Asset{Unit: strings.Repeat("ee", 28), Quantity: "1"})
				outputs[3] = out
			case "unknown-input":
				inputs = inputs[:1]
			case "maker-funding":
				inputs[1].Address = outputs[0].Address
			case "offer-fee-unknown":
				fee = nil
			case "offer-fee-inferred":
				fee = big.NewInt(199999)
			case "offer-source-diversion":
				out := outputs[2]
				out.Lovelace = "52000000"
				outputs[2] = out
				change := outputs[3]
				change.Address = outputs[0].Address
				change.Lovelace = new(big.Int).Add(change.Quantity("lovelace"), big.NewInt(1000000)).String()
				outputs[3] = change
			case "offer-minimum-padding":
				out := outputs[0]
				out.Lovelace = "5000000"
				outputs[0] = out
				out = outputs[2]
				out.Lovelace = "52000000"
				outputs[2] = out
			case "offer-self-funded-target":
				inputs[1].Address = outputs[0].Address
			}
			if proof := e.legacyJPGValueSaleEvidence(source, branch, fields, outputs, inputs, actor, unit, fee); proof.Action != "" {
				t.Fatal("incomplete Value became economic history", name, proof)
			}
		})
	}
}

func legacyJPGValueRawOutput(out cardano.UTxO) store.Document {
	row := historyRawOutput(out.Address, out.Lovelace, "", "", "")
	value := mapOf(row["value"])
	for _, asset := range out.Assets {
		policy, name := asset.Unit[:56], asset.Unit[56:]
		if mapOf(value[policy]) == nil {
			value[policy] = store.Document{}
		}
		mapOf(value[policy])[name] = asset.Quantity
	}
	if out.DatumHash != "" {
		row["datumHash"] = out.DatumHash
	}
	return row
}

func TestLegacyJPGValueCanonicalRetainedHistory(t *testing.T) {
	for _, form := range []string{"native", "aggregate", "offer"} {
		t.Run(form, func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource = "ogmios"
			fixture, source, outputs, inputs, actor, receipt, fee := legacyJPGValueEvidenceFixture(t, form, form != "offer")
			e.Provider.Config.Public.Release = fixture.Provider.Config.Public.Release
			e.Venues = []Venue{{Venue: "jpg-v2", Address: source.Address}}
			ctx := context.Background()
			create := historyRawTx(source.TxHash, []any{}, []any{historyRawOutput(inputs[1].Address, "2000000", "", "", ""), legacyJPGValueRawOutput(source)}, nil)
			create["datums"] = store.Document{source.DatumHash: source.Datum}
			creators := []store.Document{create}
			refs := []any{store.Document{"transaction": store.Document{"id": source.TxHash}, "index": int64(source.Index)}}
			for _, in := range inputs[1:] {
				// Retain this exact creator through a separate watched output. The
				// ordinary funding output itself remains selectively unindexed.
				creators = append(creators, historyRawTx(in.TxHash, []any{}, []any{legacyJPGValueRawOutput(in), historyRawOutput(source.Address, "2000000", "", "", "")}, nil))
				refs = append(refs, historyBatchInput(in.TxHash))
			}
			persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("dd", 32), Transactions: creators})
			produced := []any{}
			for i := 0; i < len(outputs); i++ {
				produced = append(produced, legacyJPGValueRawOutput(outputs[uint32(i)]))
			}
			mint := store.Document{}
			if receipt != "" {
				mint[receipt[:56]] = store.Document{receipt[56:]: "1"}
			}
			spent := historyRawTx(strings.Repeat("cc", 32), refs, produced, mint)
			spent["requiredExtraSignatories"] = []any{actor}
			spent["fee"] = store.Document{"ada": store.Document{"lovelace": fee.String()}}
			// Input refs are canonicalized by the decoder; source 88.. sorts after
			// every 00.. ordinary funding input in these explicit fixtures.
			spent["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": len(inputs) - 1}, "redeemer": cborHex(t, cbor.Tag{Number: 122, Content: []any{}})}}
			persistHistoryFixture(t, e, Block{Slot: 200, Hash: strings.Repeat("ee", 32), Transactions: []store.Document{spent}})
			var match provider.Match
			if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, source.Ref.String()).Scan(&match); err != nil {
				t.Fatal(err)
			}
			retained, err := e.historyMatches(ctx, "*@"+strings.Repeat("cc", 32), nil)
			if err != nil {
				t.Fatal(err)
			}
			proof, err := e.spendEvidence(ctx, match, "jpg-v2", retained)
			want := "buy"
			if form == "offer" {
				want = "accept"
			}
			if err != nil || proof.Action != want {
				t.Fatal("canonical source/creator funding/mint/fee not authenticated", proof, err)
			}
			listing, offer, err := cardano.DecodeMarket("jpg-v2", source, "mainnet", nil)
			if err != nil {
				t.Fatal(err)
			}
			if form == "offer" {
				listing = offer
			}
			at := time.Unix(200, 0)
			event := aggregateSpendEvent(strings.Repeat("cc", 32), at.Format(time.RFC3339), listing, proof, form == "offer")
			sale := saleFromEvent(strings.Repeat("cc", 32), at, event)
			persist := func(tx pgx.Tx) error {
				if err := PersistEvent(ctx, tx, event); err != nil {
					return err
				}
				return store.UpsertSale(ctx, tx, sale)
			}
			forced := errors.New("forced legacy Value order rollback")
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
				t.Fatal("legacy aggregate rollback leaked", count, err)
			}
			for range 2 {
				if err = e.DB.WithTx(ctx, persist); err != nil {
					t.Fatal(err)
				}
			}
			var sales, activity, members int
			var total string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*),COALESCE(sum(price_lovelace::numeric),0)::text FROM sales`).Scan(&sales, &total); err != nil {
				t.Fatal(err)
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM activity`).Scan(&activity); err != nil {
				t.Fatal(err)
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM sale_members`).Scan(&members); err != nil {
				t.Fatal(err)
			}
			if sales != 1 || activity != 1 || members != len(proof.Members) || total != proof.PriceLovelace {
				t.Fatal("canonical order was duplicated or raw members lost", sales, activity, members, total, proof)
			}
			if form == "offer" {
				if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_fee=NULL WHERE transaction_id=$1`, strings.Repeat("cc", 32)); err != nil {
					t.Fatal(err)
				}
				if got, err := e.spendEvidence(ctx, match, "jpg-v2", retained); err != nil || got.Action != "" {
					t.Fatal("unknown ledger fee accepted", got, err)
				}
				if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_fee=$2 WHERE transaction_id=$1`, strings.Repeat("cc", 32), fee.String()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_mint=NULL WHERE transaction_id=$1`, strings.Repeat("cc", 32)); err != nil {
				t.Fatal(err)
			}
			if proof, err = e.spendEvidence(ctx, match, "jpg-v2", retained); err != nil || proof.Action != "" {
				t.Fatal("unknown mint accepted", proof, err)
			}
		})
	}
}
