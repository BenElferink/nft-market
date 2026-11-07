package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

type legacySettlementWitness struct {
	Profile, TxHash, DatumHash, DatumCBOR, RedeemerCBOR string
	Source                                              cardano.UTxO
}

func legacySettlementOriginal(t *testing.T, profile string) legacySettlementWitness {
	t.Helper()
	raw, err := os.ReadFile("../../../packages/tx/test-fixtures/legacy-mainnet-witnesses.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct{ Witnesses []legacySettlementWitness }
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, witness := range fixture.Witnesses {
		if witness.Profile == profile {
			witness.Source.Datum, witness.Source.DatumType, witness.Source.DatumHash = witness.DatumCBOR, "hash", witness.DatumHash
			return witness
		}
	}
	t.Fatal("missing original legacy preimage", profile)
	return legacySettlementWitness{}
}

func legacySettlementMatch(input cardano.UTxO) provider.Match {
	m := provider.Match{TxHash: input.TxHash, Index: input.Index, Address: input.Address, DatumType: input.DatumType, DatumHash: input.DatumHash, Datum: input.Datum}
	m.Value.Coins = json.Number(input.Lovelace)
	m.Value.Assets = map[string]json.Number{}
	for _, asset := range input.Assets {
		m.Value.Assets[asset.Unit] = json.Number(asset.Quantity)
	}
	return m
}

func legacySettlementRebind(t *testing.T, input cardano.UTxO, datum any) cardano.UTxO {
	t.Helper()
	raw, err := cardano.PlutusDataCBOR(datum)
	if err != nil {
		t.Fatal(err)
	}
	hash := blake2b.Sum256(raw)
	input.Datum, input.DatumHash = hex.EncodeToString(raw), hex.EncodeToString(hash[:])
	return input
}

// These are synthetic ledger contexts, not historical-success fixtures. They
// preserve original Genesis/Offers datum preimages where possible; altered ask
// and collection forms have newly bound hashes. Exact program execution lives
// in cardano/legacy_purchase_test.go and does not imply a submitted transaction.
func legacySettlementContext(t *testing.T, profile, kind string, receipt bool) (*Engine, provider.Match, []provider.Match, string) {
	t.Helper()
	if profile == "flipr-v1" || profile == "flipr-v2" {
		e, source, outputs, _ := fliprSettlementContext(t, profile)
		unit := source.UTxO().Assets[0].Unit
		if receipt {
			authorization, err := cardano.NewLegacyFeeReceipt(strings.Repeat("55", 28), source.UTxO().Ref)
			if err != nil {
				t.Fatal(err)
			}
			for i := range outputs {
				if outputs[i].UTxO().Quantity(unit).Sign() > 0 {
					outputs[i].Value.Assets[authorization.Unit] = "1"
				}
			}
		}
		return e, source, outputs, unit
	}
	witness := legacySettlementOriginal(t, profile)
	input := witness.Source
	buyer, _ := cardano.FromKeys(strings.Repeat("22", 28), strings.Repeat("77", 28), "mainnet")
	outputs := []cardano.UTxO{}
	unit := ""
	if profile == "jpg-legacy-offers" {
		original, err := cardano.ParseLegacyJPGOrder(input, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		unit = original.Policy + original.Name
		if kind != "asset" {
			value, err := cardano.Datum(input.Datum)
			if err != nil {
				t.Fatal(err)
			}
			_, fields, _ := cardano.Constr(value)
			rows := append([]any(nil), fields[1].([]any)...)
			for index, payout := range original.Payouts {
				if _, target := payout.Expected[original.Policy]; !target {
					continue
				}
				_, values, _ := cardano.Constr(rows[index])
				var expected any
				if kind == "ask" {
					expected = map[any]any{cbor.ByteString(""): cbor.Tag{Number: 121, Content: []any{uint64(0), map[any]any{cbor.ByteString(""): uint64(100_000_000)}}}}
				} else {
					policy, _ := hex.DecodeString(original.Policy)
					expected = map[any]any{cbor.ByteString(string(policy)): cbor.Tag{Number: 121, Content: []any{uint64(1), map[any]any{}}}}
					unit = original.Policy + "42"
				}
				rows[index] = cbor.Tag{Number: 121, Content: []any{values[0], expected}}
			}
			input = legacySettlementRebind(t, input, cbor.Tag{Number: 121, Content: []any{fields[0], rows}})
			if kind == "ask" {
				input.Lovelace, input.Assets = "2000000", []cardano.Asset{{Unit: unit, Quantity: "1"}}
			}
		}
		order, err := cardano.ParseLegacyJPGOrder(input, "mainnet")
		if err != nil || order.Kind != kind {
			t.Fatal("synthetic strict legacy expected-value context", order, err)
		}
		requested := new(big.Int)
		for _, payout := range order.Payouts {
			output := cardano.UTxO{Address: payout.Address, Lovelace: payout.Lovelace.String()}
			if _, target := payout.Expected[order.Policy]; target {
				output.Lovelace, output.Assets = "2000000", []cardano.Asset{{Unit: unit, Quantity: "1"}}
			}
			requested.Add(requested, payout.Lovelace)
			outputs = append(outputs, output)
		}
		if kind == "ask" {
			outputs = append(outputs, cardano.UTxO{Address: buyer, Lovelace: input.Lovelace, Assets: input.Assets})
		} else {
			outputs = append(outputs, cardano.UTxO{Address: buyer, Lovelace: new(big.Int).Sub(order.Price, requested).String()})
		}
	} else {
		datum, err := cardano.DecodeLegacyMarket(input, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		plan, err := cardano.PlanLegacyBuy(datum, input)
		if err != nil {
			t.Fatal(err)
		}
		unit = datum.Sale.Policy + datum.Sale.Name
		for _, payout := range plan.Payouts {
			outputs = append(outputs, cardano.UTxO{Address: payout.Address, Lovelace: payout.Lovelace.String()})
		}
		outputs = append(outputs, cardano.UTxO{Address: buyer, Lovelace: input.Lovelace, Assets: input.Assets})
	}
	if receipt {
		authorization, err := cardano.NewLegacyFeeReceipt(strings.Repeat("55", 28), input.Ref)
		if err != nil {
			t.Fatal(err)
		}
		for index := range outputs {
			if outputs[index].Quantity(unit).Sign() > 0 {
				outputs[index].Assets = append(append([]cardano.Asset(nil), outputs[index].Assets...), cardano.Asset{Unit: authorization.Unit, Quantity: "1"})
			}
		}
	}
	m := legacySettlementMatch(input)
	m.Created = &provider.Point{Slot: 100, Hash: strings.Repeat("d", 64)}
	m.Spent = &provider.MatchSpend{Point: provider.Point{Slot: 200, Hash: strings.Repeat("e", 64)}, TxHash: strings.Repeat("b", 64)}
	action := "buy"
	if profile == "jpg-legacy-offers" && kind != "ask" {
		action = "fill"
	}
	redeemer, err := cardano.LegacyMarketRedeemer(profile, action)
	if err != nil {
		t.Fatal(err)
	}
	m.Spent.Redeemer = cborHex(t, redeemer)
	produced := []provider.Match{}
	for index, output := range outputs {
		output.Ref = cardano.Ref{TxHash: m.Spent.TxHash, Index: uint32(index)}
		produced = append(produced, legacySettlementMatch(output))
	}
	venue := "jpg-v2"
	if profile == "genesis-v2" || profile == "genesis-v3" {
		venue = "genesishouse"
	}
	e := legacyJPGEngine()
	e.Venues = []Venue{{Venue: venue, Address: input.Address}}
	return e, m, produced, unit
}

func TestLegacyQualifiedSyntheticSettlementsAndReceiptTolerance(t *testing.T) {
	for _, form := range []struct{ profile, kind string }{{"jpg-legacy-buysell", "ask"}, {"genesis-v2", "ask"}, {"genesis-v3", "ask"}, {"jpg-legacy-offers", "ask"}, {"jpg-legacy-offers", "asset"}, {"jpg-legacy-offers", "collection"}} {
		for _, receipt := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%s/receipt=%t", form.profile, form.kind, receipt), func(t *testing.T) {
				e, source, outputs, unit := legacySettlementContext(t, form.profile, form.kind, receipt)
				venue := e.Venues[0].Venue
				proof, err := legacySettlementPureEvidence(e, source, venue, outputs, strings.Repeat("22", 28))
				want := "buy"
				if form.kind != "ask" {
					want = "accept"
				}
				if err != nil || proof.Action != want || proof.Unit != unit {
					t.Fatal("qualified local context lost sale or counted receipt as NFT", proof, err)
				}
				listing, offer, err := cardano.DecodeMarket(venue, source.UTxO(), "mainnet", nil)
				if err != nil {
					t.Fatal(err)
				}
				var listings, offers []store.Document
				id := ""
				if listing != nil {
					listings, id = []store.Document{listing}, store.String(listing, "id")
				} else {
					offers, id = []store.Document{offer}, store.String(offer, "id")
				}
				observed := []TxOutput{}
				for _, output := range outputs {
					units := []string{}
					for _, asset := range output.UTxO().Assets {
						units = append(units, asset.Unit)
					}
					observed = append(observed, TxOutput{Address: output.Address, Lovelace: coins(output.UTxO()), Units: units})
				}
				events := EventsFromSpend(source.Spent.TxHash, time.Unix(0, 0), listings, offers, nil, nil, observed, e.Venues, map[string]SpendEvidence{id: proof})
				if len(events) != 1 || (events[0]["kind"] != "sale" && events[0]["kind"] != "accept") || events[0]["unit"] != unit {
					t.Fatal("settlement did not reach one sale/accept event for source NFT", events)
				}
			})
		}
	}
}

func TestLegacyGenesisOriginalCancellationIsNotSyntheticBuyEvidence(t *testing.T) {
	e, m, outputs, _ := legacySettlementContext(t, "genesis-v3", "ask", false)
	m.Spent.Redeemer = legacySettlementOriginal(t, "genesis-v3").RedeemerCBOR
	proof, err := legacySettlementPureEvidence(e, m, "genesishouse", outputs, strings.Repeat("22", 28))
	if err != nil || proof.Action != "" {
		t.Fatal("original Genesis cancellation was treated as a buy", proof, err)
	}
}

func TestLegacyQualifiedSettlementNegativeBoundaries(t *testing.T) {
	forms := []struct{ profile, kind string }{{"jpg-legacy-buysell", "ask"}, {"genesis-v2", "ask"}, {"genesis-v3", "ask"}, {"jpg-legacy-offers", "ask"}, {"jpg-legacy-offers", "asset"}, {"jpg-legacy-offers", "collection"}}
	for _, form := range forms {
		for _, scenario := range []string{"cancel", "redeemer-fields", "bad-datum-hash", "inline-source", "wrong-deployment", "missing-redeemer", "unconfirmed", "missing-nft", "wrong-target", "owner-transfer", "underpaid-venue", "underpaid-royalty", "underpaid-seller", "wrong-output-transaction", "duplicate-output", "duplicate-nft"} {
			if form.profile == "genesis-v2" && scenario == "underpaid-royalty" {
				continue // This exact ABI has no royalty obligation.
			}
			t.Run(form.profile+"/"+form.kind+"/"+scenario, func(t *testing.T) {
				e, source, outputs, unit := legacySettlementContext(t, form.profile, form.kind, false)
				order, err := cardano.DecodeForeignOrder(source.UTxO(), "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				switch scenario {
				case "cancel":
					redeemer, _ := cardano.LegacyMarketRedeemer(form.profile, "cancel")
					source.Spent.Redeemer = cborHex(t, redeemer)
				case "redeemer-fields":
					index := uint64(121)
					if form.profile == "jpg-legacy-offers" {
						index++
					}
					source.Spent.Redeemer = cborHex(t, cbor.Tag{Number: index, Content: []any{uint64(0)}})
				case "bad-datum-hash":
					source.DatumHash = strings.Repeat("f", 64)
				case "inline-source":
					source.DatumType = "inline"
				case "wrong-deployment":
					source.Address = historyAddress(t, "1")
				case "missing-redeemer":
					source.Spent.Redeemer = ""
				case "unconfirmed":
					source.Spent.Slot = 0
				case "missing-nft", "wrong-target", "owner-transfer", "duplicate-nft":
					for index := range outputs {
						if outputs[index].UTxO().Quantity(unit).Sign() == 0 {
							continue
						}
						switch scenario {
						case "missing-nft":
							outputs[index].Value.Assets = nil
						case "wrong-target":
							outputs[index].Value.Assets = map[string]json.Number{strings.Repeat("a", 56) + "41": "1"}
						case "owner-transfer":
							if form.kind == "ask" {
								outputs[index].Address, _ = cardano.FromKeys(order.Owner, strings.Repeat("88", 28), "mainnet")
							} else {
								// The offeror receives the NFT, but all ADA is only
								// returned to that same wallet: no distinct seller.
								outputs[len(outputs)-1].Address = order.Seller
							}
						case "duplicate-nft":
							copy := outputs[index]
							copy.Index = 99
							outputs = append(outputs, copy)
						}
					}
				case "underpaid-venue", "underpaid-royalty", "underpaid-seller":
					address := ""
					if form.profile == "jpg-legacy-offers" {
						for _, payout := range order.Payouts {
							label, _ := cardano.LegacyJPGPayoutLabel(payout.Address, order.Owner)
							if (scenario == "underpaid-venue" && label == "Venue fee") || (scenario == "underpaid-royalty" && label == "Collection royalties") || (scenario == "underpaid-seller" && form.kind == "ask" && label == "Seller") {
								address = payout.Address
							}
						}
						if scenario == "underpaid-seller" && form.kind != "ask" {
							address, _ = cardano.FromKeys(strings.Repeat("22", 28), strings.Repeat("77", 28), "mainnet")
						}
					} else {
						datum, _ := cardano.DecodeLegacyMarket(source.UTxO(), "mainnet")
						key := datum.Owner
						if scenario == "underpaid-venue" {
							key = datum.Sale.FeeKey
						} else if scenario == "underpaid-royalty" {
							key = datum.Sale.RoyaltyKey
						}
						address, _ = cardano.FromKeys(key, "", "mainnet")
					}
					if address == "" {
						t.Fatal("missing negative payout role")
					}
					for index := range outputs {
						if outputs[index].Address == address {
							outputs[index].Value.Coins = "0"
						}
					}
				case "wrong-output-transaction":
					outputs[0].TxHash = strings.Repeat("f", 64)
				case "duplicate-output":
					outputs = append(outputs, outputs[0])
				}
				proof, err := legacySettlementPureEvidence(e, source, e.Venues[0].Venue, outputs, strings.Repeat("22", 28))
				if err != nil || proof.Action != "" {
					t.Fatal("incomplete legacy settlement fabricated a sale", proof, err)
				}
			})
		}
	}
}

func TestLegacyExpectedMapsAggregateBeforePaymentCoverage(t *testing.T) {
	policy := strings.Repeat("a", 56)
	value := func(ada int64, wildcard int64, exact int64) cardano.ExpectedValue {
		return cardano.ExpectedValue{"": {Wildcard: new(big.Int), Tokens: map[string]*big.Int{"": big.NewInt(ada)}}, policy: {Wildcard: big.NewInt(wildcard), Tokens: map[string]*big.Int{"41": big.NewInt(exact)}}}
	}
	required := legacyExpectedPayouts(&cardano.ForeignOrder{Payouts: []cardano.ForeignPayout{{Address: "recipient", Expected: value(1_000_000, 1, 1)}, {Address: "recipient", Expected: value(2_000_000, 1, 1)}}})["recipient"]
	for _, scenario := range []struct {
		ada, exact, other int64
		want              bool
	}{{3_000_000, 2, 2, true}, {2_999_999, 2, 2, false}, {3_000_000, 1, 2, false}, {3_000_000, 2, 1, false}} {
		if got := required.Covers(big.NewInt(scenario.ada), []cardano.Asset{{Unit: policy + "41", Quantity: fmt.Sprint(scenario.exact)}, {Unit: policy + "42", Quantity: fmt.Sprint(scenario.other)}}); got != scenario.want {
			t.Fatal("ADA, exact assets or wildcard assets reused across payouts", scenario, got)
		}
	}
}

func TestLegacyOffersFullAddressAndResidualAggregation(t *testing.T) {
	for _, kind := range []string{"ask", "asset", "collection"} {
		for _, scenario := range []string{"repeated-recipient", "reused-payment", "changed-fee-stake", "split-residual"} {
			t.Run(kind+"/"+scenario, func(t *testing.T) {
				e, source, outputs, _ := legacySettlementContext(t, "jpg-legacy-offers", kind, false)
				if scenario == "split-residual" && kind == "ask" {
					return // Residual ADA is specific to existing offers.
				}
				want := scenario == "repeated-recipient" || scenario == "split-residual"
				switch scenario {
				case "changed-fee-stake":
					order, err := cardano.ParseLegacyJPGOrder(source.UTxO(), "mainnet")
					if err != nil {
						t.Fatal(err)
					}
					for _, payout := range order.Payouts {
						if payout.Label != "Venue fee" {
							continue
						}
						for index := range outputs {
							if outputs[index].Address == payout.Address {
								outputs[index].Address = cardano.Enterprise(payout.Address)
							}
						}
					}
				case "split-residual":
					last := len(outputs) - 1
					extra := outputs[last]
					extra.Index = uint32(last + 1)
					extra.Address, _ = cardano.FromKeys(strings.Repeat("22", 28), strings.Repeat("88", 28), "mainnet")
					extra.Value.Coins = "1000000"
					outputs[last].Value.Coins = json.Number(new(big.Int).Sub(coins(outputs[last].UTxO()), big.NewInt(1_000_000)).String())
					outputs = append(outputs, extra)
				default:
					value, _ := cardano.Datum(source.Datum)
					_, fields, _ := cardano.Constr(value)
					rows := fields[1].([]any)
					_, first, _ := cardano.Constr(rows[0])
					_, second, _ := cardano.Constr(rows[1])
					rows[1] = cbor.Tag{Number: 121, Content: []any{first[0], second[1]}}
					rebound := legacySettlementRebind(t, source.UTxO(), cbor.Tag{Number: 121, Content: []any{fields[0], rows}})
					source.Datum, source.DatumHash = rebound.Datum, rebound.DatumHash
					outputs[1].Address = outputs[0].Address
					if scenario == "reused-payment" {
						outputs[1].Value.Coins = "0"
					}
				}
				proof, err := legacySettlementPureEvidence(e, source, "jpg-v2", outputs, strings.Repeat("22", 28))
				if err != nil || (proof.Action != "") != want {
					t.Fatal("full payout addresses or residual aggregation changed", proof, err)
				}
			})
		}
	}
}

// Pure synthetic contexts seed the actual body actor explicitly. Production
// obtains this argument only from legacyFillActor's canonical retained row.
func legacySettlementPureEvidence(e *Engine, source provider.Match, venue string, outputs []provider.Match, actor string) (SpendEvidence, error) {
	if source.Spent == nil {
		return SpendEvidence{}, nil
	}
	data, err := cardano.Datum(source.Spent.Redeemer)
	if err != nil {
		return SpendEvidence{}, nil
	}
	branch, fields, ok := cardano.Constr(data)
	if !ok {
		return SpendEvidence{}, nil
	}
	return e.externalSaleEvidence(source, venue, source.UTxO(), branch, fields, outputs, actor), nil
}

func legacySettlementHistory(t *testing.T, e *Engine, profile, kind string) (provider.Match, string, SpendEvidence) {
	t.Helper()
	fixtureEngine, source, outputs, unit := legacySettlementContext(t, profile, kind, kind == "ask")
	e.Venues = fixtureEngine.Venues
	e.Provider.Config.HistorySource, e.Provider.Config.OgmiosURL = "ogmios", "https://ogmios.fixture"
	toRaw := func(m provider.Match) store.Document {
		out := historyRawOutput(m.Address, string(m.Value.Coins), "", "", "")
		value := mapOf(out["value"])
		for asset, quantity := range m.Value.Assets {
			policy := mapOf(value[asset[:56]])
			if policy == nil {
				policy = store.Document{}
				value[asset[:56]] = policy
			}
			policy[asset[56:]] = quantity
		}
		if m.DatumHash != "" {
			out["datumHash"] = m.DatumHash
		}
		return out
	}
	create := historyRawTx(source.TxHash, []any{}, []any{toRaw(source)}, nil)
	create["datums"] = store.Document{source.DatumHash: source.Datum}
	persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
	produced := []any{}
	mint := store.Document{}
	for _, output := range outputs {
		produced = append(produced, toRaw(output))
		for asset, quantity := range output.Value.Assets {
			if asset == unit {
				continue
			}
			mint[asset[:56]] = store.Document{asset[56:]: quantity}
		}
	}
	consume := historyRawTx(source.Spent.TxHash, []any{store.Document{"transaction": store.Document{"id": source.TxHash}, "index": int64(source.Index)}}, produced, mint)
	consume["redeemers"] = []any{historyBatchRedeemer(0, source.Spent.Redeemer)}
	consume["requiredExtraSignatories"] = []any{strings.Repeat("22", 28)}
	if profile == "flipr-v1" || profile == "flipr-v2" {
		consume["requiredExtraSignatories"] = []any{strings.Repeat("66", 28)}
	}
	persistHistoryFixture(t, e, Block{Slot: 200, Hash: strings.Repeat("e", 64), Transactions: []store.Document{consume}})
	rows, err := e.historyMatches(context.Background(), source.Address, url.Values{"spent": {""}})
	if err != nil || len(rows) != 1 || rows[0].DatumHash != source.DatumHash {
		t.Fatal("original legacy hash identity changed in retained history", rows, err)
	}
	stored, err := e.storedDatum(context.Background(), rows[0].DatumHash)
	if err != nil || stored != source.Datum {
		t.Fatal("original legacy preimage changed in datum retention", stored, err)
	}
	retained, err := e.historyMatches(context.Background(), "*@"+source.Spent.TxHash, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	proof, err := e.spendEvidence(context.Background(), rows[0], e.Venues[0].Venue, retained)
	if err != nil || proof.Action == "" {
		t.Fatal("qualified synthetic ledger context lost spend evidence", proof, err)
	}
	tokenRiotHistoryOnlyUpstream(t, e, 5000)
	return rows[0], unit, proof
}

func TestLegacyQualifiedSyntheticHistoryIdempotentSQLAndAPI(t *testing.T) {
	for _, form := range []struct{ profile, kind string }{{"jpg-legacy-buysell", "ask"}, {"genesis-v2", "ask"}, {"genesis-v3", "ask"}, {"flipr-v1", "ask"}, {"flipr-v2", "ask"}, {"jpg-legacy-offers", "ask"}, {"jpg-legacy-offers", "asset"}, {"jpg-legacy-offers", "collection"}} {
		t.Run(form.profile+"/"+form.kind, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			source, unit, proof := legacySettlementHistory(t, e, form.profile, form.kind)
			work := Work{Kind: "spend-tx", Address: source.Address, Venue: e.Venues[0].Venue, TxHash: source.Spent.TxHash, Match: &source}
			for range 2 {
				if err := e.Process(ctx, claimWork(t, e, work)); err != nil {
					t.Fatal(err)
				}
				var sales, events int
				var volume string
				if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM activity WHERE kind IN ('sale','accept')),COALESCE((SELECT volume_lovelace::text FROM market_volume_totals WHERE policy_id=$1),'0')`, unit[:56]).Scan(&sales, &events, &volume); err != nil || sales != 1 || events != 1 || volume != proof.PriceLovelace {
					t.Fatal("native receipt counted as sale or SQL projection duplicated", sales, events, volume, proof, err)
				}
				page, err := e.DB.AssetPage(ctx, unit)
				if err != nil {
					t.Fatal(err)
				}
				readSales, _ := mapOf(page["catalog"])["sales"].([]store.Document)
				if len(readSales) != 1 || readSales[0]["priceLovelace"] != proof.PriceLovelace || mapOf(page["resolved"])["listed"] != false {
					t.Fatal("asset API read model differs from legacy settlement", page)
				}
				activity, err := e.DB.Activity(ctx, unit[:56], unit)
				if err != nil {
					t.Fatal(err)
				}
				confirmed := 0
				for _, event := range activity {
					if event["kind"] == "sale" || event["kind"] == "accept" {
						confirmed++
						if event["unit"] != unit || event["amountLovelace"] != proof.PriceLovelace || event["txHash"] != source.Spent.TxHash {
							t.Fatal("activity API lost legacy settlement identity", event)
						}
					}
				}
				if confirmed != 1 {
					t.Fatal("activity API lost or duplicated legacy settlement", activity)
				}
			}
		})
	}
}

func TestLegacyQualifiedSyntheticProjectionRollback(t *testing.T) {
	for _, form := range []struct{ profile, kind string }{{"genesis-v2", "ask"}, {"genesis-v3", "ask"}, {"flipr-v1", "ask"}, {"flipr-v2", "ask"}, {"jpg-legacy-offers", "asset"}} {
		t.Run(form.profile, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			source, _, _ := legacySettlementHistory(t, e, form.profile, form.kind)
			if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.nft175_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced sale rollback'; END $$; CREATE TRIGGER nft175_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.nft175_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			job := claimWork(t, e, Work{Kind: "spend-tx", Address: source.Address, Venue: e.Venues[0].Venue, TxHash: source.Spent.TxHash, Match: &source})
			if err := e.Process(ctx, job); err == nil {
				t.Fatal("forced projection rollback succeeded")
			}
			var count int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("partial legacy sale/activity/volume survived rollback", count, err)
			}
			if _, err := e.DB.Pool.Exec(ctx, `DROP TRIGGER nft175_fail_sale ON sales; DROP FUNCTION application.nft175_fail_sale()`); err != nil {
				t.Fatal(err)
			}
			if err := e.Process(ctx, job); err != nil {
				t.Fatal("durable retry of rolled-back legacy projection failed", err)
			}
		})
	}
}
