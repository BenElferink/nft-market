package transactions

import (
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"reflect"
)

func bindCNFTAuctionReview(b *Build, p *cardano.CNFTAuctionPlan, actor string, prepare bool) error {
	manifests, e := cardano.CNFTAuctionPreparedManifests(p, actor)
	if e != nil {
		return e
	}
	initial, e := cardano.CNFTAuctionManifest(p.Spends[0].Source, p.Auction)
	if e != nil {
		return e
	}
	expected := manifests[p.Spends[0].Source.Ref]
	state := cardano.CNFTAuctionState(p.Auction)
	if b.Auction.MarketOrder == nil || !reflect.DeepEqual(b.Auction.Auction, state) || !sameMarketOrder(b.Auction.MarketOrder, &expected) && (!prepare || !sameMarketOrder(b.Auction.MarketOrder, &initial)) {
		return errors.New("CNFT auction complete source, state or allocation review changed")
	}
	if prepare {
		b.Auction.ID = expected.OrderID
		b.Auction.MarketOrder = &expected
		b.Auction.Auction = state
	} else if b.Auction.ID != expected.OrderID {
		return errors.New("CNFT auction canonical order identity changed")
	}
	for i := range b.Bids {
		bid := &b.Bids[i]
		var source *cardano.UTxO
		for j := 1; j < len(p.Spends); j++ {
			if p.Spends[j].Source.Ref == bid.UTxO {
				source = &p.Spends[j].Source
				break
			}
		}
		if source == nil {
			return errors.New("CNFT reviewed bid source missing")
		}
		terms, e := cardano.ParseCNFTBoundAuctionBid(*source, "mainnet")
		if e != nil {
			return e
		}
		initial, e := cardano.CNFTAuctionBidManifest(*source, terms)
		if e != nil {
			return e
		}
		expected := manifests[source.Ref]
		state := cardano.CNFTAuctionBidState(terms)
		if bid.MarketOrder == nil || !reflect.DeepEqual(bid.AuctionBid, state) || !sameMarketOrder(bid.MarketOrder, &expected) && (!prepare || !sameMarketOrder(bid.MarketOrder, &initial)) {
			return errors.New("CNFT bound bid complete source, target or allocation review changed")
		}
		if prepare {
			bid.ID = expected.OrderID
			bid.MarketOrder = &expected
			bid.AuctionBid = state
		} else if bid.ID != expected.OrderID {
			return errors.New("CNFT bid canonical order identity changed")
		}
	}
	return nil
}
