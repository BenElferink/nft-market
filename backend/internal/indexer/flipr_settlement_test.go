package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/fxamacker/cbor/v2"
)

func fliprSettlementContext(t *testing.T, profile string) (*Engine, provider.Match, []provider.Match, *cardano.FliprBuyPlan) {
	t.Helper()
	w := legacySettlementOriginal(t, profile)
	fields := []any{bytes.Repeat([]byte{0x11}, 28), uint64(100_000_001), bytes.Repeat([]byte{0x33}, 28), []byte{0x44}, bytes.Repeat([]byte{0x22}, 28), uint64(100)}
	if profile == "flipr-v2" {
		fields = append(fields, []byte{}, []byte{}, bytes.Repeat([]byte{0x55}, 28), uint64(5))
	}
	source := w.Source
	source.Assets = []cardano.Asset{{Unit: strings.Repeat("33", 28) + "44", Quantity: "1"}}
	source = legacySettlementRebind(t, source, cbor.Tag{Number: 121, Content: fields})
	plan, err := cardano.PlanFliprPurchase(source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	m := legacySettlementMatch(source)
	m.Spent = &provider.MatchSpend{Point: provider.Point{Slot: 200, Hash: strings.Repeat("ee", 32)}, TxHash: strings.Repeat("cc", 32), Redeemer: cborHex(t, cbor.Tag{Number: 121, Content: []any{}})}
	outputs := []provider.Match{}
	for _, p := range plan.Payouts {
		outputs = append(outputs, legacySettlementMatch(cardano.UTxO{Ref: cardano.Ref{TxHash: m.Spent.TxHash, Index: uint32(len(outputs))}, Address: p.Address, Lovelace: p.Lovelace.String()}))
	}
	buyer, _ := cardano.FromKeys(strings.Repeat("66", 28), "", "mainnet")
	outputs = append(outputs, legacySettlementMatch(cardano.UTxO{Ref: cardano.Ref{TxHash: m.Spent.TxHash, Index: uint32(len(outputs))}, Address: buyer, Lovelace: "2000000", Assets: source.Assets}))
	e := legacyJPGEngine()
	e.Venues = []Venue{{Venue: "flipr", Address: source.Address}}
	return e, m, outputs, plan
}

func TestFliprSettlementProvesAllRecipientsAndNominalPrice(t *testing.T) {
	for _, profile := range []string{"flipr-v1", "flipr-v2"} {
		t.Run(profile, func(t *testing.T) {
			e, m, outputs, plan := fliprSettlementContext(t, profile)
			proof, err := e.spendEvidence(context.Background(), m, "flipr", outputs)
			if err != nil || proof.Action != "buy" || proof.Unit != m.UTxO().Assets[0].Unit || proof.PriceLovelace != "100000001" {
				t.Fatal("complete Flipr settlement not proven", proof, err)
			}
			// Source escrow and arbitrary seller overpayment do not change price.
			for i := range outputs {
				if cardano.Enterprise(outputs[i].Address) == cardano.Enterprise(plan.Payouts[0].Address) {
					outputs[i].Value.Coins = "900000000"
				}
			}
			proof, err = e.spendEvidence(context.Background(), m, "flipr", outputs)
			if err != nil || proof.PriceLovelace != "100000001" {
				t.Fatal("funding changed nominal sale value", proof, err)
			}
		})
	}
}

func TestFliprSettlementRejectsUnderpaymentAndAmbiguousDelivery(t *testing.T) {
	for _, profile := range []string{"flipr-v1", "flipr-v2"} {
		for _, scenario := range []string{"underpaid-fee", "underpaid-royalty", "underpaid-owner", "extra-recipient", "missing-nft", "self-transfer", "ambiguous-nft", "duplicate-output", "wrong-source-nft", "changed-datum", "cancel", "another-transaction", "wrong-network"} {
			if profile == "flipr-v1" && scenario == "extra-recipient" {
				continue
			}
			t.Run(profile+"/"+scenario, func(t *testing.T) {
				e, m, outputs, plan := fliprSettlementContext(t, profile)
				owner := cardano.Enterprise(plan.Payouts[0].Address)
				for i := range outputs {
					out := outputs[i].UTxO()
					address := cardano.Enterprise(out.Address)
					switch scenario {
					case "underpaid-fee":
						if address != owner && address == cardano.Enterprise(plan.Payouts[1].Address) {
							outputs[i].Value.Coins = json.Number(new(big.Int).Sub(out.Quantity("lovelace"), big.NewInt(1)).String())
						}
					case "underpaid-royalty":
						royalty, _ := cardano.FromKeys(plan.Datum.Flipr.RoyaltyKey, "", "mainnet")
						if address == royalty {
							outputs[i].Value.Coins = json.Number(new(big.Int).Sub(out.Quantity("lovelace"), big.NewInt(1)).String())
						}
					case "underpaid-owner":
						if address == owner {
							outputs[i].Value.Coins = "0"
						}
					case "extra-recipient":
						extra, _ := cardano.FromKeys(plan.ExtraFeeKey, "", "mainnet")
						if address == extra {
							outputs[i].Address = plan.Payouts[1].Address
						}
					case "missing-nft":
						if len(out.Assets) > 0 {
							outputs[i].Value.Assets = map[string]json.Number{}
						}
					case "self-transfer":
						if len(out.Assets) > 0 {
							outputs[i].Address = plan.Payouts[0].Address
						}
					case "wrong-network":
						if len(out.Assets) > 0 {
							outputs[i].Address, _ = cardano.FromKeys(strings.Repeat("66", 28), "", "preprod")
						}
					}
				}
				switch scenario {
				case "underpaid-owner":
					outputs[0].Value.Coins = json.Number(new(big.Int).Sub(plan.SellerLovelace, big.NewInt(1)).String())
				case "ambiguous-nft":
					duplicate := outputs[len(outputs)-1]
					duplicate.Index = 99
					outputs = append(outputs, duplicate)
				case "duplicate-output":
					outputs = append(outputs, outputs[0])
				case "wrong-source-nft":
					m.Value.Assets = map[string]json.Number{strings.Repeat("33", 28) + "45": "1"}
				case "changed-datum":
					m.DatumHash = strings.Repeat("00", 32)
				case "cancel":
					m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 122, Content: []any{}})
				case "another-transaction":
					outputs[0].TxHash = strings.Repeat("ff", 32)
				}
				proof, err := e.spendEvidence(context.Background(), m, "flipr", outputs)
				if err != nil || proof.Action != "" {
					t.Fatal("unsafe Flipr evidence fabricated sale", proof, err)
				}
			})
		}
	}
}

func TestFliprOriginalMainnetBuyRetainsRawDatumAndConfirmedDelivery(t *testing.T) {
	raw, err := os.ReadFile("../../../packages/tx/test-fixtures/flipr-mainnet-witnesses.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Transactions []struct {
			Profile, TxHash, DatumHash, DatumCBOR, RedeemerCBOR string
			Slot                                                int64
			ValidContract                                       bool
			Source                                              cardano.UTxO
			Outputs                                             []cardano.UTxO
		}
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	for _, w := range f.Transactions {
		if !w.ValidContract {
			t.Fatal("fixture lacks confirmed contract execution")
		}
		w.Source.Datum, w.Source.DatumHash, w.Source.DatumType = w.DatumCBOR, w.DatumHash, "hash"
		m := legacySettlementMatch(w.Source)
		m.Spent = &provider.MatchSpend{Point: provider.Point{Slot: w.Slot, Hash: strings.Repeat("ee", 32)}, TxHash: w.TxHash, Redeemer: w.RedeemerCBOR}
		outputs := make([]provider.Match, len(w.Outputs))
		for i, out := range w.Outputs {
			outputs[i] = legacySettlementMatch(out)
		}
		e := legacyJPGEngine()
		e.Venues = []Venue{{Venue: "flipr", Address: m.Address}}
		proof, err := e.spendEvidence(context.Background(), m, "flipr", outputs)
		if err != nil || proof.Action != "buy" || proof.PriceLovelace != "10000000" {
			t.Fatal("original confirmed Flipr buy lost", proof, err)
		}
	}
}
