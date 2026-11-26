package cardano

import (
	"math/big"
	"strings"
	"testing"
)

// Mainnet SpaceBudz.io V1 datums, with their on-chain hashes (#338).
const (
	// Offer for SpaceBud #1599 at 4,500 ADA; listed in 4ccf8824…#0, bought in e603f5ba….
	spaceBudzOfferDatum = "d866820281d866820083581cb6c14ff5d1a29b8388abc6925169c07c233ea710e1d7e053e6dc2d8d44313539391b000000010c388d00"
	spaceBudzOfferHash  = "83df9736b451c60098c9518a6beacd61459f29515247d2eb58a021fff0ccefa6"
	// Bid for SpaceBud #2196 (15,000 ADA locked in 6bcc5eee…#0), accepted in 1ce6c5ee….
	spaceBudzBidDatum = "d866820181d866820083581c1d6ad7f623ffa418e91f7496c2eaaa88bdc533df0f43eedf886beef0443231393601"
	spaceBudzBidHash  = "37c94ee1e16de28d67ed6cd0521a8010b193fc4a81b44a32dbf30505e17d5032"
	// StartBid continuation from 1ce6c5ee…#5.
	spaceBudzStartDatum = "d866820080"
	spaceBudzStartHash  = "f7f2f57c58b5e4872201ab678928b0d63935e82d022d385e1bad5bfe347e89d8"
	// The 1ce6c5ee… seller's wallet and the e603f5ba… Bud #1599 seller's wallet.
	spaceBudzSellSeller = "addr1q9cpljx5akxs8823sp6lyu3nu27t0temz2d5q4hn74zc0lsqlnp2h9zs7keg6u2jke36t0ffw739aanw0cyfmkk7nkzqfmgw2h"
	spaceBudzBuySeller  = "addr1qxmvznl46x3fhqug40rfy5tfcp7zx048zrsa0cznumwzmrgweh5rvalarmt5v6w4uc9u732j25vlj9gqvt60g9aak6asxp08kg"
)

func TestSpaceBudzDatumsDecodeMainnetVectors(t *testing.T) {
	offer, err := ParseSpaceBudzDatum(spaceBudzOfferDatum)
	if err != nil || offer.Kind != "offer" || offer.BudID != "1599" || offer.Requested.String() != "4500000000" || offer.Owner != "b6c14ff5d1a29b8388abc6925169c07c233ea710e1d7e053e6dc2d8d" {
		t.Fatal("offer datum", offer, err)
	}
	bid, err := ParseSpaceBudzDatum(spaceBudzBidDatum)
	if err != nil || bid.Kind != "bid" || bid.BudID != "2196" || bid.Requested.String() != "1" || bid.Owner != "1d6ad7f623ffa418e91f7496c2eaaa88bdc533df0f43eedf886beef0" {
		t.Fatal("bid datum", bid, err)
	}
	start, err := ParseSpaceBudzDatum(spaceBudzStartDatum)
	if err != nil || start.Kind != "start-bid" {
		t.Fatal("start bid datum", start, err)
	}
	// The datum owner key is the on-chain seller's payment key.
	if owner, _ := FromKeys(offer.Owner, "", "mainnet"); owner != Enterprise(spaceBudzBuySeller) {
		t.Fatal("offer owner does not match the observed seller")
	}
	for name, raw := range map[string]string{
		"unknown constructor":   "d866820380",
		"start bid with fields": "d866820081d866820083581c" + strings.Repeat("11", 28) + "4131" + "01",
		"bid requests more":     strings.Replace(spaceBudzBidDatum, "443231393601", "443231393602", 1),
		"offer below minimum":   "d866820281d866820083581c" + strings.Repeat("11", 28) + "4131" + "1a00989680",
		"non-numeric bud id":    "d866820281d866820083581c" + strings.Repeat("11", 28) + "4141" + "1b000000010c388d00",
		"short owner":           "d866820281d866820083581b" + strings.Repeat("11", 27) + "4131" + "1b000000010c388d00",
	} {
		if _, err := ParseSpaceBudzDatum(raw); err == nil {
			t.Fatal("accepted", name)
		}
	}
}

func TestSpaceBudzSplitMatchesObservedSettlements(t *testing.T) {
	for _, c := range []struct{ amount, seller, owner1, owner2 string }{
		{"4500000000", "4392000000", "72000000", "18000000"},    // e603f5ba…: seller 4,392; owner1 90 incl. the 18 extra share
		{"15000000000", "14640000000", "240000000", "60000000"}, // 1ce6c5ee…: seller 14,640; owner1 300; owner2 60
		{"100000000", "97596154", "2403846", "0"},               // below 400 ADA: 2.4% to owner1 only
	} {
		amount, _ := new(big.Int).SetString(c.amount, 10)
		seller, owner1, owner2 := SpaceBudzSplit(amount)
		if seller.String() != c.seller || owner1.String() != c.owner1 || owner2.String() != c.owner2 {
			t.Fatal("split", c.amount, seller, owner1, owner2)
		}
	}
}

func TestSpaceBudzMarketDocuments(t *testing.T) {
	bud1599, bud2196 := SpaceBudzUnit("1599"), SpaceBudzUnit("2196")
	if bud1599 != SpaceBudzPolicy+"537061636542756431353939" {
		t.Fatal("unit encoding", bud1599)
	}
	listingSource := UTxO{Ref: Ref{TxHash: "4ccf8824c8b4286f7c7c2218cbfea65a933a97f212ba4cd36897e14c33d9f5e7"}, Address: SpaceBudzV1Address, Lovelace: "1851850", Assets: []Asset{{Unit: bud1599, Quantity: "1"}}, Datum: spaceBudzOfferDatum, DatumHash: spaceBudzOfferHash, DatumType: "hash"}
	listing, offer, err := DecodeMarket("spacebudz", listingSource, "mainnet", nil)
	if err != nil || offer != nil || listing["priceLovelace"] != "4500000000" || listing["venue"] != "spacebudz" || listing["marketProfile"] != "spacebudz-v1" || listing["id"] != "spacebudz:"+listingSource.Ref.String() || Enterprise(listing["seller"].(string)) != Enterprise(spaceBudzBuySeller) {
		t.Fatal("listing", listing, offer, err)
	}
	if asset := listing["asset"].(map[string]any); asset["unit"] != bud1599 || asset["quantity"] != "1" {
		t.Fatal("listing asset", asset)
	}
	bidUnit := "800df05a0cc6b6f0d28aaa1812135bd9eebfbf5e8e80fd47da9989eb" + "537061636542756442696432313936"
	bidSource := UTxO{Ref: Ref{TxHash: "6bcc5eeeee6f463a716949fee05dc0d4cef2d6d6eb03575063d89819a2ba4fef"}, Address: SpaceBudzV1Address, Lovelace: "15000000000", Assets: []Asset{{Unit: bidUnit, Quantity: "1"}}, Datum: spaceBudzBidDatum, DatumHash: spaceBudzBidHash, DatumType: "hash"}
	listing, offer, err = DecodeMarket("spacebudz", bidSource, "mainnet", nil)
	if err != nil || listing != nil || offer["kind"] != "asset" || offer["amountLovelace"] != "15000000000" || offer["assetName"] != bud2196[56:] || offer["policyId"] != SpaceBudzPolicy || offer["id"] != "spacebudz-offer:"+bidSource.Ref.String() {
		t.Fatal("bid", listing, offer, err)
	}
	start := UTxO{Ref: Ref{TxHash: "1ce6c5eef1d51022d0bb7f15c99dcc7ab4ef89c3e9d8f95cde4299922f681767", Index: 5}, Address: SpaceBudzV1Address, Lovelace: "1851850", Assets: []Asset{{Unit: bidUnit, Quantity: "1"}}, Datum: spaceBudzStartDatum, DatumHash: spaceBudzStartHash, DatumType: "hash"}
	if listing, offer, err = DecodeMarket("spacebudz", start, "mainnet", nil); err != nil || listing != nil || offer != nil {
		t.Fatal("StartBid is not an order", listing, offer, err)
	}
	for name, mutate := range map[string]func(*UTxO){
		"datum hash mismatch":     func(u *UTxO) { u.DatumHash = spaceBudzBidHash },
		"listing without its Bud": func(u *UTxO) { u.Assets = nil },
		"other deployment":        func(u *UTxO) { u.Address = "addr1wxkqxmfkt6jas8mul0luqea8c5vsg8reu3ak3v9cswmm6yg2u9mrh" },
		"launch bid policy at V1": func(u *UTxO) {
			*u = bidSource
			u.Assets = []Asset{{Unit: "6bec713b08a2d7c64baa3596d200b41b560850919d72e634944f2d52" + "537061636542756442696432313936", Quantity: "1"}}
		},
	} {
		u := listingSource
		mutate(&u)
		if _, _, err := DecodeMarket("spacebudz", u, "mainnet", nil); err == nil {
			t.Fatal("accepted", name)
		}
	}
	launch, ok := SpaceBudzProfileForAddress(SpaceBudzLaunchAddress, "mainnet")
	if !ok || launch.ID != "spacebudz-v1-launch" || launch.SpaceBudzBidUnit("2196") != "6bec713b08a2d7c64baa3596d200b41b560850919d72e634944f2d52537061636542756442696432313936" {
		t.Fatal("launch profile", launch, ok)
	}
	if _, ok := SpaceBudzProfileForAddress(SpaceBudzV1Address, "preprod"); ok {
		t.Fatal("cross-network SpaceBudz profile")
	}
}
