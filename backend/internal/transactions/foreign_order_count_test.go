package transactions

import (
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/registry"
)

func TestTokenRiotBoundSourcePairIsOneOperationNotABatch(t *testing.T) {
	profile, _ := registry.MarketProfileByID("tokenriot-market")
	ask := cardano.Ref{TxHash: strings.Repeat("aa", 32)}
	offer := cardano.Ref{TxHash: strings.Repeat("bb", 32)}
	for _, tc := range []struct {
		name   string
		mutate func(*Build)
		ok     bool
	}{
		{"bound pair", func(*Build) {}, true},
		{"absent binding", func(b *Build) { b.Offer.TargetListing = nil }, false},
		{"wrong binding", func(b *Build) { b.Offer.TargetListing = &offer }, false},
		{"repeated input", func(b *Build) { b.Offer.UTxO = ask }, false},
		{"extra order", func(b *Build) { b.Listings = []Listing{{Venue: profile.Venue, MarketProfile: profile.ID}} }, false},
		{"cancellation cannot consume target", func(b *Build) { b.Action = "cancel-offer" }, false},
		{"wrong venue", func(b *Build) { b.Listing.Venue = "jpg-v2" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &Build{Action: "accept-offer", Listing: &Listing{Venue: profile.Venue, MarketProfile: profile.ID, UTxO: ask}, Offer: &Offer{Venue: profile.Venue, MarketProfile: profile.ID, UTxO: offer, TargetListing: &ask}}
			tc.mutate(b)
			if err := enforceForeignOrderCount(profile, b); (err == nil) != tc.ok {
				t.Fatal("incorrect exact-pair operation count", err)
			}
		})
	}
	if profile.MaxOrders != 1 {
		t.Fatal("paired settlement widened the batch capability")
	}
}
