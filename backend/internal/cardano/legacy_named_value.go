package cardano

import "errors"

// The authenticated datum names the sold NFT. Other source native units are
// owner escrow, never inferred as additional merchandise or payment funding.
func legacyNamedNFTPresent(assets []Asset, unit string) bool {
	for _, asset := range assets {
		if asset.Unit == unit {
			return IsNFT(unit, asset.Quantity)
		}
	}
	return false
}
func LegacyNamedNFTManifest(source UTxO, datum *LegacyMarketDatum, plan *LegacyBuyPlan) (MarketOrderManifest, error) {
	if datum == nil || datum.Sale == nil {
		return MarketOrderManifest{}, errors.New("legacy named source requires its authenticated sale")
	}
	owner, err := FromKeys(datum.Owner, "", "mainnet")
	if err != nil {
		return MarketOrderManifest{}, err
	}
	rows := []MarketOrderObligation{}
	offered := []Asset{}
	if plan != nil {
		offered = append(offered, Asset{Unit: datum.Sale.Policy + datum.Sale.Name, Quantity: "1"})
		for _, p := range plan.Payouts {
			if p.Label != "Source escrow returned to owner" {
				rows = append(rows, MarketOrderObligation{PayoutIndex: uint32(len(rows)), Address: p.Address, Exact: MarketOrderValue{Lovelace: p.Lovelace.String()}})
			}
		}
	}
	// A nil buy plan deliberately carries recovery authority and complete source
	// only. Invalid commercial arithmetic never invents a zero-price sale.
	return NewMarketOrderManifest(source, MarketOrderManifest{Network: "mainnet", Profile: datum.Profile, MakerAuthority: datum.Owner, RefundAddress: owner, Offered: offered, Obligations: rows})
}
