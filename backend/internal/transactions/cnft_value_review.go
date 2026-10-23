package transactions

import (
	"errors"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

func cnftValueReview(manifest *cardano.MarketOrderManifest, id string, plan *foreignPlan, prepare bool) error {
	if plan.Order.CNFT == nil || plan.MarketOrder == nil {
		return nil
	}
	if prepare {
		if manifest != nil && !sameMarketOrder(manifest, plan.MarketOrder) && !sameMarketOrder(manifest, plan.Order.CNFT.Manifest) {
			return errors.New("CNFT complete source, obligations or selected allocation changed")
		}
		return nil
	}
	if id != plan.MarketOrder.OrderID || !sameMarketOrder(manifest, plan.MarketOrder) {
		return errors.New("CNFT complete source, obligations or selected allocation changed")
	}
	return nil
}
