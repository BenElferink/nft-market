package cardano

import "math/big"

type fliprNativeAmounts struct{ fixed, extra, royalty, minimum, seller, quantity *big.Int }

// Price shares are separate from the maker's complete source refund, including
// when an incidental source unit is also the native consideration unit.
func fliprNativeEconomics(d *FliprNativeDatum) fliprNativeAmounts {
	floor := func(parameter *big.Int) *big.Int {
		return new(big.Int).Quo(new(big.Int).Mul(d.Quantity, parameter), big.NewInt(1000))
	}
	fixed, extra, royalty := floor(new(big.Int).Sub(big.NewInt(20), d.ExtraFeeParameter)), floor(d.ExtraFeeParameter), floor(d.RoyaltyParameter)
	minimum, aliased := floor(new(big.Int).Sub(big.NewInt(980), d.RoyaltyParameter)), new(big.Int)
	if d.Owner == FliprMarketplaceKey {
		aliased, fixed = legacyMax(aliased, fixed), new(big.Int)
	}
	if d.Owner == d.ExtraFeeKey {
		aliased, extra = legacyMax(aliased, extra), new(big.Int)
	}
	if d.Owner == d.RoyaltyKey {
		aliased, royalty = legacyMax(aliased, royalty), new(big.Int)
	}
	residual := new(big.Int).Sub(d.Quantity, new(big.Int).Add(new(big.Int).Add(fixed, extra), royalty))
	seller := legacyMax(aliased, legacyMax(minimum, residual))
	quantity := new(big.Int).Add(new(big.Int).Add(new(big.Int).Add(seller, fixed), extra), royalty)
	return fliprNativeAmounts{fixed, extra, royalty, minimum, seller, quantity}
}

// FliprNativeSourceManifest advertises only the datum NFT as merchandise. Other
// raw source units remain authenticated maker escrow, not native price funding.
func FliprNativeSourceManifest(source UTxO, network string) (MarketOrderManifest, error) {
	d, err := AuthenticateFliprNativeOrder(source, network)
	if err != nil {
		return MarketOrderManifest{}, err
	}
	economic := fliprNativeEconomics(d)
	owner, err := FromKeys(d.Owner, "", network)
	if err != nil {
		return MarketOrderManifest{}, err
	}
	rows := []MarketOrderObligation{}
	for _, p := range []struct {
		key      string
		quantity *big.Int
	}{{d.Owner, economic.seller}, {FliprMarketplaceKey, economic.fixed}, {d.ExtraFeeKey, economic.extra}, {d.RoyaltyKey, economic.royalty}} {
		if p.quantity.Sign() == 0 {
			continue
		}
		address, err := FromKeys(p.key, "", network)
		if err != nil {
			return MarketOrderManifest{}, err
		}
		rows = append(rows, MarketOrderObligation{PayoutIndex: uint32(len(rows)), Address: address, Exact: MarketOrderValue{Lovelace: "0", Assets: []Asset{{Unit: d.PaymentPolicy + d.PaymentName, Quantity: p.quantity.String()}}}})
	}
	return NewMarketOrderManifest(source, MarketOrderManifest{Network: network, Profile: "flipr-v2", MakerAuthority: d.Owner, RefundAddress: owner, Offered: []Asset{{Unit: d.Policy + d.Name, Quantity: "1"}}, Obligations: rows})
}
