package transactions

import (
	"reflect"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

func TestBuildOperandsDoNotSilentlyChangeTheOperation(t *testing.T) {
	for name, b := range map[string]Build{
		"auction": {Action: "buy", Auction: &Listing{}}, "auction-action": {Action: "unlist", AuctionAction: "close"},
		"bids": {Action: "migrate", Bids: []Offer{{}}}, "migration": {Action: "buy", MigrationOrder: &cardano.MarketOrderManifest{}},
		"items": {Action: "buy", Items: []Item{{}}}, "empty-selection": {Action: "unlist", SelectedReceives: []cardano.Asset{}},
		"payments": {Action: "cancel-offer", SelectedPayments: []cardano.MarketOrderPaymentSelection{{}}},
		"price":    {Action: "buy", NewPrice: "1"}, "offer": {Action: "buy", Amount: "1"}, "target": {Action: "unlist", AssetUnit: "target"},
	} {
		t.Run(name, func(t *testing.T) {
			if validateBuildOperands(&b) == nil {
				t.Fatal("unrelated operand accepted")
			}
		})
	}
	for _, b := range []Build{{Action: "accept-offer", SelectedReceives: []cardano.Asset{}}, {Action: "migrate", Listing: &Listing{}, Items: []Item{{}}, MigrationOrder: &cardano.MarketOrderManifest{}}, {Action: "settle-auction", Auction: &Listing{}, AuctionAction: "close"}} {
		if err := validateBuildOperands(&b); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFeeCountsSourcesAndExplicitAggroCreations(t *testing.T) {
	if BuildFeeAssetCount(&Build{Action: "buy", Listings: []Listing{{MarketOrder: &cardano.MarketOrderManifest{Offered: []cardano.Asset{{}, {}, {}}}}}}) != 1 {
		t.Fatal("basket members multiplied trading fee")
	}
	if BuildFeeAssetCount(&Build{Action: "migrate", Items: []Item{{}, {}}}) != 2 {
		t.Fatal("migration did not count new asks")
	}
	if BuildFeeAssetCount(&Build{Action: "migrate"}) != 1 {
		t.Fatal("single migration compatibility count changed")
	}
	p, q, r, s := strings.Repeat("a", 56), strings.Repeat("b", 56), strings.Repeat("c", 56), strings.Repeat("d", 56)
	b := &Build{Action: "accept-offer", AssetUnit: p, Offer: &Offer{MarketOrder: &cardano.MarketOrderManifest{Obligations: []cardano.MarketOrderObligation{{Exact: cardano.MarketOrderValue{Assets: []cardano.Asset{{Unit: q}}}}}, WalletFunding: []cardano.MarketOrderWalletFunding{{Value: cardano.MarketOrderValue{Assets: []cardano.Asset{{Unit: r}}}}}}}, SelectedPayments: []cardano.MarketOrderPaymentSelection{{Assets: []cardano.Asset{{Unit: s}}}}}
	if got := OutgoingWalletUnits(b); !reflect.DeepEqual(got, []string{p, q, r, s}) {
		t.Fatal("holder exclusion missed reviewed outgoing units", got)
	}
}
