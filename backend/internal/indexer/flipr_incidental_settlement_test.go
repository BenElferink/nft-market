package indexer

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"reflect"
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

func fliprIncidentalFixture(t *testing.T, form string, withReceipt bool) (*Engine, cardano.UTxO, map[uint32]cardano.UTxO, []cardano.UTxO, string, string) {
	t.Helper()
	if form == "flipr-v1" || form == "flipr-v2" {
		e, s, o, in, a := legacyNamedEvidenceFixture(t, form)
		return e, s, o, in, a, ""
	}
	name := "bb"
	if form == "native-empty" {
		name = ""
	}
	e, source, _, _ := fliprNativeSettlementContext(t, name, 9007199254740993, "11", "22", "55", 100)
	e.Provider.Config.Public.Release = &config.Release{Network: "mainnet", ServiceFeeVersion: "holder-v1", FeeAuthorizationKeyHash: strings.Repeat("55", 28)}
	source.Ref = cardano.Ref{TxHash: strings.Repeat("88", 32), Index: 1}
	payment := strings.Repeat("aa", 28) + name
	source.Assets = append(source.Assets, cardano.Asset{Unit: payment, Quantity: "18446744073709551615"}, cardano.Asset{Unit: strings.Repeat("00", 28), Quantity: "7"})
	actor := strings.Repeat("66", 28)
	buyer, _ := cardano.FromKeys(actor, strings.Repeat("77", 28), "mainnet")
	plan, err := cardano.PlanFliprNativePurchase(source, buyer, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	funding := cardano.UTxO{Ref: cardano.Ref{TxHash: fmt.Sprintf("%064x", 1)}, Address: buyer, Lovelace: "1000000000000", Assets: []cardano.Asset{{Unit: payment, Quantity: new(big.Int).Add(plan.Quantity, big.NewInt(100)).String()}}}
	outputs := map[uint32]cardano.UTxO{}
	receipt := ""
	for _, p := range plan.Payouts {
		coins := p.Lovelace.String()
		if coins == "0" {
			coins = "2000000"
		}
		assets := append([]cardano.Asset{}, p.Assets...)
		if withReceipt && p.Label == "NFT delivery" {
			r, err := cardano.NewLegacyFeeReceipt(strings.Repeat("55", 28), source.Ref)
			if err != nil {
				t.Fatal(err)
			}
			receipt = r.Unit
			assets = append(assets, cardano.Asset{Unit: receipt, Quantity: "1"})
		}
		outputs[uint32(len(outputs))] = cardano.UTxO{Address: p.Address, Lovelace: coins, Assets: assets}
	}
	change := new(big.Int).Add(source.Quantity("lovelace"), funding.Quantity("lovelace"))
	for _, out := range outputs {
		change.Sub(change, out.Quantity("lovelace"))
	}
	change.Sub(change, big.NewInt(200000))
	outputs[uint32(len(outputs))] = cardano.UTxO{Address: buyer, Lovelace: change.String(), Assets: []cardano.Asset{{Unit: payment, Quantity: "100"}}}
	return e, source, outputs, []cardano.UTxO{source, funding}, actor, receipt
}
func fliprIncidentalProof(e *Engine, s cardano.UTxO, o map[uint32]cardano.UTxO, in []cardano.UTxO, a, r string, branch uint64) SpendEvidence {
	if _, err := cardano.AuthenticateFliprNativeOrder(s, "mainnet"); err == nil {
		return e.fliprNativeValueSaleEvidence(s, branch, 0, in, o, a, r)
	}
	return e.legacyNamedSaleEvidence(s, branch, 0, in, o, a, r)
}
func TestFliprIncidentalHistoryPricesOnlyDatumNFT(t *testing.T) {
	for _, form := range []string{"flipr-v1", "flipr-v2", "native-empty", "native-name"} {
		t.Run(form, func(t *testing.T) {
			e, s, o, in, a, r := fliprIncidentalFixture(t, form, strings.HasPrefix(form, "native"))
			proof := fliprIncidentalProof(e, s, o, in, a, r, 0)
			if proof.Action != "buy" || len(proof.Members) != 1 || proof.Members[0] != s.Assets[0] || proof.OrderID == "" {
				t.Fatal("incidental source acquired price membership", proof)
			}
			if form == "flipr-v1" || form == "flipr-v2" {
				d, err := cardano.DecodeForeignOrder(s, "mainnet")
				if err != nil || proof.PriceLovelace != d.Legacy.Flipr.Price.String() {
					t.Fatal("incidental escrow changed nominal ADA volume", proof, err)
				}
			}
			if strings.HasPrefix(form, "native") && (proof.PriceLovelace != "0" || !reflect.DeepEqual(proof.PriceAssets, []cardano.Asset{{Unit: s.Assets[1].Unit, Quantity: "9007199254740993"}})) {
				t.Fatal("source refund or ADA minimum became native price", proof)
			}
		})
	}
}
func TestFliprIncidentalHistoryRejectsSourceRefundReuseAndIncompleteContext(t *testing.T) {
	for _, mutation := range []string{"refund-under", "diversion", "payment-reuse", "missing-funding", "funding-quantity", "new-native-unit", "wrong-buyer", "wrong-actor", "source-quantity", "duplicate-input", "branch", "receipt"} {
		t.Run(mutation, func(t *testing.T) {
			e, s, o, in, a, r := fliprIncidentalFixture(t, "native-empty", true)
			branch := uint64(0)
			payment := s.Assets[1].Unit
			refund := uint32(0)
			for i, out := range o {
				if out.Quantity(payment).String() == "18446744073709551615" {
					refund = i
				}
			}
			switch mutation {
			case "refund-under":
				out := o[refund]
				out.Assets = append([]cardano.Asset{}, out.Assets...)
				out.Assets[0].Quantity = new(big.Int).Sub(out.Quantity(payment), big.NewInt(1)).String()
				o[refund] = out
				change := o[uint32(len(o)-1)]
				change.Assets = append([]cardano.Asset{}, change.Assets...)
				change.Assets[0].Quantity = "101"
				o[uint32(len(o)-1)] = change
			case "payment-reuse":
				// Keep the complete source refund, but remove the additional seller
				// price and return it as buyer change. This conserves every unit;
				// the refund must not also satisfy the independent price obligation.
				out := o[0]
				q := out.Quantity(payment)
				out.Assets = nil
				o[0] = out
				change := o[uint32(len(o)-1)]
				change.Assets = append([]cardano.Asset{}, change.Assets...)
				change.Assets[0].Quantity = new(big.Int).Add(change.Quantity(payment), q).String()
				o[uint32(len(o)-1)] = change
			case "diversion":
				out := o[refund]
				out.Address = in[1].Address
				o[refund] = out
			case "missing-funding":
				in = in[:1]
			case "funding-quantity":
				in[1].Assets = append([]cardano.Asset{}, in[1].Assets...)
				in[1].Assets[0].Quantity = "1"
			case "new-native-unit":
				out := o[0]
				out.Assets = append(append([]cardano.Asset{}, out.Assets...), cardano.Asset{Unit: strings.Repeat("98", 28), Quantity: "1"})
				o[0] = out
			case "wrong-buyer":
				for i, out := range o {
					if out.Quantity(s.Assets[0].Unit).Sign() > 0 {
						out.Address, _ = cardano.FromKeys(strings.Repeat("99", 28), "", "mainnet")
						o[i] = out
					}
				}
			case "wrong-actor":
				a = strings.Repeat("99", 28)
			case "source-quantity":
				s.Assets = append([]cardano.Asset{}, s.Assets...)
				s.Assets[0].Quantity = "2"
				in[0] = s
			case "duplicate-input":
				in = append(in, in[1])
			case "branch":
				branch = 1
			case "receipt":
				for i, out := range o {
					if out.Quantity(r).Sign() > 0 {
						out.Assets = append([]cardano.Asset{}, out.Assets...)
						for j, asset := range out.Assets {
							if asset.Unit == r {
								out.Assets[j].Quantity = "2"
							}
						}
						o[i] = out
					}
				}
			}
			if proof := e.fliprNativeValueSaleEvidence(s, branch, 0, in, o, a, r); proof.Action != "" {
				t.Fatal("invalid retained economic proof counted", mutation, proof)
			}
		})
	}
}

func TestFliprIncidentalCanonicalHistoryRollbackReplay(t *testing.T) {
	for _, form := range []string{"flipr-v1", "flipr-v2", "native-empty", "native-name"} {
		t.Run(form, func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource = "ogmios"
			fixture, source, outputs, inputs, actor, receipt := fliprIncidentalFixture(t, form, strings.HasPrefix(form, "native"))
			e.Provider.Config.Public.Release = fixture.Provider.Config.Public.Release
			e.Venues = []Venue{{Venue: "flipr", Address: source.Address}}
			ctx := context.Background()
			create := historyRawTx(source.TxHash, []any{}, []any{historyRawOutput(inputs[1].Address, "2000000", "", "", ""), legacyJPGValueRawOutput(source)}, nil)
			create["datums"] = store.Document{source.DatumHash: source.Datum}
			funding := historyRawTx(inputs[1].TxHash, []any{}, []any{legacyJPGValueRawOutput(inputs[1]), historyRawOutput(source.Address, "2000000", "", "", "")}, nil)
			persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("dd", 32), Transactions: []store.Document{create, funding}})
			produced := []any{}
			for i := 0; i < len(outputs); i++ {
				produced = append(produced, legacyJPGValueRawOutput(outputs[uint32(i)]))
			}
			mint := store.Document{}
			if receipt != "" {
				mint[receipt[:56]] = store.Document{receipt[56:]: "1"}
			}
			spent := historyRawTx(strings.Repeat("cc", 32), []any{historyBatchInput(inputs[1].TxHash), store.Document{"transaction": store.Document{"id": source.TxHash}, "index": int64(source.Index)}}, produced, mint)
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
			proof, err := e.spendEvidence(ctx, match, "flipr", retained)
			if err != nil || proof.Action != "buy" || len(proof.Members) != 1 {
				t.Fatal("canonical complete source proof", proof, err)
			}
			listing, _, err := cardano.DecodeMarket("flipr", source, "mainnet", nil)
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
			forced := errors.New("forced Flipr rollback")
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
				t.Fatal("incidental units duplicated price", members, count, price, err)
			}
			for _, mutation := range []string{"mint", "missing-mint", "signer", "redeemer", "missing-funding"} {
				query := ""
				var value any
				switch mutation {
				case "mint":
					query = `UPDATE chain_history_transactions SET transaction_mint=$2::jsonb WHERE transaction_id=$1`
					value = `{"` + source.Assets[1].Unit + `":"1"}`
				case "missing-mint":
					query = `UPDATE chain_history_transactions SET transaction_mint=$2::jsonb WHERE transaction_id=$1`
					value = nil
				case "signer":
					query = `UPDATE chain_history_transactions SET required_extra_signatories=$2::jsonb WHERE transaction_id=$1`
					value = `["` + strings.Repeat("99", 28) + `"]`
				case "redeemer":
					query = `UPDATE chain_history_transactions SET spending_redeemers=$2::jsonb WHERE transaction_id=$1`
					value = `{"0":"` + match.Spent.Redeemer + `"}`
				case "missing-funding":
					query = `UPDATE chain_history_transactions SET outputs=$2::jsonb WHERE transaction_id=$1`
					value = `[]`
				}
				id := match.Spent.TxHash
				if mutation == "missing-funding" {
					id = inputs[1].TxHash
				}
				tx, er := e.DB.Pool.Begin(ctx)
				if er != nil {
					t.Fatal(er)
				}
				// Apply the mutation in a committed transaction so the independent retained
				// history reader observes it, then restore the exact original field below.
				var original []byte
				column := map[string]string{"mint": "transaction_mint", "missing-mint": "transaction_mint", "signer": "required_extra_signatories", "redeemer": "spending_redeemers", "missing-funding": "outputs"}[mutation]
				if er = tx.QueryRow(ctx, `SELECT `+column+` FROM chain_history_transactions WHERE transaction_id=$1`, id).Scan(&original); er != nil {
					t.Fatal(er)
				}
				if _, er = tx.Exec(ctx, query, id, value); er != nil {
					t.Fatal(er)
				}
				if er = tx.Commit(ctx); er != nil {
					t.Fatal(er)
				}
				bad, er := e.spendEvidence(ctx, match, "flipr", retained)
				if er != nil || bad.Action != "" {
					t.Fatal("mutated canonical context counted", mutation, bad, er)
				}
				restore := `UPDATE chain_history_transactions SET ` + column + `=$2::jsonb WHERE transaction_id=$1`
				if _, er = e.DB.Pool.Exec(ctx, restore, id, original); er != nil {
					t.Fatal(er)
				}
			}
		})
	}
}
