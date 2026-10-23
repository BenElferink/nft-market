package cardano

import (
	"encoding/hex"
	"encoding/json"
	"golang.org/x/crypto/blake2b"
	"math/big"
	"strings"
	"testing"
)

func TestCNFTAuctionCompleteReadModelsAndPreparedPartitions(t *testing.T) {
	for _, action := range []string{"collect-bids", "close", "emergency-close"} {
		t.Run(action, func(t *testing.T) {
			u := cnftAuctionFixture(t, true)
			d, e := ParseCNFTAuction(u, "mainnet")
			if e != nil {
				t.Fatal(e)
			}
			listing, _, handled, e := CNFTAuctionDocuments(u, "mainnet")
			if e != nil || !handled || listing == nil {
				t.Fatal(listing, e)
			}
			var decoded struct {
				MarketOrder MarketOrderManifest `json:"marketOrder"`
				Auction     MarketAuctionState  `json:"auction"`
			}
			raw, _ := json.Marshal(listing)
			if json.Unmarshal(raw, &decoded) != nil || len(decoded.MarketOrder.Offered) != 2 || decoded.Auction.Highest.OwnerKeyHash != d.Highest.Owner {
				t.Fatal("complete advertised state lost", listing)
			}
			bids := []UTxO{}
			actor := cnftTestBuyer
			if action == "collect-bids" {
				bids = append(bids, cnftAuctionBidFixture(t, cnftTestBuyer, 110000000, 20, 1))
			}
			if action == "emergency-close" {
				actor = cnftTestOwner
			}
			p, e := PlanCNFTAuction(u, bids, "mainnet", cnftTestAddress(actor), action, big.NewInt(31000), big.NewInt(35000))
			if e != nil {
				t.Fatal(e)
			}
			manifests, e := CNFTAuctionPreparedManifests(p, cnftTestAddress(actor))
			if e != nil || len(manifests) != len(p.Spends) {
				t.Fatal(manifests, e)
			}
			for _, s := range p.Spends {
				m := manifests[s.Source.Ref]
				if e = ValidateMarketOrderManifest(m); e != nil {
					t.Fatal("source partition", e)
				}
				if m.Source.Ref != s.Source.Ref || len(m.SourceAllocations) == 0 {
					t.Fatal(m)
				}
			}
			if action == "close" && len(manifests[u.Ref].Offered) != 2 {
				t.Fatal("winning advertised membership lost")
			}
			if action != "close" && len(manifests[u.Ref].Offered) != 0 {
				t.Fatal("progress/recovery became sale")
			}
		})
	}
}
func TestCNFTAuctionBoostOverlapRemainsAdvertisedAndWalletFunded(t *testing.T) {
	u := cnftAuctionFixture(t, true)
	raw, e := AuthenticatedDatum(u)
	if e != nil {
		t.Fatal(e)
	}
	_, f, _ := Constr(raw)
	v, e := ParseCNFTValue(f[7])
	if e != nil {
		t.Fatal(e)
	}
	v[cnftTestBoost+"434e4654"] = big.NewInt(2)
	f[7] = CNFTValueData(v)
	encoded, _ := Encode(raw)
	h := blake2b.Sum256(encoded)
	u.Datum = hex.EncodeToString(encoded)
	u.DatumHash = hex.EncodeToString(h[:])
	p, e := PlanCNFTAuction(u, nil, "mainnet", cnftTestAddress(cnftTestBuyer), "close", big.NewInt(31000), big.NewInt(35000))
	if e != nil {
		t.Fatal(e)
	}
	m, e := CNFTAuctionPreparedManifests(p, cnftTestAddress(cnftTestBuyer))
	if e != nil {
		t.Fatal(e)
	}
	order := m[u.Ref]
	if len(order.Offered) != 3 || len(order.WalletFunding) != 1 || len(order.WalletFunding[0].Value.Assets) != 1 || order.WalletFunding[0].Value.Assets[0].Unit != cnftTestBoost+"434e4654" {
		t.Fatal("advertised/source overlap disappeared", order)
	}
	for _, row := range order.SourceAllocations {
		if row.Role == MarketOrderTaker {
			for _, a := range row.Value.Assets {
				if a.Unit == cnftTestBoost+"434e4654" {
					t.Fatal("original Boost incorrectly allocated to winner")
				}
			}
		}
	}
}
func TestCNFTBoundAuctionBidQualificationUsesFullValueAndExactSource(t *testing.T) {
	u := cnftAuctionFixture(t, true)
	a, _ := ParseCNFTAuction(u, "mainnet")
	bid := cnftAuctionBidFixture(t, cnftTestBuyer, 110000000, 20, 1)
	b, e := ParseCNFTBoundAuctionBid(bid, "mainnet")
	if e != nil || QualifyCNFTAuctionBid(a, b) != nil {
		t.Fatal(b, e)
	}
	_, doc, handled, e := CNFTAuctionDocuments(bid, "mainnet")
	if e != nil || !handled || doc == nil {
		t.Fatal(doc, e)
	}
	for _, scenario := range []string{"hash", "inline", "network", "witness", "missing-target"} {
		t.Run(scenario, func(t *testing.T) {
			copy := bid
			network := "mainnet"
			switch scenario {
			case "hash":
				copy.DatumHash = strings.Repeat("00", 32)
			case "inline":
				copy.DatumType = "inline"
			case "network":
				network = "preview"
			case "witness":
				copy.Assets = nil
			case "missing-target":
				b.Wanted = CNFTValue{"": big.NewInt(0)}
				if QualifyCNFTAuctionBid(a, b) == nil {
					t.Fatal("incomplete wanted Value qualified")
				}
				return
			}
			if _, e := ParseCNFTBoundAuctionBid(copy, network); e == nil {
				t.Fatal("inauthentic bid admitted")
			}
		})
	}
}
