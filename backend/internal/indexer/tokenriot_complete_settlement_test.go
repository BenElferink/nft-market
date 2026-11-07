package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

type tokenRiotCompleteHistoryFixture struct {
	ask, configuration, funding cardano.UTxO
	offer                       *cardano.UTxO
	plan                        *cardano.TokenRiotCompletePlan
	inputs                      []cardano.UTxO
	outputs                     map[uint32]cardano.UTxO
	fee                         *big.Int
}

func trCompleteUTxO(w tokenRiotIndexerWire) cardano.UTxO {
	return cardano.UTxO{Ref: w.Ref, Address: w.Address, Lovelace: w.Lovelace, Assets: append([]cardano.Asset{}, w.Assets...), DatumType: w.DatumType, Datum: w.DatumCBOR, DatumHash: w.DatumHash}
}
func trCompleteWire(u cardano.UTxO) tokenRiotIndexerWire {
	raw, _ := u.Datum.(string)
	return tokenRiotIndexerWire{Ref: u.Ref, Address: u.Address, Lovelace: u.Lovelace, Assets: u.Assets, DatumType: u.DatumType, DatumCBOR: raw, DatumHash: u.DatumHash}
}
func trCompleteFixture(t *testing.T, scenario string) tokenRiotCompleteHistoryFixture {
	t.Helper()
	data := tokenRiotIndexerFixture(t)
	wire := data.Witnesses[1].Input
	wire.Ref = cardano.Ref{TxHash: strings.Repeat("1", 64)}
	wire.Lovelace = "4000000"
	wire.Assets = []cardano.Asset{{Unit: strings.Repeat("ab", 28), Quantity: "17"}, {Unit: strings.Repeat("cd", 28) + "41", Quantity: "18446744073709551615"}}
	payment := strings.Repeat("ef", 28) + "41"
	if scenario == "same-unit" {
		payment = wire.Assets[0].Unit
	}
	if scenario == "native" || scenario == "same-unit" {
		policy, _ := hex.DecodeString(payment[:56])
		name, _ := hex.DecodeString(payment[56:])
		wire = trHistoryRewrite(t, wire, 1, trHistoryConstr(0, policy, name, uint64(100), uint64(0)))
	}
	if scenario == "zero-pair" || scenario == "negative-pair" {
		price := int64(0)
		if scenario == "negative-pair" {
			price = -1
		}
		wire = trHistoryRewrite(t, wire, 1, trHistoryConstr(0, []byte{}, []byte{}, price, uint64(0)))
	}
	ask, cfg := trCompleteUTxO(wire), trCompleteUTxO(data.Configuration)
	auth, err := cardano.AuthenticateTokenRiotCompleteOrder(ask, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	buyer := cardano.TokenRiotPayTo{Payment: strings.Repeat("3", 56), Stake: strings.Repeat("4", 56)}
	buyerAddress, _ := cardano.TokenRiotPayToAddress(buyer, "mainnet")
	actor := buyerAddress
	var offer *cardano.UTxO
	var plan *cardano.TokenRiotCompletePlan
	if scenario == "pair" || scenario == "zero-pair" || scenario == "negative-pair" {
		pay, _ := cardano.TokenRiotPayToData(buyer)
		hash, _ := hex.DecodeString(ask.TxHash)
		raw := trHistoryEncode(t, trHistoryConstr(2, pay, trHistoryConstr(0, hash, uint64(0)), trHistoryConstr(0, uint64(1)), trHistoryConstr(0, []byte{}, []byte{}, uint64(0), uint64(0))))
		o := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("2", 64)}, Address: ask.Address, Lovelace: "6000000", Assets: []cardano.Asset{{Unit: ask.Assets[0].Unit, Quantity: "5"}, {Unit: payment, Quantity: "18446744073709551615"}}, DatumType: "inline", Datum: raw}
		offer = &o
		actor, _ = cardano.TokenRiotPayToAddress(auth.Datum.Owner, "mainnet")
		plan, err = cardano.PlanTokenRiotCompleteOffer(ask, o, cfg, actor, nil, "mainnet")
	} else {
		selected := ""
		if scenario == "native" || scenario == "same-unit" {
			selected = payment
		}
		plan, err = cardano.PlanTokenRiotCompleteBuy(ask, cfg, buyerAddress, selected, nil, "mainnet")
	}
	if err != nil {
		t.Fatal(err)
	}
	funding := cardano.UTxO{Ref: cardano.Ref{TxHash: ask.TxHash, Index: 1}, Address: actor, Lovelace: "100000000", Assets: []cardano.Asset{{Unit: strings.Repeat("ee", 28), Quantity: "7"}}}
	if scenario == "native" || scenario == "same-unit" {
		funding.Assets = append(funding.Assets, cardano.Asset{Unit: payment, Quantity: "1000"})
	}
	inputs := []cardano.UTxO{ask, funding}
	if offer != nil {
		inputs = append(inputs, *offer)
	}
	outputs := map[uint32]cardano.UTxO{}
	total := new(big.Int)
	for _, input := range inputs {
		total.Add(total, input.Quantity("lovelace"))
	}
	fee := big.NewInt(200000)
	for i, out := range plan.Outputs {
		coins := new(big.Int).Set(out.Lovelace)
		if !out.ExactLovelace && coins.Cmp(big.NewInt(1000000)) < 0 {
			coins.SetInt64(1000000)
		}
		outputs[uint32(i)] = cardano.UTxO{Address: out.Address, Lovelace: coins.String(), Assets: append([]cardano.Asset{}, out.Assets...)}
		total.Sub(total, coins)
	}
	total.Sub(total, fee)
	assets := append([]cardano.Asset{}, funding.Assets...)
	if scenario == "native" || scenario == "same-unit" {
		for i := range assets {
			if assets[i].Unit == payment {
				assets[i].Quantity = "900"
			}
		}
	}
	outputs[uint32(len(outputs))] = cardano.UTxO{Address: actor, Lovelace: total.String(), Assets: assets}
	return tokenRiotCompleteHistoryFixture{ask, cfg, funding, offer, plan, inputs, outputs, fee}
}

func TestTokenRiotCompleteHistoryProvesRawAcquisitionAndEconomicPrice(t *testing.T) {
	for _, scenario := range []string{"ada", "native", "same-unit", "pair", "zero-pair", "negative-pair"} {
		t.Run(scenario, func(t *testing.T) {
			f := trCompleteFixture(t, scenario)
			e := legacyJPGEngine()
			primary := f.ask.Ref
			if f.offer != nil {
				primary = f.offer.Ref
			}
			proof := e.tokenRiotCompleteSaleProof(f.ask, f.offer, primary, f.plan, f.inputs, f.outputs, f.fee)
			want := "buy"
			if f.offer != nil {
				want = "accept"
			}
			if proof.Action != want || proof.PriceLovelace != f.plan.Price.String() || !reflect.DeepEqual(proof.Members, f.ask.Assets) || !reflect.DeepEqual(proof.PriceAssets, append([]cardano.Asset(nil), f.plan.PriceAssets...)) {
				t.Fatal("complete raw economic proof missing", proof)
			}
			reordered := append([]cardano.UTxO{}, f.inputs...)
			reordered[0].Assets = append([]cardano.Asset{}, reordered[0].Assets...)
			reordered[0].Assets[0], reordered[0].Assets[1] = reordered[0].Assets[1], reordered[0].Assets[0]
			if shuffled := e.tokenRiotCompleteSaleProof(f.ask, f.offer, primary, f.plan, reordered, f.outputs, f.fee); shuffled.Action != want {
				t.Fatal("native map iteration changed complete source authority", shuffled)
			}
			if f.offer != nil {
				source := e.tokenRiotCompleteSaleProof(f.ask, f.offer, f.ask.Ref, f.plan, f.inputs, f.outputs, f.fee)
				id, _ := cardano.CanonicalMarketOrderID("tokenriot-market", f.ask.Ref)
				if source.Action != "offer-source" || source.OrderID != id {
					t.Fatal("paired source was not suppressed under its own identity", source)
				}
			}
			if scenario == "native" || scenario == "same-unit" {
				if proof.PriceLovelace != "0" || proof.PriceAssets[0].Quantity != "100" {
					t.Fatal("raw native quantity became ADA volume", proof)
				}
			}
		})
	}
}

func TestTokenRiotCompleteHistoryRejectsDiversionOldBalancesAndPartialEvidence(t *testing.T) {
	for _, scenario := range []string{"ada", "same-unit", "pair"} {
		t.Run(scenario, func(t *testing.T) {
			base := trCompleteFixture(t, scenario)
			e := legacyJPGEngine()
			for _, mutation := range []string{"short-source", "redirect-source", "datum-output", "short-price", "old-buyer-balance", "missing-funding", "duplicate-input", "missing-fee", "wrong-fee", "short-source-ada", "short-venue"} {
				t.Run(mutation, func(t *testing.T) {
					f := base
					f.inputs = append([]cardano.UTxO{}, base.inputs...)
					f.outputs = map[uint32]cardano.UTxO{}
					for i, o := range base.outputs {
						o.Assets = append([]cardano.Asset{}, o.Assets...)
						f.outputs[i] = o
					}
					delivery := uint32(1)
					switch mutation {
					case "short-source":
						o := f.outputs[delivery]
						o.Assets[0].Quantity = "16"
						f.outputs[delivery] = o
					case "redirect-source":
						o := f.outputs[delivery]
						o.Address = historyAddress(t, "9")
						f.outputs[delivery] = o
					case "datum-output":
						o := f.outputs[delivery]
						o.DatumType = "inline"
						o.Datum = "d87980"
						f.outputs[delivery] = o
					case "short-price":
						o := f.outputs[0]
						if len(o.Assets) > 0 {
							o.Assets[0].Quantity = "1"
						} else {
							o.Lovelace = "1"
						}
						f.outputs[0] = o
					case "old-buyer-balance":
						buyer := f.outputs[delivery].Address
						input := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("9", 64)}, Address: buyer, Lovelace: "3000000", Assets: []cardano.Asset{{Unit: f.ask.Assets[0].Unit, Quantity: f.ask.Assets[0].Quantity}}}
						f.inputs = append(f.inputs, input)
						f.outputs[uint32(len(f.outputs))] = cardano.UTxO{Address: historyAddress(t, "9"), Lovelace: input.Lovelace, Assets: input.Assets}
					case "missing-funding":
						f.inputs = append(f.inputs[:1:1], f.inputs[2:]...)
					case "duplicate-input":
						f.inputs = append(f.inputs, f.inputs[1])
					case "missing-fee":
						f.fee = nil
					case "wrong-fee":
						f.fee = big.NewInt(200001)
					case "short-source-ada":
						o := f.outputs[delivery]
						o.Lovelace = "3999999"
						f.outputs[delivery] = o
					case "short-venue":
						o := f.outputs[2]
						o.Lovelace = "1"
						f.outputs[2] = o
					}
					primary := f.ask.Ref
					if f.offer != nil {
						primary = f.offer.Ref
					}
					if proof := e.tokenRiotCompleteSaleProof(f.ask, f.offer, primary, f.plan, f.inputs, f.outputs, f.fee); proof.Action != "" {
						t.Fatal("unsafe complete evidence admitted", mutation, proof)
					}
				})
			}
		})
	}
}

func persistTRCompleteHistory(t *testing.T, e *Engine, f tokenRiotCompleteHistoryFixture) (provider.Match, []provider.Match) {
	t.Helper()
	ctx := context.Background()
	e.Provider.Config.HistorySource = "ogmios"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	e.Venues = []Venue{{"tokenriot", f.ask.Address}}
	config := historyRawTx(f.configuration.TxHash, []any{}, []any{tokenRiotRawOutput(trCompleteWire(f.configuration))}, store.Document{})
	persistHistoryFixture(t, e, Block{Height: 1, Slot: 100, Hash: strings.Repeat("a", 64), Transactions: []store.Document{config}})
	create := historyRawTx(f.ask.TxHash, []any{}, []any{tokenRiotRawOutput(trCompleteWire(f.ask)), tokenRiotRawOutput(trCompleteWire(f.funding))}, store.Document{})
	persistHistoryFixture(t, e, Block{Height: 2, Slot: 110, Hash: strings.Repeat("b", 64), Transactions: []store.Document{create}})
	if f.offer != nil {
		create := historyRawTx(f.offer.TxHash, []any{}, []any{tokenRiotRawOutput(trCompleteWire(*f.offer))}, store.Document{})
		persistHistoryFixture(t, e, Block{Height: 3, Slot: 120, Hash: strings.Repeat("c", 64), Transactions: []store.Document{create}})
	}
	inputs := []any{}
	for _, u := range f.inputs {
		inputs = append(inputs, trHistoryRef(u.Ref))
	}
	outputs := []any{}
	for i := range len(f.outputs) {
		outputs = append(outputs, tokenRiotRawOutput(trCompleteWire(f.outputs[uint32(i)])))
	}
	spend := historyRawTx(strings.Repeat("5", 64), inputs, outputs, store.Document{})
	spend["references"] = []any{trHistoryRef(f.configuration.Ref)}
	spend["requiredExtraSignatories"] = []any{f.plan.RequiredSigner}
	spend["fee"] = store.Document{"ada": store.Document{"lovelace": json.Number(f.fee.String())}}
	reds := []any{}
	for _, s := range f.plan.Spends {
		index := 0
		for i, u := range f.inputs {
			if u.Ref == s.Ref {
				index = i
			}
		}
		reds = append(reds, historyBatchRedeemer(index, trHistoryEncode(t, s.Redeemer)))
	}
	spend["redeemers"] = reds
	persistHistoryFixture(t, e, Block{Height: 4, Slot: 130, Hash: strings.Repeat("d", 64), Transactions: []store.Document{spend}})
	primary := f.ask.Ref
	if f.offer != nil {
		primary = f.offer.Ref
	}
	var source provider.Match
	if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, primary.String()).Scan(&source); err != nil {
		t.Fatal(err)
	}
	produced, err := e.historyMatches(ctx, "*@"+source.Spent.TxHash, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	return source, produced
}

func TestTokenRiotCompleteHistoryCanonicalSQLRollbackReplayAndRawMembership(t *testing.T) {
	for _, scenario := range []string{"ada", "same-unit", "pair", "zero-pair", "negative-pair"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			f := trCompleteFixture(t, scenario)
			source, outputs := persistTRCompleteHistory(t, e, f)
			proof, err := e.spendEvidence(ctx, source, "tokenriot", outputs)
			want := "buy"
			if f.offer != nil {
				want = "accept"
			}
			if err != nil || proof.Action != want || len(proof.Members) != 2 || proof.PriceLovelace != f.plan.Price.String() {
				t.Fatal("canonical complete proof missing", proof, err)
			}

			listingDoc, offerDoc, err := e.decoded(ctx, source, "tokenriot")
			doc := listingDoc
			if f.offer != nil {
				doc = offerDoc
			}
			manifest := store.MarketOrderDocument(doc)
			if err != nil || manifest == nil || store.String(manifest, "orderId") != proof.OrderID || store.String(doc, "priceScope") != "order" {
				t.Fatal("actual complete read model lost source identity", listingDoc, offerDoc, err)
			}
			tokenRiotHistoryOnlyUpstream(t, e, 131)
			work := Work{Kind: "spend-tx", Venue: "tokenriot", Address: f.ask.Address, TxHash: source.Spent.TxHash, Match: &source}
			if _, err = e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.tr_complete_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced Token Riot aggregate rollback'; END $$; CREATE TRIGGER tr_complete_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.tr_complete_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			if err = e.Process(ctx, claimWork(t, e, work)); err == nil {
				t.Fatal("complete accounting forced rollback did not fail")
			}
			var count int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM sale_members)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM activity_members)+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("complete accounting rollback leaked", count, err)
			}
			if _, err = e.DB.Pool.Exec(ctx, `DROP TRIGGER tr_complete_fail_sale ON sales; DROP FUNCTION application.tr_complete_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err = e.Process(ctx, claimWork(t, e, work)); err != nil {
					t.Fatal("canonical complete spend processing failed", err)
				}
			}

			var members int
			var amount string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM sale_members),COALESCE((SELECT sum(volume_lovelace)::text FROM market_volume_totals),'0')`).Scan(&count, &members, &amount); err != nil || count != 1 || members != 2 || amount != proof.PriceLovelace {
				t.Fatal("raw source price multiplied across memberships", count, members, amount, err)
			}
			for _, a := range proof.Members {
				var raw string
				if err = e.DB.Pool.QueryRow(ctx, `SELECT quantity FROM sale_members WHERE unit=$1`, a.Unit).Scan(&raw); err != nil || raw != a.Quantity {
					t.Fatal("raw quantity lost", raw, err)
				}
			}
			var assets string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT COALESCE(body->'priceAssets','null'::jsonb)::text FROM sales`).Scan(&assets); err != nil {
				t.Fatal(err)
			}
			if scenario == "same-unit" && !strings.Contains(assets, `"100"`) {
				t.Fatal("raw native price lost", assets)
			}
			for _, mutation := range []string{"missing-fee", "wrong-fee", "mint", "signer", "funding-preimage", "coupled-redeemer"} {
				t.Run(mutation, func(t *testing.T) {
					var column string
					var replacement any
					hash := source.Spent.TxHash
					switch mutation {
					case "missing-fee":
						column = "transaction_fee"
						replacement = nil
					case "wrong-fee":
						column = "transaction_fee"
						replacement = "200001"
					case "mint":
						column = "transaction_mint"
						replacement = `{"` + f.ask.Assets[0].Unit + `":"1"}`
					case "signer":
						column = "required_extra_signatories"
						replacement = `[]`
					case "funding-preimage":
						column = "outputs"
						hash = f.ask.TxHash
						replacement = `[]`
					case "coupled-redeemer":
						column = "spending_redeemers"
						replacement = `{}`
					}
					var saved []byte
					if column == "transaction_fee" {
						var fee *string
						if er := e.DB.Pool.QueryRow(ctx, `SELECT transaction_fee FROM chain_history_transactions WHERE transaction_id=$1`, hash).Scan(&fee); er != nil {
							t.Fatal(er)
						}
						saved = []byte(*fee)
					} else {
						if er := e.DB.Pool.QueryRow(ctx, `SELECT `+column+` FROM chain_history_transactions WHERE transaction_id=$1`, hash).Scan(&saved); er != nil {
							t.Fatal(er)
						}
					}
					cast := "::jsonb"
					if column == "transaction_fee" {
						cast = ""
					}
					if _, er := e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET `+column+`=$2`+cast+` WHERE transaction_id=$1`, hash, replacement); er != nil {
						t.Fatal(er)
					}
					invalid, er := e.spendEvidence(ctx, source, "tokenriot", outputs)
					if er != nil || invalid.Action != "" {
						t.Fatal("incomplete canonical proof admitted", mutation, invalid, er)
					}
					if _, er = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET `+column+`=$2`+cast+` WHERE transaction_id=$1`, hash, string(saved)); er != nil {
						t.Fatal(er)
					}
				})
			}
		})
	}
}
