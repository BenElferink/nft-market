package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/url"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

func trHistoryConstr(index uint64, fields ...any) any {
	if fields == nil {
		fields = []any{}
	}
	tag := uint64(121) + index
	if index >= 7 {
		tag = 1280 + index - 7
	}
	return cbor.Tag{Number: tag, Content: fields}
}
func trHistoryEncode(t *testing.T, value any) string {
	t.Helper()
	b, err := cardano.Encode(value)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}
func trHistoryRewrite(t *testing.T, input tokenRiotIndexerWire, index int, value any) tokenRiotIndexerWire {
	t.Helper()
	d, err := cardano.Datum(input.DatumCBOR)
	if err != nil {
		t.Fatal(err)
	}
	tag, fields, ok := cardano.Constr(d)
	if !ok {
		t.Fatal("constructor missing")
	}
	fields[index] = value
	input.DatumCBOR = trHistoryEncode(t, trHistoryConstr(tag, fields...))
	input.DatumHash = ""
	return input
}
func trHistoryRef(ref cardano.Ref) any {
	return store.Document{"transaction": store.Document{"id": ref.TxHash}, "index": int(ref.Index)}
}

// Synthetic canonical history exercises the SQL read model. Separate VM vectors
// execute these exact plan branches against the complete mainnet programs.
func TestTokenRiotRemainingHistoryNativeAndBoundValueReadModels(t *testing.T) {
	for _, scenario := range []string{"native-buy", "value-offer", "ada-offer"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			e.Provider.Config.HistorySource = "ogmios"
			e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
			f := tokenRiotIndexerFixture(t)
			source := f.Witnesses[1].Input
			source.Ref = cardano.Ref{TxHash: strings.Repeat("1", 64)}
			e.Venues = []Venue{{"tokenriot", source.Address}}
			payment := strings.Repeat("cd", 28) + "41"
			policy, _ := hex.DecodeString(payment[:56])
			name, _ := hex.DecodeString(payment[56:])
			if scenario == "native-buy" {
				source = trHistoryRewrite(t, source, 1, trHistoryConstr(0, policy, name, uint64(100), uint64(0)))
				source = trHistoryRewrite(t, source, 3, trHistoryConstr(0, []any{}, []any{}))
			}
			buyer := cardano.TokenRiotPayTo{Payment: strings.Repeat("3", 56), Stake: strings.Repeat("4", 56)}
			buyerAddress, _ := cardano.TokenRiotPayToAddress(buyer, "mainnet")
			config := f.Configuration
			createConfig := historyRawTx(config.TxHash, []any{}, []any{tokenRiotRawOutput(config)}, nil)
			persistHistoryFixture(t, e, Block{Height: 1, Slot: 100, Hash: strings.Repeat("a", 64), Transactions: []store.Document{createConfig}})
			funding := historyRawOutput(buyerAddress, "20000000", payment, "100", "")
			createAsk := historyRawTx(source.TxHash, []any{}, []any{tokenRiotRawOutput(source), funding}, nil)
			persistHistoryFixture(t, e, Block{Height: 2, Slot: 110, Hash: strings.Repeat("b", 64), Transactions: []store.Document{createAsk}})
			var sourceRow provider.Match
			if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, source.Ref.String()).Scan(&sourceRow); err != nil {
				t.Fatal(err)
			}
			ask := sourceRow.UTxO()
			var configRow provider.Match
			if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, config.Ref.String()).Scan(&configRow); err != nil {
				t.Fatal(err)
			}
			var plan *cardano.TokenRiotPlan
			var priceAssets []cardano.Asset
			var offerRef cardano.Ref
			inputs := []any{trHistoryRef(source.Ref), trHistoryRef(cardano.Ref{TxHash: source.TxHash, Index: 1})}
			spends := []any{}
			actor := buyer.Payment
			if scenario == "native-buy" {
				native, err := cardano.TokenRiotTokenBuySettlement(ask, configRow.UTxO(), buyerAddress, payment, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				plan = native.TokenRiotPlan
				priceAssets = native.PriceAssets
				spends = append(spends, store.Document{"validator": store.Document{"purpose": "spend", "index": 0}, "redeemer": trHistoryEncode(t, plan.Spends[0].Redeemer)})
			} else {
				offerRef = cardano.Ref{TxHash: strings.Repeat("2", 64)}
				pay, _ := cardano.TokenRiotPayToData(buyer)
				askHash, _ := hex.DecodeString(ask.TxHash)
				offer := tokenRiotIndexerWire{Ref: offerRef, Address: ask.Address, Lovelace: "4000000", DatumType: "inline", DatumCBOR: trHistoryEncode(t, trHistoryConstr(2, pay, trHistoryConstr(0, askHash, uint64(0)), trHistoryConstr(0, uint64(1)), trHistoryConstr(0, []byte{}, []byte{}, uint64(0), uint64(0))))}
				if scenario == "value-offer" {
					offer.Assets = []cardano.Asset{{Unit: payment, Quantity: "500"}}
				}
				createOffer := historyRawTx(offer.TxHash, []any{}, []any{tokenRiotRawOutput(offer)}, nil)
				persistHistoryFixture(t, e, Block{Height: 3, Slot: 120, Hash: strings.Repeat("c", 64), Transactions: []store.Document{createOffer}})
				var row provider.Match
				if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, offer.Ref.String()).Scan(&row); err != nil {
					t.Fatal(err)
				}
				listing, doc, err := e.decoded(ctx, row, "tokenriot")
				if err != nil || listing != nil || doc == nil || doc["kind"] != "asset" || store.String(doc, "policyId") != ask.Assets[0].Unit[:56] {
					t.Fatal("bound target projection", listing, doc, err)
				}
				auth, _ := cardano.AuthenticateTokenRiotOrder(ask, "mainnet")
				owner, _ := cardano.TokenRiotPayToAddress(auth.Datum.Owner, "mainnet")
				actor = auth.Datum.Owner.Payment
				accepted, err := cardano.TokenRiotValueOfferSettlement(ask, row.UTxO(), configRow.UTxO(), owner, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				plan = accepted.TokenRiotPlan
				priceAssets = accepted.PriceAssets
				inputs = append(inputs, trHistoryRef(offer.Ref))
				for i, spend := range plan.Spends {
					index := 0
					if i == 1 {
						index = 2
					}
					spends = append(spends, store.Document{"validator": store.Document{"purpose": "spend", "index": index}, "redeemer": trHistoryEncode(t, spend.Redeemer)})
				}
			}
			outputs := []any{}
			for _, output := range plan.Outputs {
				coins := output.Lovelace.String()
				if output.Label == "Seller" && coins == "0" {
					coins = "2000000"
				}
				wire := tokenRiotIndexerWire{Address: output.Address, Lovelace: coins, Assets: output.Assets}
				outputs = append(outputs, tokenRiotRawOutput(wire))
			}
			changeUnit, changeQuantity := "", ""
			if scenario != "native-buy" {
				changeUnit, changeQuantity = payment, "100"
			}
			outputs = append(outputs, historyRawOutput(buyerAddress, "16800000", changeUnit, changeQuantity, ""))
			spentHash := strings.Repeat("5", 64)
			settle := historyRawTx(spentHash, inputs, outputs, nil)
			settle["references"] = []any{trHistoryRef(config.Ref)}
			settle["requiredExtraSignatories"] = []any{actor}
			settle["redeemers"] = spends
			persistHistoryFixture(t, e, Block{Height: 4, Slot: 130, Hash: strings.Repeat("d", 64), Transactions: []store.Document{settle}})
			if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, source.Ref.String()).Scan(&sourceRow); err != nil {
				t.Fatal(err)
			}
			produced, err := e.historyMatches(ctx, "*@"+spentHash, url.Values{})
			if err != nil {
				t.Fatal(err)
			}
			proof, err := e.spendEvidence(ctx, sourceRow, "tokenriot", produced)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "native-buy" {
				if proof.Action != "buy" || proof.PriceLovelace != "0" || len(proof.PriceAssets) != 1 || proof.PriceAssets[0].Quantity != "100" {
					t.Fatal("native consideration proof", proof)
				}
			} else {
				if proof.Action != "offer-source" {
					cfg, original, cfgErr := e.tokenRiotHistoricalConfiguration(ctx, sourceRow)
					ha, ho, pairErr := e.tokenRiotHistoricalPair(ctx, sourceRow)
					t.Fatalf("source pair proof missing: proof=%v config=%v original=%v cfgErr=%v ask=%v offer=%v pairErr=%v", proof, cfg != nil, original != nil, cfgErr, ha != nil, ho != nil, pairErr)
				}
				var offered provider.Match
				if err = e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, offerRef.String()).Scan(&offered); err != nil {
					t.Fatal(err)
				}
				proof, err = e.spendEvidence(ctx, offered, "tokenriot", produced)
				if err != nil || proof.Action != "accept" || proof.PriceLovelace != "4000000" || len(proof.PriceAssets) != len(priceAssets) {
					t.Fatal("paired actual Value proof", proof, err)
				}
			}
			for _, negative := range []string{"source-ada-short", "venue-short", "seller-short", "nft-redirect"} {
				changed := make([]provider.Match, len(produced))
				for i, row := range produced {
					changed[i] = row
					changed[i].Value.Assets = map[string]json.Number{}
					for unit, qty := range row.Value.Assets {
						changed[i].Value.Assets[unit] = qty
					}
				}
				for i, row := range changed {
					nft := row.UTxO().Quantity(ask.Assets[0].Unit).Sign() > 0
					if negative == "source-ada-short" && nft {
						n := new(big.Int)
						n.SetString(string(row.Value.Coins), 10)
						changed[i].Value.Coins = json.Number(n.Sub(n, big.NewInt(1)).String())
					}
					if negative == "nft-redirect" && nft {
						changed[i].Address = historyAddress(t, "9")
					}
					if negative == "venue-short" && row.Address == plan.Outputs[2].Address {
						changed[i].Value.Coins = "999999"
					}
					if negative == "seller-short" && row.Address == plan.Outputs[0].Address {
						if len(priceAssets) > 0 {
							changed[i].Value.Assets[priceAssets[0].Unit] = "1"
						} else {
							changed[i].Value.Coins = "1"
						}
					}
				}
				invalid, err := e.spendEvidence(ctx, sourceRow, "tokenriot", changed)
				if err != nil || invalid.Action != "" {
					t.Fatal("malformed Value evidence accepted", negative, invalid, err)
				}
			}
			if scenario != "native-buy" {
				var saved json.RawMessage
				if err = e.DB.Pool.QueryRow(ctx, `SELECT spending_redeemers FROM chain_history_transactions WHERE transaction_id=$1`, spentHash).Scan(&saved); err != nil {
					t.Fatal(err)
				}
				if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET spending_redeemers='{"0":"d87980","2":"d87d80"}'::jsonb WHERE transaction_id=$1`, spentHash); err != nil {
					t.Fatal(err)
				}
				invalid, err := e.spendEvidence(ctx, sourceRow, "tokenriot", produced)
				if err != nil || invalid.Action != "" {
					t.Fatal("changed paired redeemer accepted", invalid, err)
				}
				if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET spending_redeemers=$2::jsonb WHERE transaction_id=$1`, spentHash, saved); err != nil {
					t.Fatal(err)
				}
			}

			tokenRiotHistoryOnlyUpstream(t, e, 131)
			work := Work{Kind: "spend-tx", Venue: "tokenriot", Address: source.Address, TxHash: spentHash, Match: &sourceRow}
			for range 2 {
				if err = e.Process(ctx, claimWork(t, e, work)); err != nil {
					t.Fatal(err)
				}
			}
			var sales int
			var price, volume string
			var sale store.Document
			err = e.DB.Pool.QueryRow(ctx, `SELECT count(*),COALESCE(min(price_lovelace)::text,'0') FROM sales WHERE unit=$1`, ask.Assets[0].Unit).Scan(&sales, &price)
			if err != nil || sales != 1 {
				t.Fatal("idempotent sale", sales, err)
			}
			want := "0"
			if scenario != "native-buy" {
				want = "4000000"
			}
			if price != want {
				t.Fatal("token quantity became ADA", price, want)
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT COALESCE((SELECT volume_lovelace::text FROM market_volume_totals WHERE policy_id=$1),'0')`, ask.Assets[0].Unit[:56]).Scan(&volume); err != nil || volume != want {
				t.Fatal("ADA volume", volume, err)
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT body FROM sales WHERE unit=$1`, ask.Assets[0].Unit).Scan(&sale); err != nil {
				t.Fatal(err)
			}
			var stored []cardano.Asset
			if sale["priceAssets"] != nil {
				if err = json.Unmarshal(store.JSON(sale["priceAssets"]), &stored); err != nil {
					t.Fatal(err)
				}
			}
			if len(stored) != len(priceAssets) || len(stored) > 0 && stored[0] != priceAssets[0] {
				t.Fatal("sale lost original native Value", sale)
			}
			if scenario != "native-buy" {
				var offered provider.Match
				if err = e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, offerRef.String()).Scan(&offered); err != nil {
					t.Fatal(err)
				}
				_, doc, err := e.decoded(ctx, offered, "tokenriot")
				if err != nil || doc["recoveryOnly"] != true {
					t.Fatal("stale target was fillable", doc, err)
				}
			}
		})
	}
}
