package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/fxamacker/cbor/v2"
)

func foreignEvidenceAddress(key byte) any {
	return cbor.Tag{Number: 121, Content: []any{cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{key}, 28)}}, cbor.Tag{Number: 122, Content: []any{}}}}
}
func foreignEvidenceOutput(t *testing.T, m provider.Match, index uint32, address, ada string, assets map[string]json.Number, datum any) provider.Match {
	t.Helper()
	out := m
	out.TxHash = m.Spent.TxHash
	out.Index = index
	out.Address = address
	out.Value.Coins = json.Number(ada)
	out.Value.Assets = assets
	out.Spent = nil
	out.Datum = nil
	out.DatumHash = ""
	out.DatumType = ""
	if datum != nil {
		out.Datum = cborHex(t, datum)
		out.DatumType = "inline"
	}
	return out
}
func TestJPGV3ExactOrderedSettlementControlsHistoricalSales(t *testing.T) {
	for _, scenario := range []string{"buy", "wrong-tag", "payout-order", "underpaid-royalty", "withdraw", "nft-to-owner", "native-fee-script", "duplicate-output", "wrong-offset", "fee-hash-mismatch"} {
		t.Run(scenario, func(t *testing.T) {
			e := legacyJPGEngine()
			m := marketMatch(t, "41", 0, strings.Repeat("b", 64))
			m.Address = "addr1w8rjw3pawl0kelu4mj3c8x20fsczf5pl744s9mxz9v8n7eg0fcr8k"
			m.DatumType = "inline"
			m.Datum = cborHex(t, cbor.Tag{Number: 121, Content: []any{[]any{cbor.Tag{Number: 121, Content: []any{foreignEvidenceAddress(0x33), uint64(5_000_000)}}, cbor.Tag{Number: 121, Content: []any{foreignEvidenceAddress(0x11), uint64(95_000_000)}}}, bytes.Repeat([]byte{0x11}, 28)}})
			m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{uint64(0)}})
			seller, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
			royalty, _ := cardano.FromKeys(strings.Repeat("33", 28), "", "mainnet")
			buyer, _ := cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
			tag, err := cardano.JPGV3PaymentTag(m.UTxO().Ref)
			if err != nil {
				t.Fatal(err)
			}
			policy := strings.Repeat("a", 56)
			outputs := []provider.Match{foreignEvidenceOutput(t, m, 0, cardano.JPGMarketplaceAddress, "2040816", nil, tag), foreignEvidenceOutput(t, m, 1, royalty, "5000000", nil, nil), foreignEvidenceOutput(t, m, 2, seller, "95000000", nil, nil), foreignEvidenceOutput(t, m, 3, buyer, "2000000", map[string]json.Number{policy + ".41": "1"}, nil)}
			switch scenario {
			case "fee-hash-mismatch":
				outputs[0].DatumHash = strings.Repeat("0", 64)
			case "wrong-tag":
				outputs[0].Datum = cborHex(t, bytes.Repeat([]byte{0}, 32))
			case "payout-order":
				outputs[1].Index = 2
				outputs[2].Index = 1
			case "underpaid-royalty":
				outputs[1].Value.Coins = "4999999"
			case "withdraw":
				m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 122, Content: []any{}})
			case "nft-to-owner":
				outputs[3].Address = seller
			case "native-fee-script":
				m.Address = cardano.JPGMarketplaceAddress
			case "duplicate-output":
				outputs = append(outputs, outputs[0])
			case "wrong-offset":
				m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{uint64(1)}})
			}
			proof, err := e.spendEvidence(context.Background(), m, "jpg-v3", outputs)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "buy" {
				if proof.Action != "buy" || proof.Unit != policy+"41" {
					t.Fatal("lost exact c727 sale", proof)
				}
			} else if proof.Action != "" {
				t.Fatal("unproven c727 sale", scenario, proof)
			}
		})
	}
}
func TestJPGV2ExistingOfferNeedsExactTargetAndFullResidual(t *testing.T) {
	for _, scenario := range []string{"accept", "wrong-target", "underpaid-seller", "underpaid-royalty", "cancel", "offeror-only", "normalized-seller-residual"} {
		t.Run(scenario, func(t *testing.T) {
			m := marketMatch(t, "41", 0, strings.Repeat("b", 64))
			m.Address = "addr1wxgx3far7qygq0k6epa0zcvcvrevmn0ypsnfsue94nsn3tgdf3chh"
			m.Value.Coins = "100000000"
			m.Value.Assets = nil
			m.DatumType = "inline"
			policy := strings.Repeat("a", 56)
			p, _ := hex.DecodeString(policy)
			m.Datum = cborHex(t, cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x11}, 28), []any{cbor.Tag{Number: 121, Content: []any{foreignEvidenceAddress(0x11), map[cbor.ByteString]any{cbor.ByteString(p): cbor.Tag{Number: 121, Content: []any{uint64(0), map[cbor.ByteString]any{"A": uint64(1)}}}}}}, cbor.Tag{Number: 121, Content: []any{foreignEvidenceAddress(0x33), map[cbor.ByteString]any{"": cbor.Tag{Number: 121, Content: []any{uint64(0), map[cbor.ByteString]any{"": uint64(5_000_000)}}}}}}}}})
			m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 122, Content: []any{}})
			offeror, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
			royalty, _ := cardano.FromKeys(strings.Repeat("33", 28), "", "mainnet")
			seller, _ := cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
			outputs := []provider.Match{foreignEvidenceOutput(t, m, 0, offeror, "2000000", map[string]json.Number{policy + ".41": "1"}, nil), foreignEvidenceOutput(t, m, 1, royalty, "5000000", nil, nil), foreignEvidenceOutput(t, m, 2, seller, "95000000", nil, nil)}
			switch scenario {
			case "wrong-target":
				outputs[0].Value.Assets = map[string]json.Number{policy + ".42": "1"}
			case "underpaid-seller":
				outputs[2].Value.Coins = "94999999"
			case "underpaid-royalty":
				outputs[1].Value.Coins = "4999999"
			case "cancel":
				m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{}})
			case "offeror-only":
				outputs[2].Address = offeror
			case "normalized-seller-residual":
				// The parser admits positive residuals below a current minimum
				// output. A planner top-up must not become guessed sale proof.
				m.Value.Coins, outputs[2].Value.Coins = "6000000", "2000000"
			}
			order, err := cardano.DecodeForeignOrder(m.UTxO(), "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			proof := SpendEvidence{}
			if jpgV2Accept(m.Spent) {
				byIndex, valid := externalOutputMap(m, outputs)
				if valid {
					proof = jpgV2OfferSettlement(order, m.UTxO(), strings.Repeat("22", 28), nil, nil, byIndex, "mainnet")
				}
			}
			if scenario == "accept" {
				if proof.Action != "accept" || proof.Unit != policy+"41" {
					t.Fatal("lost exact swap acceptance", proof)
				}
			} else if proof.Action != "" {
				t.Fatal("unproven foreign offer acceptance", scenario, proof)
			}
		})
	}
}
