package indexer

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func TestGenesisV2ObservedSettlementRequiresOriginalSourceAndCompleteOutputs(t *testing.T) {
	raw, err := os.ReadFile("../../../packages/tx/test-fixtures/genesis-v2-mainnet.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Transactions []struct {
			TxHash, DatumHash, DatumCBOR, RedeemerCBOR string
			Source                                     cardano.UTxO
			Outputs                                    []cardano.UTxO
		}
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, record := range fixture.Transactions {
		t.Run(record.TxHash, func(t *testing.T) {
			record.Source.Datum, record.Source.DatumHash, record.Source.DatumType = record.DatumCBOR, record.DatumHash, "hash"
			source := legacySettlementMatch(record.Source)
			source.Spent = &provider.MatchSpend{Point: provider.Point{Slot: 200, Hash: strings.Repeat("ee", 32)}, TxHash: record.TxHash, Redeemer: record.RedeemerCBOR}
			outputs := make([]provider.Match, len(record.Outputs))
			for index, output := range record.Outputs {
				output.Ref = cardano.Ref{TxHash: record.TxHash, Index: uint32(index)}
				outputs[index] = legacySettlementMatch(output)
			}
			e := legacyJPGEngine()
			e.Venues = []Venue{{Venue: "genesishouse", Address: source.Address}}
			proof, err := e.spendEvidence(context.Background(), source, "genesishouse", outputs)
			isBuy := record.TxHash == "afc9af28c511dd3ac4bd88d38c78797a841628a30cda640c49885607ea0dedff"
			if err != nil || isBuy && (proof.Action != "buy" || proof.PriceLovelace != "10000000" || proof.Unit != record.Source.Assets[0].Unit) || !isBuy && proof.Action != "" {
				t.Fatal("observed versioned settlement differs", proof, err)
			}
			if !isBuy {
				return
			}
			for _, scenario := range []string{"missing-redeemer", "changed-datum-hash", "missing-fee", "underpaid-seller", "duplicate-output", "another-transaction", "self-transfer"} {
				t.Run(scenario, func(t *testing.T) {
					changed := source
					spent := *source.Spent
					changed.Spent = &spent
					out := append([]provider.Match{}, outputs...)
					switch scenario {
					case "missing-redeemer":
						changed.Spent.Redeemer = ""
					case "changed-datum-hash":
						changed.DatumHash = strings.Repeat("00", 32)
					case "missing-fee":
						out = out[1:]
					case "underpaid-seller":
						out[2].Value.Coins = "8999999"
					case "duplicate-output":
						out = append(out, out[0])
					case "another-transaction":
						out[0].TxHash = strings.Repeat("ff", 32)
					case "self-transfer":
						out[1].Address = out[2].Address
					}
					proof, err := e.spendEvidence(context.Background(), changed, "genesishouse", out)
					if err != nil || proof.Action != "" {
						t.Fatal("incomplete historical evidence fabricated sale", proof, err)
					}
				})
			}
		})
	}
}
