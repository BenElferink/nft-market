package cardano

import (
	"errors"
	"math/big"
	"sort"
)

// JPGPairedValue retains both original orders. Only an owner's C1 withdrawal
// waives its ask obligations; the other order's complete obligations still pay.
type JPGPairedValue struct {
	Ask                                   *JPGGeneralValue
	Offer                                 *JPGValueOffer
	AskManifest, OfferManifest            MarketOrderManifest
	Payments                              []MarketOrderPayment
	Requested, WalletAssets, RefundAssets []Asset
}

// ParseJPGPairedSource also admits the already typed owner-recovery envelope.
// Its original datum remains source-bound; waived unused economics are not
// turned into new monetary obligations or advertised sale authority.
func ParseJPGPairedSource(source UTxO, network string) (*JPGGeneralValue, error) {
	g, err := ParseJPGGeneralValue(source, network)
	if err == nil {
		return g, nil
	}
	recovery, e := DecodeForeignRecovery(source, network)
	if e != nil || recovery.Profile.ID != "jpg-v2-swap" || len(source.Assets) == 0 || source.ReferenceScript != nil {
		return nil, err
	}
	m, e := NewMarketOrderManifest(source, MarketOrderManifest{Network: network, Profile: "jpg-v2-swap", MakerAuthority: recovery.Owner, RefundAddress: recovery.Seller, Offered: append([]Asset{}, source.Assets...), Obligations: []MarketOrderObligation{}})
	if e != nil {
		return nil, e
	}
	return &JPGGeneralValue{Manifest: m, Labels: []string{}, Price: new(big.Int)}, nil
}

func PlanJPGPairedValue(ask, offer UTxO, network, wallet string, selected []MarketOrderPaymentSelection) (*JPGPairedValue, error) {
	a, err := ParseJPGPairedSource(ask, network)
	if err != nil {
		return nil, err
	}
	o, m, payments, err := PlanJPGValueOffer(offer, network, "accept-offer", wallet, selected)
	if err != nil {
		return nil, err
	}
	actor, err := Address(wallet, network, true)
	if err != nil || actor.PaymentKeyHash().String() != a.Manifest.MakerAuthority || ask.Ref == offer.Ref {
		return nil, errors.New("JPG pair requires its original distinct owner-controlled ask")
	}
	remaining := map[string]*big.Int{}
	for _, asset := range ask.Assets {
		remaining[asset.Unit] = new(big.Int).Set(ask.Quantity(asset.Unit))
	}
	requested, funded := map[string]*big.Int{}, map[string]*big.Int{}
	manifest := a.Manifest
	manifest.SourceAllocations = []MarketOrderSourceAllocation{}
	add := func(values map[string]*big.Int, unit string, q *big.Int) {
		if values[unit] == nil {
			values[unit] = new(big.Int)
		}
		values[unit].Add(values[unit], q)
	}
	for _, payment := range payments {
		assets := []Asset{}
		for _, asset := range payment.Value.Assets {
			q := mustJPGValueOfferAmount(asset.Quantity)
			add(requested, asset.Unit, q)
			take := new(big.Int)
			if remaining[asset.Unit] != nil {
				take.Set(remaining[asset.Unit])
				if take.Cmp(q) > 0 {
					take.Set(q)
				}
				remaining[asset.Unit].Sub(remaining[asset.Unit], take)
			}
			if take.Sign() > 0 {
				assets = append(assets, Asset{Unit: asset.Unit, Quantity: take.String()})
			}
			if q.Cmp(take) > 0 {
				add(funded, asset.Unit, new(big.Int).Sub(q, take))
			}
		}
		if len(assets) > 0 {
			manifest.SourceAllocations = append(manifest.SourceAllocations, MarketOrderSourceAllocation{Role: MarketOrderTaker, Address: payment.Address, Value: MarketOrderValue{Lovelace: "0", Assets: assets}})
		}
	}
	rows := func(values map[string]*big.Int) []Asset {
		out := []Asset{}
		for unit, q := range values {
			if q.Sign() > 0 {
				out = append(out, Asset{Unit: unit, Quantity: q.String()})
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Unit < out[j].Unit })
		return out
	}
	requestedRows, walletRows, refund := rows(requested), rows(funded), rows(remaining)
	manifest.Offered = requestedRows
	if len(walletRows) > 0 {
		manifest.WalletFunding = []MarketOrderWalletFunding{{Address: wallet, Value: MarketOrderValue{Lovelace: "0", Assets: walletRows}}}
	}
	manifest.SourceAllocations = append(manifest.SourceAllocations, MarketOrderSourceAllocation{Role: MarketOrderMaker, Address: manifest.RefundAddress, Value: MarketOrderValue{Lovelace: ask.Lovelace, Assets: refund}})
	if err = ValidateMarketOrderManifest(manifest); err != nil {
		return nil, err
	}
	return &JPGPairedValue{Ask: a, Offer: o, AskManifest: manifest, OfferManifest: m, Payments: payments, Requested: requestedRows, WalletAssets: walletRows, RefundAssets: refund}, nil
}
