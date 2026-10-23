package indexer

import (
	"bytes"
	"math/big"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

func fliprNativeSettlementContext(t *testing.T, name string, quantity uint64, owner, royalty, extra string, royaltyRate uint64) (*Engine, cardano.UTxO, map[uint32]cardano.UTxO, *cardano.FliprNativeBuyPlan) {
	t.Helper()
	_, original, _, _ := fliprSettlementContext(t, "flipr-v2")
	key := func(hex string) []byte {
		value := make([]byte, 28)
		for i := range value {
			value[i] = map[string]byte{"11": 0x11, "22": 0x22, "55": 0x55, "fee": 0}[hex]
		}
		if hex == "fee" {
			value, _ = cardano.Bytes(cardano.FliprMarketplaceKey)
		}
		return value
	}
	assetName, err := cardano.Bytes(name)
	if name == "" {
		assetName, err = []byte{}, nil
	}
	if err != nil {
		t.Fatal(err)
	}
	fields := []any{key(owner), quantity, bytes.Repeat([]byte{0x33}, 28), []byte{0x44}, key(royalty), royaltyRate, bytes.Repeat([]byte{0xaa}, 28), assetName, key(extra), uint64(5)}
	source := original.UTxO()
	source.Lovelace = "7000000"
	source = legacySettlementRebind(t, source, cbor.Tag{Number: 121, Content: fields})
	buyer, _ := cardano.FromKeys(strings.Repeat("66", 28), strings.Repeat("77", 28), "mainnet")
	plan, err := cardano.PlanFliprNativePurchase(source, buyer, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	outputs := map[uint32]cardano.UTxO{}
	for i, payout := range plan.Payouts {
		coins := payout.Lovelace.String()
		if coins == "0" {
			coins = "2000000"
		}
		outputs[uint32(i)] = cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cc", 32), Index: uint32(i)}, Address: payout.Address, Lovelace: coins, Assets: append([]cardano.Asset(nil), payout.Assets...)}
	}
	return legacyJPGEngine(), source, outputs, plan
}

func TestFliprNativeOrderAndSettlementPreserveRawValue(t *testing.T) {
	for _, name := range []string{"", "bb"} {
		for _, alias := range []struct{ owner, royalty, extra string }{{"11", "22", "55"}, {"fee", "22", "55"}, {"11", "11", "55"}, {"11", "22", "11"}, {"11", "fee", "fee"}, {"fee", "fee", "fee"}} {
			t.Run(name+"/"+alias.owner+alias.royalty+alias.extra, func(t *testing.T) {
				e, source, outputs, plan := fliprNativeSettlementContext(t, name, 9007199254740993, alias.owner, alias.royalty, alias.extra, 100)
				document, _, err := cardano.DecodeMarket("flipr", source, "mainnet", nil)
				if err != nil || document["priceLovelace"] != "0" || !reflect.DeepEqual(document["priceAssets"], []cardano.Asset{{Unit: strings.Repeat("aa", 28) + name, Quantity: "9007199254740993"}}) {
					t.Fatal("native order projection lost precision or became ADA", document, err)
				}
				terms := document["marketTerms"].(store.Document)
				payouts := terms["payouts"].([]store.Document)
				want := []cardano.FliprNativePayout{}
				for _, payout := range plan.Payouts {
					if payout.Label != "NFT delivery" && payout.Label != "Source escrow returned to owner" {
						want = append(want, payout)
					}
				}
				if len(payouts) != len(want) || terms["escrowLovelace"] != "7000000" || terms["sellerLovelace"] != "0" {
					t.Fatal("native payout or ADA separation changed", terms)
				}
				for i, payout := range payouts {
					if payout["address"] != want[i].Address || payout["label"] != want[i].Label || payout["lovelace"] != "0" || !reflect.DeepEqual(payout["assets"], want[i].Assets) {
						t.Fatal("buyer-independent projection differs from native plan", payout, want[i])
					}
				}
				proof := e.fliprNativeAskSaleEvidence(source, 0, 0, outputs)
				if proof.Action != "buy" || proof.Unit != source.Assets[0].Unit || proof.PriceLovelace != "0" || !reflect.DeepEqual(proof.PriceAssets, document["priceAssets"]) {
					t.Fatal("native settlement did not prove its original exact unit/quantity", proof)
				}
				// Ogmios/provider history uses explicit none as well as omission.
				for index, output := range outputs {
					output.DatumType = "none"
					outputs[index] = output
				}
				if next := e.fliprNativeAskSaleEvidence(source, 0, 0, outputs); !reflect.DeepEqual(next, proof) {
					t.Fatal("explicit no-datum provider representation changed proof", next)
				}
				// Neither ADA minima/refunds nor excess token payment changes volume.
				for index, output := range outputs {
					output.Lovelace = "900000000"
					if len(output.Assets) > 0 && output.Assets[0].Unit == plan.PriceAssets[0].Unit {
						q, _ := new(big.Int).SetString(output.Assets[0].Quantity, 10)
						output.Assets = []cardano.Asset{{Unit: output.Assets[0].Unit, Quantity: q.Add(q, big.NewInt(100)).String()}}
					}
					outputs[index] = output
				}
				if next := e.fliprNativeAskSaleEvidence(source, 0, 0, outputs); !reflect.DeepEqual(next, proof) {
					t.Fatal("funding was counted as additional native/ADA consideration", next, proof)
				}
			})
		}
	}
}

func TestFliprNativeSettlementRejectsIncompleteValue(t *testing.T) {
	for _, scenario := range []string{"owner-underpaid", "fixed-underpaid", "extra-underpaid", "royalty-underpaid", "wrong-native-name", "missing-refund", "missing-nft", "duplicate-nft", "self-transfer", "wrong-network", "script-delivery", "inline-delivery", "hash-delivery", "reference-script", "negative-coins", "fractional-quantity", "duplicate-asset", "noncanonical-quantity", "wrong-source-nft", "extra-source-asset", "changed-datum", "cancel", "extra-redeemer-field"} {
		t.Run(scenario, func(t *testing.T) {
			e, source, outputs, plan := fliprNativeSettlementContext(t, "bb", 100000001, "11", "22", "55", 100)
			branch, fields := uint64(0), 0
			for index, output := range outputs {
				payment := len(output.Assets) == 1 && output.Assets[0].Unit == plan.PriceAssets[0].Unit
				label := plan.Payouts[index].Label
				if payment && (scenario == "owner-underpaid" && label == "Seller" || scenario == "fixed-underpaid" && index == 1 || scenario == "extra-underpaid" && index == 2 || scenario == "royalty-underpaid" && label == "Collection royalties") {
					q, _ := new(big.Int).SetString(output.Assets[0].Quantity, 10)
					output.Assets[0].Quantity = q.Sub(q, big.NewInt(1)).String()
				}
				if scenario == "missing-refund" && cardano.Enterprise(output.Address) == cardano.Enterprise(plan.Payouts[0].Address) {
					output.Lovelace = "1"
				}
				if scenario == "wrong-native-name" && payment {
					output.Assets[0].Unit = strings.Repeat("aa", 28) + "bc"
				}
				if label == "NFT delivery" {
					switch scenario {
					case "missing-nft":
						output.Assets = nil
					case "self-transfer":
						output.Address = plan.Payouts[0].Address
					case "wrong-network":
						output.Address, _ = cardano.FromKeys(strings.Repeat("66", 28), "", "preprod")
					case "script-delivery":
						output.Address = source.Address
					case "inline-delivery":
						output.DatumType, output.Datum = "inline", cbor.Tag{Number: 121, Content: []any{}}
					case "hash-delivery":
						output.DatumType, output.DatumHash = "hash", strings.Repeat("ab", 32)
					case "reference-script":
						output.ReferenceScript = &cardano.Script{Language: "PlutusV1", CBOR: "00"}
					case "negative-coins":
						output.Lovelace = "-1"
					case "fractional-quantity":
						output.Assets[0].Quantity = "1.0"
					case "duplicate-asset":
						output.Assets = append(output.Assets, output.Assets[0])
					case "noncanonical-quantity":
						output.Assets[0].Quantity = "01"
					}
				}
				outputs[index] = output
			}
			switch scenario {
			case "duplicate-nft":
				duplicate := outputs[uint32(len(plan.Payouts)-1)]
				duplicate.Ref.Index = 99
				outputs[99] = duplicate
			case "wrong-source-nft":
				source.Assets = []cardano.Asset{{Unit: strings.Repeat("34", 28) + "44", Quantity: "1"}}
			case "extra-source-asset":
				source.Assets = append(source.Assets, cardano.Asset{Unit: strings.Repeat("aa", 28), Quantity: "1"})
			case "changed-datum":
				source.DatumHash = strings.Repeat("00", 32)
			case "cancel":
				branch = 1
			case "extra-redeemer-field":
				fields = 1
			}
			if proof := e.fliprNativeAskSaleEvidence(source, branch, fields, outputs); proof.Action != "" {
				t.Fatal("incomplete native settlement fabricated sale", proof)
			}
		})
	}
}

func TestFliprNativeZeroSellerAndNativeSaleEvent(t *testing.T) {
	e, source, outputs, plan := fliprNativeSettlementContext(t, "", 1000, "11", "22", "55", 980)
	if plan.SellerQuantity.Sign() != 0 {
		t.Fatal("zero-seller boundary fixture changed")
	}
	listing, _, err := cardano.DecodeMarket("flipr", source, "mainnet", nil)
	if err != nil {
		t.Fatal(err)
	}
	proof := e.fliprNativeAskSaleEvidence(source, 0, 0, outputs)
	if proof.Action != "buy" || proof.PriceLovelace != "0" {
		t.Fatal("complete zero-seller native sale lost", proof)
	}
	produced := []TxOutput{}
	for _, output := range outputs {
		units := []string{}
		for _, asset := range output.Assets {
			units = append(units, asset.Unit)
		}
		produced = append(produced, TxOutput{Address: output.Address, Lovelace: coins(output), Units: units})
	}
	events := EventsFromSpend(strings.Repeat("cc", 32), time.Unix(10, 0), []store.Document{listing}, nil, nil, nil, produced, nil, map[string]SpendEvidence{store.String(listing, "id"): proof})
	if len(events) != 1 || events[0]["kind"] != "sale" || events[0]["amountLovelace"] != "0" || !reflect.DeepEqual(events[0]["amountAssets"], proof.PriceAssets) {
		t.Fatal("native sale event lost raw value or became ADA", events)
	}
}

func TestFliprNativeOrderRejectsUnauthenticatedProjection(t *testing.T) {
	_, source, _, _ := fliprNativeSettlementContext(t, "bb", 1000, "11", "22", "55", 100)
	for _, scenario := range []string{"wrong-hash", "wrong-network", "wrong-script", "missing-datum", "inline", "reference-script", "wrong-ref-hash", "invalid-ref-index"} {
		t.Run(scenario, func(t *testing.T) {
			changed, network := source, "mainnet"
			switch scenario {
			case "wrong-hash":
				changed.DatumHash = strings.Repeat("00", 32)
			case "wrong-network":
				network = "preprod"
			case "wrong-script":
				changed.Address, _ = cardano.FromKeys(strings.Repeat("66", 28), "", "mainnet")
			case "missing-datum":
				changed.Datum = nil
			case "inline":
				changed.DatumType = "inline"
			case "reference-script":
				changed.ReferenceScript = &cardano.Script{Language: "PlutusV1", CBOR: "00"}
			case "wrong-ref-hash":
				changed.TxHash = "invalid"
			case "invalid-ref-index":
				changed.Index = 65536
			}
			if _, _, err := cardano.DecodeMarket("flipr", changed, network, nil); err == nil {
				t.Fatal("untrusted raw native terms projected", scenario)
			}
		})
	}
}
