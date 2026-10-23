package cardano

import (
	"strings"
	"testing"
)

func jpgBatchManifest(t *testing.T, index uint32) MarketOrderManifest {
	t.Helper()
	owner, err := FromKeys(strings.Repeat("22", 28), "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	source := UTxO{Ref: Ref{TxHash: strings.Repeat("88", 32), Index: index}, Address: "addr1wxgx3far7qygq0k6epa0zcvcvrevmn0ypsnfsue94nsn3tgdf3chh", Lovelace: "2000000", Assets: []Asset{{Unit: strings.Repeat("33", 28), Quantity: "18446744073709551615"}}, DatumType: "inline", Datum: "d87980"}
	m, err := NewMarketOrderManifest(source, MarketOrderManifest{Network: "mainnet", Profile: "jpg-v2-swap", MakerAuthority: strings.Repeat("22", 28), RefundAddress: owner, Offered: append([]Asset{}, source.Assets...), Obligations: []MarketOrderObligation{{PayoutIndex: 0, Address: owner, Exact: MarketOrderValue{Lovelace: "0", Assets: []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "1"}}}, Wildcards: []MarketOrderWildcard{{PolicyID: strings.Repeat("aa", 28), Quantity: "7"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestJPGGeneralBatchPaymentSelections(t *testing.T) {
	a, b := jpgBatchManifest(t, 0), jpgBatchManifest(t, 1)
	policy := strings.Repeat("aa", 28)
	selected := []MarketOrderPaymentSelection{{PayoutIndex: 0, PolicyID: policy, Assets: []Asset{{Unit: policy, Quantity: "7"}}}, {PayoutIndex: 1, PolicyID: policy, Assets: []Asset{{Unit: policy, Quantity: "7"}}}}
	rows, err := JPGGeneralBatchPaymentSelections([]MarketOrderManifest{a, b}, selected)
	if err != nil || len(rows) != 2 || rows[0][0].PayoutIndex != 0 || rows[1][0].PayoutIndex != 0 {
		t.Fatalf("source-local payments: %v %#v", err, rows)
	}
	payments, err := ResolveMarketOrderPayments(b, rows[1])
	if err != nil || payments[0].Value.Assets[0].Quantity != "8" {
		t.Fatalf("exact+wildcard is additive: %v %#v", err, payments)
	}
	rows[1][0].Assets[0].Quantity = "1"
	if selected[1].Assets[0].Quantity != "7" || a.Source.Value.Assets[0].Quantity != "18446744073709551615" {
		t.Fatal("batch selection aliases its input or source")
	}
	for name, mutate := range map[string]func() ([]MarketOrderManifest, []MarketOrderPaymentSelection){
		"missing-second": func() ([]MarketOrderManifest, []MarketOrderPaymentSelection) {
			return []MarketOrderManifest{a, b}, selected[:1]
		},
		"duplicate-first": func() ([]MarketOrderManifest, []MarketOrderPaymentSelection) {
			return []MarketOrderManifest{a, b}, []MarketOrderPaymentSelection{selected[0], selected[0]}
		},
		"unknown-index": func() ([]MarketOrderManifest, []MarketOrderPaymentSelection) {
			x := selected[1]
			x.PayoutIndex = 2
			return []MarketOrderManifest{a, b}, []MarketOrderPaymentSelection{selected[0], x}
		},
		"repeated-source": func() ([]MarketOrderManifest, []MarketOrderPaymentSelection) {
			return []MarketOrderManifest{a, a}, selected
		},
		"three-sources": func() ([]MarketOrderManifest, []MarketOrderPaymentSelection) {
			return []MarketOrderManifest{a, b, jpgBatchManifest(t, 2)}, selected
		},
		"wrong-policy": func() ([]MarketOrderManifest, []MarketOrderPaymentSelection) {
			x := selected[1]
			x.PolicyID = strings.Repeat("bb", 28)
			return []MarketOrderManifest{a, b}, []MarketOrderPaymentSelection{selected[0], x}
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, s := mutate()
			if _, err := JPGGeneralBatchPaymentSelections(m, s); err == nil {
				t.Fatal("invalid batch choices accepted")
			}
		})
	}
}
