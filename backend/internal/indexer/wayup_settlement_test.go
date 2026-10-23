package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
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

func wayupIndexerDatum(t *testing.T, value any) (string, string) {
	t.Helper()
	raw, err := cardano.Encode(value)
	if err != nil {
		t.Fatal(err)
	}
	hash := blake2b.Sum256(raw)
	return hex.EncodeToString(raw), hex.EncodeToString(hash[:])
}

func wayupIndexerOutputs(rows []provider.Match) []TxOutput {
	outputs := []TxOutput{}
	for _, row := range rows {
		out := row.UTxO()
		units := []string{}
		for _, asset := range out.Assets {
			units = append(units, asset.Unit)
		}
		outputs = append(outputs, TxOutput{Address: row.Address, Lovelace: coins(out), Units: units})
	}
	return outputs
}

func wayupNormalWitness(t *testing.T) (*Engine, provider.Match, []provider.Match) {
	t.Helper()
	var fixture struct {
		Witnesses []struct {
			SpendingTxHash, DatumHash, DatumCBOR, RedeemerCBOR string
			SpentOutput                                        struct {
				TxHash string
				Index  uint32
			}
			Input struct {
				Address, Lovelace string
				Assets            []cardano.Asset
			}
			Outputs []struct {
				Index             uint32
				Address, Lovelace string
				Assets            []cardano.Asset
				DatumHash         *string
				InlineDatum       *struct{ Bytes string }
			}
		}
	}
	raw, err := os.ReadFile("../cardano/testdata/wayup-mainnet-witnesses.json")
	if err != nil || json.Unmarshal(raw, &fixture) != nil || len(fixture.Witnesses) < 1 {
		t.Fatal("retained Wayup witnesses unavailable", err)
	}
	w := fixture.Witnesses[0]
	m := provider.Match{TxHash: w.SpentOutput.TxHash, Index: w.SpentOutput.Index, Address: w.Input.Address, DatumHash: w.DatumHash, Datum: w.DatumCBOR, DatumType: "hash", Spent: &provider.MatchSpend{Point: provider.Point{Slot: 115179373}, TxHash: w.SpendingTxHash, Redeemer: w.RedeemerCBOR}}
	m.Value.Coins, m.Value.Assets = json.Number(w.Input.Lovelace), map[string]json.Number{}
	for _, asset := range w.Input.Assets {
		m.Value.Assets[asset.Unit[:56]+"."+asset.Unit[56:]] = json.Number(asset.Quantity)
	}
	outputs := []provider.Match{}
	for _, row := range w.Outputs {
		out := provider.Match{TxHash: w.SpendingTxHash, Index: row.Index, Address: row.Address, DatumType: "none"}
		out.Value.Coins, out.Value.Assets = json.Number(row.Lovelace), map[string]json.Number{}
		for _, asset := range row.Assets {
			out.Value.Assets[asset.Unit[:56]+"."+asset.Unit[56:]] = json.Number(asset.Quantity)
		}
		if row.DatumHash != nil {
			out.DatumHash = *row.DatumHash
		}
		if row.InlineDatum != nil {
			b, err := hex.DecodeString(row.InlineDatum.Bytes)
			if err != nil {
				t.Fatal(err)
			}
			out.Datum, out.DatumHash = wayupIndexerDatum(t, b)
			out.DatumType = "inline"
		}
		outputs = append(outputs, out)
	}
	e := legacyJPGEngine()
	e.Venues = []Venue{{Venue: "wayup", Address: m.Address}}
	return e, m, outputs
}

func TestWayupNormalSettlementAndSelfTransfer(t *testing.T) {
	for _, scenario := range []string{"historical-self-purchase", "distinct-buyer", "contract-fee-minimum", "underpaid-fee", "missing-fee", "fee-with-native-asset", "wrong-service-stake", "wrong-tag", "payout-order", "payout-with-native-asset", "cancel", "same-stake-self-transfer", "malformed-redeemer"} {
		t.Run(scenario, func(t *testing.T) {
			e, m, outputs := wayupNormalWitness(t)
			order, err := cardano.DecodeForeignOrder(m.UTxO(), "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			buyer, _ := cardano.FromKeys(strings.Repeat("77", 28), strings.Repeat("88", 28), "mainnet")
			if scenario != "historical-self-purchase" {
				outputs[3].Address = buyer
			}
			want := scenario == "distinct-buyer" || scenario == "contract-fee-minimum"
			switch scenario {
			case "contract-fee-minimum":
				outputs[0].Value.Coins = "1000000"
			case "underpaid-fee":
				outputs[0].Value.Coins = "999999"
			case "missing-fee":
				outputs = outputs[1:]
			case "fee-with-native-asset":
				outputs[0].Value.Assets = map[string]json.Number{strings.Repeat("aa", 28) + ".01": "1"}
			case "wrong-service-stake":
				outputs[0].Address, _ = cardano.FromKeys("5f08a64f580e581735070e1b1d2ce29ae6942ab45ccff5a1747d2283", "", "mainnet")
			case "wrong-tag":
				outputs[0].Datum, outputs[0].DatumHash = wayupIndexerDatum(t, make([]byte, 32))
			case "payout-order":
				outputs[1].Index, outputs[2].Index = outputs[2].Index, outputs[1].Index
			case "payout-with-native-asset":
				outputs[1].Value.Assets = map[string]json.Number{strings.Repeat("aa", 28) + ".01": "1"}
			case "cancel":
				m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 122, Content: []any{}})
			case "same-stake-self-transfer":
				outputs[3].Address, _ = cardano.FromKeys(strings.Repeat("99", 28), order.Owner, "mainnet")
			case "malformed-redeemer":
				m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{}})
			}
			proof, err := e.spendEvidence(context.Background(), m, "wayup", outputs)
			if err != nil || (proof.Action == "buy") != want {
				t.Fatal(scenario, proof, err)
			}
			if want {
				if proof.PriceLovelace != "" {
					t.Fatal("normal buy inherited an operator fee exemption")
				}
				listing, _, err := cardano.DecodeMarket("wayup", m.UTxO(), "mainnet", nil)
				if err != nil {
					t.Fatal(err)
				}
				events := EventsFromSpend(m.Spent.TxHash, time.Unix(1706745664, 0), []store.Document{listing}, nil, nil, nil, wayupIndexerOutputs(outputs), e.Venues, map[string]SpendEvidence{store.String(listing, "id"): proof})
				if len(events) != 1 || store.String(events[0], "kind") != "sale" || store.String(events[0], "amountLovelace") != "10000000" {
					t.Fatal("normal gross price changed", events)
				}
			}
		})
	}
}

type wayupOperatorFixture struct {
	Produced  []provider.Match
	Witnesses []struct {
		ScriptHash    string
		ValidContract bool
		Match         provider.Match
	}
}

func wayupOperatorWitnesses(t *testing.T) wayupOperatorFixture {
	t.Helper()
	var fixture wayupOperatorFixture
	raw, err := os.ReadFile("../../../packages/tx/test-fixtures/wayup-operator-mainnet.json")
	if err != nil || json.Unmarshal(raw, &fixture) != nil || len(fixture.Witnesses) != 4 {
		t.Fatal("operator mainnet witnesses unavailable", err)
	}
	return fixture
}

func TestWayupConfirmedOperatorPayoutsReachNetPriceSales(t *testing.T) {
	fixture := wayupOperatorWitnesses(t)
	for _, w := range fixture.Witnesses {
		m := w.Match
		t.Run(m.UTxO().Ref.String(), func(t *testing.T) {
			if !w.ValidContract || w.ScriptHash != cardano.WayupScriptHash {
				t.Fatal("unproven mainnet execution")
			}
			if _, err := cardano.AuthenticatedDatum(m.UTxO()); err != nil {
				t.Fatal("raw datum identity changed", err)
			}
			e := legacyJPGEngine()
			e.Venues = []Venue{{Venue: "wayup", Address: m.Address}}
			order, err := cardano.DecodeForeignOrder(m.UTxO(), "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			price := new(big.Int)
			for _, p := range order.Wayup.Payouts {
				price.Add(price, p.Lovelace)
			}
			proof, err := e.spendEvidence(context.Background(), m, "wayup", fixture.Produced)
			if err != nil || proof.Action != "buy" || proof.Unit != order.Policy+order.Name || proof.PriceLovelace != price.String() || proof.PriceLovelace == order.Price.String() {
				t.Fatal("operator settlement price lost", proof, err)
			}
			listing, _, err := cardano.DecodeMarket("wayup", m.UTxO(), "mainnet", nil)
			if err != nil {
				t.Fatal(err)
			}
			events := EventsFromSpend(m.Spent.TxHash, time.Unix(1792526075, 0), []store.Document{listing}, nil, nil, nil, wayupIndexerOutputs(fixture.Produced), e.Venues, map[string]SpendEvidence{store.String(listing, "id"): proof})
			if len(events) != 1 || store.String(events[0], "kind") != "sale" || store.String(events[0], "amountLovelace") != price.String() {
				t.Fatal("waived fee fabricated sale volume", events)
			}
		})
	}
}

func TestWayupCompleteSourcesRequireFullSettlementEvidence(t *testing.T) {
	for _, form := range []string{"bundle", "token-escrow"} {
		t.Run(form, func(t *testing.T) {
			fixture := wayupOperatorWitnesses(t)
			m := fixture.Witnesses[0].Match
			originalAssets := m.Value.Assets
			assets := map[string]json.Number{}
			if form == "bundle" {
				for unit, quantity := range m.Value.Assets {
					assets[unit] = quantity
				}
			}
			assets[strings.Repeat("ee", 28)+".42"] = "9"
			m.Value.Assets = assets
			if form == "token-escrow" {
				for i, output := range fixture.Produced {
					for unit := range originalAssets {
						if _, delivered := output.Value.Assets[unit]; delivered {
							fixture.Produced[i].Value.Assets = map[string]json.Number{strings.Repeat("ee", 28) + ".42": "9"}
						}
					}
				}
			}
			order, err := cardano.DecodeForeignOrder(m.UTxO(), "mainnet")
			if err != nil || order.RecoveryOnly || order.Wayup == nil || order.VenueValue == nil || len(order.VenueValue.Manifest.Offered) != len(m.UTxO().Assets) {
				t.Fatal("complete source lost authenticated raw membership", order, err)
			}
			e := legacyJPGEngine()
			e.Venues = []Venue{{Venue: "wayup", Address: m.Address}}
			for _, branch := range []uint64{0, 1} {
				fields := []any{uint64(0)}
				if branch == 1 {
					fields = nil
				}
				if proof := e.externalSaleEvidence(m, "wayup", m.UTxO(), branch, fields, fixture.Produced, ""); proof.Action != "" {
					t.Fatal("complete source acquired a sale without retained full settlement evidence", form, branch, proof)
				}
			}
		})
	}
}

func TestWayupOperatorRecognitionRejectsSettlementMutations(t *testing.T) {
	for _, scenario := range []string{"missing-marker", "wrong-marker", "wrong-source-ref", "wrong-source-hash", "wrong-payout-order", "underpaid-seller", "underpaid-royalty", "native-asset-first", "native-asset-remaining", "datum-on-remaining", "self-transfer", "stake-self-transfer", "cancel", "duplicate-output", "wrong-output-transaction", "unauthenticated-datum"} {
		t.Run(scenario, func(t *testing.T) {
			fixture := wayupOperatorWitnesses(t)
			m := fixture.Witnesses[0].Match
			out := fixture.Produced
			e := legacyJPGEngine()
			e.Venues = []Venue{{Venue: "wayup", Address: m.Address}}
			order, err := cardano.DecodeForeignOrder(m.UTxO(), "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := cardano.Datum(m.Spent.Redeemer)
			_, fields, _ := cardano.Constr(raw)
			offset := uint32(fields[0].(uint64))
			first, second, nft := -1, -1, -1
			for i, row := range out {
				if row.Index == offset {
					first = i
				}
				if row.Index == offset+1 {
					second = i
				}
				if row.UTxO().Quantity(order.Policy+order.Name).Sign() > 0 {
					nft = i
				}
			}
			if first < 0 || second < 0 || nft < 0 {
				t.Fatal("incomplete public vector")
			}
			switch scenario {
			case "missing-marker":
				out[first].Datum = nil
				out[first].DatumHash = ""
				out[first].DatumType = "none"
			case "wrong-marker":
				out[first].Datum, out[first].DatumHash = wayupIndexerDatum(t, make([]byte, 32))
			case "wrong-source-ref":
				m.Index++
			case "wrong-source-hash":
				m.Address, _ = cardano.FromKeys(strings.Repeat("99", 28), "", "mainnet")
			case "wrong-payout-order":
				out[first].Index, out[second].Index = out[second].Index, out[first].Index
			case "underpaid-seller":
				out[first].Value.Coins = json.Number(new(big.Int).Sub(order.Wayup.Payouts[0].Lovelace, big.NewInt(1)).String())
			case "underpaid-royalty":
				out[second].Value.Coins = json.Number(new(big.Int).Sub(order.Wayup.Payouts[1].Lovelace, big.NewInt(1)).String())
			case "native-asset-first":
				out[first].Value.Assets = map[string]json.Number{strings.Repeat("aa", 28) + ".01": "1"}
			case "native-asset-remaining":
				out[second].Value.Assets = map[string]json.Number{strings.Repeat("aa", 28) + ".01": "1"}
			case "datum-on-remaining":
				out[second].Datum, out[second].DatumHash = wayupIndexerDatum(t, []byte{1})
				out[second].DatumType = "inline"
			case "self-transfer":
				out[nft].Address = order.Seller
			case "stake-self-transfer":
				out[nft].Address, _ = cardano.FromKeys(strings.Repeat("99", 28), order.Owner, "mainnet")
			case "cancel":
				m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 122, Content: []any{}})
			case "duplicate-output":
				out = append(out, out[first])
			case "wrong-output-transaction":
				out[first].TxHash = strings.Repeat("ee", 32)
			case "unauthenticated-datum":
				m.DatumHash = strings.Repeat("ee", 32)
			}
			proof, err := e.spendEvidence(context.Background(), m, "wayup", out)
			if err != nil || proof.Action != "" {
				t.Fatal("unproven operator settlement became sale", scenario, proof, err)
			}
		})
	}
}
