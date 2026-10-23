package cardano

import (
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func jpgValueOfferFixture(t *testing.T, wildcard bool) UTxO {
	t.Helper()
	value := func(policy, name string, quantity, wild uint64, ada uint64) any {
		m := map[any]any{cbor.ByteString(policy): marketC(0, wild, map[any]any{cbor.ByteString(name): quantity})}
		if ada > 0 {
			m[cbor.ByteString("")] = marketC(0, uint64(0), map[any]any{cbor.ByteString(""): ada})
		}
		return m
	}
	w := uint64(0)
	if wildcard {
		w = 3
	}
	raw, err := PlutusDataCBOR(marketC(0, legacyPurchaseHex(t, strings.Repeat("11", 28)), []any{
		marketC(0, marketAddr(0x11, false, false), value(strings.Repeat("\xaa", 28), "", ^uint64(0), w, 7000000)),
		marketC(0, marketAddr(0x22, false, true), value(strings.Repeat("\xbb", 28), "a", 17, 0, 1000000)),
	}))
	if err != nil {
		t.Fatal(err)
	}
	sum := blake2b.Sum256(raw)
	return UTxO{Ref: Ref{TxHash: strings.Repeat("88", 32), Index: 1}, Address: marketScriptAddress(t, JPGV2ScriptHash), Lovelace: "100000000", Assets: []Asset{}, DatumType: "hash", Datum: hex.EncodeToString(raw), DatumHash: hex.EncodeToString(sum[:])}
}

func TestJPGValueOfferExactAndWildcardProgram(t *testing.T) {
	evaluate := recoveryV2ProgramEvaluator(t, "jpg-v2-swap")
	for _, wild := range []bool{false, true} {
		t.Run(map[bool]string{false: "exact", true: "exact-plus-wildcard"}[wild], func(t *testing.T) {
			u := jpgValueOfferFixture(t, wild)
			o, err := ParseJPGValueOffer(u, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			if len(o.Manifest.Offered) != 0 || o.Price.String() != "100000000" || o.Seller.String() != "92000000" || o.Kind != "asset" || o.Policy != strings.Repeat("aa", 28) || o.Name != "" {
				t.Fatal("lost ordered raw offer identity or economic residual", o)
			}
			taker, _ := FromKeys(strings.Repeat("77", 28), strings.Repeat("66", 28), "mainnet")
			selections := []MarketOrderPaymentSelection{}
			if wild {
				selections = append(selections, MarketOrderPaymentSelection{PayoutIndex: 0, PolicyID: strings.Repeat("aa", 28), Assets: []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "3"}}})
			}
			_, m, payments, err := PlanJPGValueOffer(u, "mainnet", "accept-offer", taker, selections)
			if err != nil {
				t.Fatal(err)
			}
			if len(m.SourceAllocations) != 3 || m.SourceAllocations[2].Value.Lovelace != "92000000" {
				t.Fatal("source ADA was not partitioned", m)
			}
			outputs := []UTxO{}
			for _, payment := range payments {
				chunks, err := SplitMarketOrderPayment(payment)
				if err != nil {
					t.Fatal(err)
				}
				for _, chunk := range chunks {
					coins := mustJPGValueOfferAmount(chunk.Value.Lovelace)
					if coins.Cmp(big.NewInt(2000000)) < 0 {
						coins.SetInt64(2000000)
					}
					outputs = append(outputs, UTxO{Address: chunk.Address, Lovelace: coins.String(), Assets: chunk.Value.Assets})
				}
			}
			outputs = append(outputs, UTxO{Address: taker, Lovelace: o.Seller.String()})
			if err = evaluate(u, marketC(1), outputs, strings.Repeat("77", 28)); err != nil {
				t.Fatal("pinned Accept rejected complete exact/wildcard Value", err)
			}
			bad := append([]UTxO(nil), outputs...)
			bad[0].Assets = append([]Asset(nil), bad[0].Assets...)
			q, _ := new(big.Int).SetString(bad[0].Assets[0].Quantity, 10)
			bad[0].Assets[0].Quantity = q.Sub(q, big.NewInt(1)).String()
			if err = evaluate(u, marketC(1), bad, strings.Repeat("77", 28)); err == nil {
				t.Fatal("pinned program accepted requested-asset underpayment")
			}
			owner := o.Manifest.RefundAddress
			_, cancel, _, err := PlanJPGValueOffer(u, "mainnet", "cancel-offer", owner, nil)
			if err != nil || len(cancel.SourceAllocations) != 1 || cancel.SourceAllocations[0].Value.Lovelace != u.Lovelace {
				t.Fatal("owner refund lost original ADA", cancel, err)
			}
			if err = evaluate(u, marketC(0), []UTxO{{Address: owner, Lovelace: u.Lovelace}}, o.Manifest.MakerAuthority); err != nil {
				t.Fatal("pinned Cancel rejected owner", err)
			}
			if _, _, _, err = PlanJPGValueOffer(u, "mainnet", "cancel-offer", taker, nil); err == nil {
				t.Fatal("wrong actor gained cancel authority")
			}
		})
	}
}

func TestJPGValueOfferRejectsIncompleteSourceAndSelections(t *testing.T) {
	for _, name := range []string{"datum", "native-source", "overflow", "underfunded", "refscript", "network"} {
		t.Run(name, func(t *testing.T) {
			u := jpgValueOfferFixture(t, true)
			network := "mainnet"
			switch name {
			case "datum":
				u.DatumHash = strings.Repeat("00", 32)
			case "native-source":
				u.Assets = []Asset{{Unit: strings.Repeat("cc", 28), Quantity: "1"}}
			case "overflow":
				u.Lovelace = "18446744073709551616"
			case "underfunded":
				u.Lovelace = "8000000"
			case "refscript":
				u.ReferenceScript = &Script{Language: "PlutusV2", CBOR: "00"}
			case "network":
				network = "preprod"
			}
			if _, err := ParseJPGValueOffer(u, network); err == nil {
				t.Fatal("invalid source admitted")
			}
		})
	}
	u := jpgValueOfferFixture(t, true)
	actor, _ := FromKeys(strings.Repeat("77", 28), "", "mainnet")
	if _, _, _, err := PlanJPGValueOffer(u, "mainnet", "accept-offer", actor, nil); err == nil {
		t.Fatal("wildcard silently selected an asset")
	}
}
