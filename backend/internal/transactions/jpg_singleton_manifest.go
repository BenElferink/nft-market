package transactions

import (
	"errors"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

// Older singleton builders retain their established payout plans. When their
// public source also advertises a complete manifest for paired offers, bind that
// review metadata to the same live datum and full Value before preparation.
func checkAdvertisedJPGSingletonManifest(l Listing, source cardano.UTxO, order *cardano.ForeignOrder) error {
	if order.Profile.ID != "jpg-v2-swap" || l.MarketOrder == nil {
		return nil
	}
	original, err := cardano.ParseJPGPairedSource(source, "mainnet")
	if err != nil || !sameMarketOrder(l.MarketOrder, &original.Manifest) {
		return errors.New("JPG singleton advertised manifest differs from its live complete source")
	}
	return nil
}
