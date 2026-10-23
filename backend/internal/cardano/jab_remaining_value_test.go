package cardano

import (
	"math/big"
	"reflect"
	"strings"
	"testing"
)

func TestJabRemainingPointerPayoutAddressAndWithdrawalRoundTrip(t *testing.T) {
	for _, p := range []*JabPointer{{0, 0, 0}, {1, 2, 3}, {0xffffffff, 0xffff, 0xffff}} {
		for _, kind := range []string{"key", "script"} {
			a := JabAddress{Payment: JabCredential{Kind: kind, Hash: strings.Repeat("11", 28)}, Pointer: p}
			raw, err := JabAddressBech32(a, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := JabAddressFromBech32(raw)
			if err != nil || !reflect.DeepEqual(a, parsed) {
				t.Fatal("pointer changed", raw, parsed, err)
			}
			datum, err := JabAddressData(a)
			if err != nil {
				t.Fatal(err)
			}
			decoded, ok := jabParseAddress(datum, false)
			if !ok || !reflect.DeepEqual(a, decoded) {
				t.Fatal("typed pointer changed", decoded)
			}
			if kind == "key" {
				w := JabWithdrawal{Kind: "address", Address: &a}
				data, err := JabWithdrawalData(w)
				if err != nil {
					t.Fatal(err)
				}
				back, ok := jabParseWithdrawal(data)
				if !ok || !reflect.DeepEqual(w, back) {
					t.Fatal("withdrawal pointer changed")
				}
			}
		}
	}
	a := JabAddress{Payment: JabCredential{Kind: "key", Hash: strings.Repeat("11", 28)}, Pointer: &JabPointer{0x100000000, 0, 0}}
	if _, err := JabAddressData(a); err == nil {
		t.Fatal("oversized pointer admitted for trade")
	}
	if _, ok := jabParsePointer(jabConstr(1, uint64(1), int64(-1), uint64(3))); ok {
		t.Fatal("negative pointer admitted")
	}
}
func TestJabRemainingNamedNFTIncidentalRawEscrow(t *testing.T) {
	seller := jabLegacyTestAddress(t, strings.Repeat("11", 28), strings.Repeat("22", 28))
	u := jabLegacyTestSource(t, jabLegacyTestDatum(t, 100000000, nil, seller, ""))
	q := new(big.Int).SetUint64(^uint64(0)).String()
	u.Assets = append(u.Assets, Asset{Unit: strings.Repeat("aa", 28), Quantity: q})
	p, err := PlanJabLegacyPurchase(u, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	if p.Price.String() != "100000000" || len(p.IncidentalAssets) != 1 || p.IncidentalAssets[0].Quantity != q || p.SellerPayoutLovelace.String() != "100000000" {
		t.Fatal("incidental asset changed economics", p)
	}
	m, err := JabLegacySourceManifest(u, p)
	if err != nil || len(m.Offered) != 1 || len(m.Source.Value.Assets) != 2 || m.RefundAddress != seller || len(m.Obligations) != 2 || m.Obligations[0].Exact.Lovelace != "98000000" {
		t.Fatal("source/refund/economic manifest changed", m, err)
	}
	order, err := ParseJabLegacyOrder(u, "mainnet")
	if err != nil || order.RecoveryOnly || order.Policy+order.Name != u.Assets[0].Unit || order.LegacyNamedValue == nil {
		t.Fatal("named ask not admitted", order, err)
	}
	listing, offer, err := DecodeMarket("jamonbread", u, "mainnet", nil)
	if err != nil || offer != nil || listing["priceLovelace"] != "100000000" || listing["id"] != "jamonbread:"+u.Ref.String() {
		t.Fatal("public identity changed", listing, err)
	}
	u.Assets[0].Quantity = "2"
	if _, err = PlanJabLegacyPurchase(u, "mainnet"); err == nil {
		t.Fatal("datum NFT quantity widened")
	}
}
