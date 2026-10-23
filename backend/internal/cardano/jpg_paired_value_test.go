package cardano

import (
	"encoding/hex"
	"encoding/json"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
	"math/big"
	"strings"
	"testing"
)

func jpgPairedAskFixture(t *testing.T) UTxO {
	t.Helper()
	raw, err := PlutusDataCBOR(marketC(0, legacyPurchaseHex(t, strings.Repeat("77", 28)), []any{marketC(0, marketAddr(0x77, false, false), map[any]any{cbor.ByteString(strings.Repeat("\xdd", 28)): marketC(0, uint64(0), map[any]any{cbor.ByteString(""): uint64(999)})})}))
	if err != nil {
		t.Fatal(err)
	}
	hash := blake2b.Sum256(raw)
	return UTxO{Ref: Ref{TxHash: strings.Repeat("99", 32)}, Address: marketScriptAddress(t, JPGV2ScriptHash), Lovelace: "4000000", Assets: []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "7"}, {Unit: strings.Repeat("bb", 28) + "61", Quantity: "5"}, {Unit: strings.Repeat("dd", 28), Quantity: "17"}}, DatumType: "hash", Datum: hex.EncodeToString(raw), DatumHash: hex.EncodeToString(hash[:])}
}
func TestJPGPairedValuePartitionsSourceAndSupplementation(t *testing.T) {
	for _, wild := range []bool{false, true} {
		ask, offer := jpgPairedAskFixture(t), jpgValueOfferFixture(t, wild)
		wallet, _ := FromKeys(strings.Repeat("77", 28), strings.Repeat("66", 28), "mainnet")
		selections := []MarketOrderPaymentSelection{}
		if wild {
			selections = append(selections, MarketOrderPaymentSelection{PayoutIndex: 0, PolicyID: strings.Repeat("aa", 28), Assets: []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "3"}}})
		}
		p, err := PlanJPGPairedValue(ask, offer, "mainnet", wallet, selections)
		if err != nil {
			t.Fatal(err)
		}
		expected := new(big.Int).Sub(new(big.Int).SetUint64(^uint64(0)), big.NewInt(7))
		if wild {
			expected.Add(expected, big.NewInt(3))
		}
		if len(p.AskManifest.WalletFunding) != 1 || p.WalletAssets[0].Quantity != expected.String() || p.WalletAssets[1].Quantity != "12" || len(p.RefundAssets) != 1 || p.RefundAssets[0].Quantity != "17" || p.AskManifest.SourceAllocations[len(p.AskManifest.SourceAllocations)-1].Value.Lovelace != ask.Lovelace {
			t.Fatal("source or native deficit changed", p)
		}
		spent := new(big.Int)
		for _, row := range p.AskManifest.SourceAllocations {
			if row.Role == MarketOrderTaker {
				for _, a := range row.Value.Assets {
					if a.Unit == strings.Repeat("aa", 28) {
						spent.Add(spent, mustJPGValueOfferAmount(a.Quantity))
					}
				}
			}
		}
		if spent.String() != "7" {
			t.Fatal("source reused", spent)
		}
		wire, err := json.Marshal(p.AskManifest)
		if err != nil {
			t.Fatal(err)
		}
		var decoded MarketOrderManifest
		if err = json.Unmarshal(wire, &decoded); err != nil {
			t.Fatal(err)
		}
		if err = ValidateMarketOrderManifest(decoded); err != nil {
			t.Fatal(err)
		}
		stranger, _ := FromKeys(strings.Repeat("55", 28), "", "mainnet")
		if _, err = PlanJPGPairedValue(ask, offer, "mainnet", stranger, selections); err == nil {
			t.Fatal("stranger waived source obligations")
		}
		ask.Assets[0].Quantity = "18446744073709551616"
		if _, err = PlanJPGPairedValue(ask, offer, "mainnet", wallet, selections); err == nil {
			t.Fatal("logical funding widened physical source")
		}
	}
}
func TestJPGPairedValueLogicalFundingExceedsOnePhysicalInput(t *testing.T) {
	ask, offer := jpgPairedAskFixture(t), jpgValueOfferFixture(t, false)
	raw, _ := AuthenticatedDatum(offer)
	_, f, _ := Constr(raw)
	rows := f[1].([]any)
	_, payout, _ := Constr(rows[0])
	values, _ := dataMap(payout[1])
	for policy, value := range values {
		b, _ := bytesKey(policy)
		if len(b) > 0 {
			_, fields, _ := Constr(value)
			tokens, _ := dataMap(fields[1])
			for name := range tokens {
				tokens[name] = new(big.Int).Mul(new(big.Int).SetUint64(^uint64(0)), big.NewInt(2))
			}
		}
	}
	wire, err := PlutusDataCBOR(raw)
	if err != nil {
		t.Fatal(err)
	}
	sum := blake2b.Sum256(wire)
	offer.Datum, offer.DatumHash = hex.EncodeToString(wire), hex.EncodeToString(sum[:])
	actor, _ := FromKeys(strings.Repeat("77", 28), "", "mainnet")
	plan, err := PlanJPGPairedValue(ask, offer, "mainnet", actor, nil)
	if err != nil {
		t.Fatal(err)
	}
	q := mustJPGValueOfferAmount(plan.WalletAssets[0].Quantity)
	if q.IsUint64() || q.Cmp(marketOrderMaxAggregate) > 0 {
		t.Fatal("logical multi-input deficit lost", q)
	}
	withoutFunding := plan.AskManifest
	withoutFunding.WalletFunding = nil
	if ValidateMarketOrderManifest(withoutFunding) == nil {
		t.Fatal("oversized raw Offered admitted without explicit logical funding")
	}
	mutated := plan.AskManifest
	mutated.SourceAllocations = append([]MarketOrderSourceAllocation{}, mutated.SourceAllocations...)
	mutated.SourceAllocations[0].Value.Assets = append([]Asset{}, mutated.SourceAllocations[0].Value.Assets...)
	mutated.SourceAllocations[0].Value.Assets[0].Quantity = "18446744073709551616"
	if ValidateMarketOrderManifest(mutated) == nil {
		t.Fatal("logical funding widened source allocations")
	}
}

func TestJPGPairedValueReadModelPreservesStrictOrderIdentity(t *testing.T) {
	adaAsk := foreignFixture(t, "v2")
	nativeAsk := jpgValueAskFixture(t, false)
	offer := foreignFixture(t, "v2")
	offer.Assets = nil
	offer.Lovelace = "100000000"
	raw, err := PlutusDataCBOR(marketC(0, legacyPurchaseHex(t, strings.Repeat("11", 28)), []any{marketC(0, marketAddr(0x11, false, false), map[any]any{cbor.ByteString(strings.Repeat("\xbb", 28)): marketC(0, uint64(0), map[any]any{cbor.ByteString("A"): uint64(1)})}), marketC(0, marketAddr(0x22, false, true), map[any]any{cbor.ByteString(""): marketC(0, uint64(0), map[any]any{cbor.ByteString(""): uint64(5000000)})})}))
	if err != nil {
		t.Fatal(err)
	}
	offer.Datum, offer.DatumType, offer.DatumHash = hex.EncodeToString(raw), "inline", ""
	for _, source := range []UTxO{adaAsk, nativeAsk, offer} {
		old, err := DecodeForeignOrder(source, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		if old.JPGValueOffer != nil || old.JPGGeneralValue != nil {
			t.Fatal("fixture must exercise earlier strict decoder")
		}
		listing, bid, err := DecodeMarket("jpg-v2", source, "mainnet", nil)
		if err != nil {
			t.Fatal(err)
		}
		id, err := CanonicalMarketOrderID("jpg-v2-swap", source.Ref)
		if err != nil {
			t.Fatal(err)
		}
		if old.Kind == "ask" {
			m, ok := listing["marketOrder"].(MarketOrderManifest)
			if !ok || m.OrderID != id || m.MakerAuthority != old.Owner || m.Source.Value.Lovelace != source.Lovelace || len(m.Offered) != len(source.Assets) || listing["id"] != "jpg-v2:"+source.Ref.String() || listing["priceLovelace"] != old.Price.String() || listing["seller"] != old.Seller {
				t.Fatal("strict ask identity or complete source lost", listing)
			}
			if old.JPGValueAsk != nil && old.JPGValueAsk.NativePrice != nil && listing["nativePrice"] == nil {
				t.Fatal("native scalar price disappeared")
			}
		} else {
			m, ok := bid["marketOrder"].(MarketOrderManifest)
			if !ok || m.OrderID != id || len(m.Offered) != 0 || bid["id"] != "jpg-v2-offer:"+source.Ref.String() || bid["kind"] != old.Kind || bid["offeror"] != old.Seller || bid["amountLovelace"] != source.Lovelace || bid["policyId"] != old.Policy || bid["assetName"] != old.Name {
				t.Fatal("strict offer identity or gross escrow changed", bid)
			}
		}
	}
}
