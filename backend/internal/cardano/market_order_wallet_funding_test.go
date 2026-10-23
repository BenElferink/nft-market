package cardano

import "testing"

func TestMarketOrderWalletFundingKeepsSourcePartitionAndExactDeficit(t *testing.T) {
	source := marketOrderTestSource(t)
	draft := marketOrderTestDraft(t, source)
	wallet := marketOrderTestAddress(t, "44", "mainnet")
	protocol := marketOrderTestAddress(t, "55", "mainnet")
	draft.SourceAllocations = []MarketOrderSourceAllocation{
		{Role: MarketOrderTaker, Address: wallet, Value: MarketOrderValue{Lovelace: "0", Assets: source.Assets[1:]}},
		{Role: MarketOrderProtocol, Address: protocol, Value: MarketOrderValue{Lovelace: "0", Assets: source.Assets[:1]}},
		{Role: MarketOrderMaker, Address: draft.RefundAddress, Value: MarketOrderValue{Lovelace: source.Lovelace}},
	}
	draft.WalletFunding = []MarketOrderWalletFunding{{Address: wallet, Value: MarketOrderValue{Lovelace: "0", Assets: source.Assets[:1]}}}
	manifest, err := NewMarketOrderManifest(source, draft)
	if err != nil {
		t.Fatal(err)
	}
	draft.WalletFunding[0].Value.Assets[0].Quantity = "8"
	if manifest.WalletFunding[0].Value.Assets[0].Quantity != "9" {
		t.Fatal("wallet funding aliases source")
	}
	for _, name := range []string{"underfunded", "overfunded", "ada", "script", "missing-partition", "duplicate"} {
		t.Run(name, func(t *testing.T) {
			m := manifest
			m.WalletFunding = append([]MarketOrderWalletFunding{}, manifest.WalletFunding...)
			m.WalletFunding[0].Value = marketOrderCopyValue(m.WalletFunding[0].Value)
			switch name {
			case "underfunded":
				m.WalletFunding[0].Value.Assets[0].Quantity = "8"
			case "overfunded":
				m.WalletFunding[0].Value.Assets[0].Quantity = "10"
			case "ada":
				m.WalletFunding[0].Value.Lovelace = "1"
			case "script":
				m.WalletFunding[0].Address = source.Address
			case "missing-partition":
				m.SourceAllocations = nil
			case "duplicate":
				m.WalletFunding = append(m.WalletFunding, m.WalletFunding[0])
			}
			if ValidateMarketOrderManifest(m) == nil {
				t.Fatal("unbound wallet supplementation accepted")
			}
		})
	}
}
