package cardano

import (
	"reflect"
	"testing"
)

func TestTokenRiotHistoricalPaymentsRetainLiveAuthentication(t *testing.T) {
	f := tokenRiotTestFixture(t)
	configuration := f.Configuration.utxo()
	seenRoyalty, seenNoRoyalty := false, false
	for _, witness := range f.Witnesses {
		redeemer, err := ParseTokenRiotRedeemer(witness.RedeemerCBOR)
		if err != nil || redeemer.Kind != "buy" {
			continue
		}
		t.Run(witness.TxHash, func(t *testing.T) {
			order := witness.Input.utxo()
			buyer := tokenRiotTestAddress(t, *redeemer.Buyer)
			historical, err := TokenRiotBuySettlement(order, configuration, buyer, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			live, err := TokenRiotPlanBuy(order, configuration, buyer, tokenRiotTestValidity(), "mainnet")
			if err != nil || !reflect.DeepEqual(historical, live) {
				t.Fatal("historical and live payment rules diverged", err)
			}
			seenRoyalty = seenRoyalty || historical.RoyaltyLovelace.Sign() > 0
			seenNoRoyalty = seenNoRoyalty || historical.RoyaltyLovelace.Sign() == 0
			if _, err = TokenRiotPlanBuy(order, configuration, buyer, TokenRiotValidity{}, "mainnet"); err == nil {
				t.Fatal("historical reconstruction must not relax live validity checks")
			}
			bad := configuration
			bad.DatumHash = "00" + configuration.DatumHash[2:]
			if _, err = TokenRiotBuySettlement(order, bad, buyer, "mainnet"); err == nil {
				t.Fatal("historical configuration hash was not authenticated")
			}
			owner, err := AuthenticateTokenRiotOrder(order, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = TokenRiotBuySettlement(order, configuration, tokenRiotTestAddress(t, owner.Datum.Owner), "mainnet"); err == nil {
				t.Fatal("historical self-transfer is not a sale")
			}
			if _, err = TokenRiotBuySettlement(order, configuration, buyer, "preprod"); err == nil {
				t.Fatal("historical configuration cannot authorize another network")
			}
		})
	}
	if !seenRoyalty || !seenNoRoyalty {
		t.Fatal("both recorded royalty and no-royalty purchases are required")
	}
}
