package cardano

import (
	"errors"
	"math/big"
)

// JabLegacySourceManifest exposes complete original escrow while naming only
// the datum NFT as merchandise. Incidental tokens remain authenticated refunds.
func JabLegacySourceManifest(source UTxO, plan *JabLegacyBuyPlan) (MarketOrderManifest, error) {
	if plan == nil || plan.Order == nil || plan.Order.Sale == nil {
		return MarketOrderManifest{}, errors.New("JOB source manifest requires the exact purchase plan")
	}
	rows := []MarketOrderObligation{}
	for _, p := range plan.Payouts {
		q := new(big.Int).Set(p.Lovelace)
		if p.Label == "Seller" {
			q.Sub(q, plan.DepositLovelace)
		}
		if q.Sign() > 0 {
			rows = append(rows, MarketOrderObligation{PayoutIndex: uint32(len(rows)), Address: p.Address, Exact: MarketOrderValue{Lovelace: q.String()}})
		}
	}
	return NewMarketOrderManifest(source, MarketOrderManifest{Network: "mainnet", Profile: "jab-legacy", MakerAuthority: plan.Order.Owner, RefundAddress: plan.Order.SellerAddress, Offered: []Asset{{Unit: plan.Order.Sale.Policy + plan.Order.Sale.Name, Quantity: "1"}}, Obligations: rows})
}
