package indexer

import (
	"context"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func (e *Engine) venueValueHistoricalEvidence(ctx context.Context, match provider.Match, order *cardano.ForeignOrder, branch uint64, fields []any, produced []provider.Match) (SpendEvidence, error) {
	if order.Profile.ID == "wayup-ask" {
		if proof, handled, err := e.composedValueHistoricalEvidence(ctx, match, produced); handled {
			return proof, err
		}
	}
	inputs, complete, err := e.singleValueHistoricalInputs(ctx, match, order.Profile.ID)
	if err != nil || !complete {
		return SpendEvidence{}, err
	}
	outputs, valid := externalOutputMap(match, produced)
	if !valid {
		return SpendEvidence{}, nil
	}
	var fee *big.Int
	if order.VenueValue.JabOffer != nil {
		fee, err = e.marketHistoricalFee(ctx, match)
		if err != nil {
			return SpendEvidence{}, err
		}
	}
	for _, source := range inputs {
		if source.Ref == match.UTxO().Ref {
			return e.venueValueSaleEvidence(source, branch, fields, outputs, inputs, fee), nil
		}
	}
	return SpendEvidence{}, nil
}

func ordinaryValueOutput(out cardano.UTxO) bool {
	return out.Datum == nil && out.DatumHash == "" && (out.DatumType == "" || out.DatumType == "none") && out.ReferenceScript == nil
}

// A complete Value never lends its representative member a separate price.
// The economic amount is the source-derived payment plan; source ADA, incidental
// assets, overpayment and today's minimum output funding remain separate.
func (e *Engine) venueValueSaleEvidence(source cardano.UTxO, branch uint64, fields []any, outputs map[uint32]cardano.UTxO, inputs []cardano.UTxO, fees ...*big.Int) SpendEvidence {
	none := SpendEvidence{}
	o, err := cardano.ParseVenueValueOrder(source, e.Provider.Config.Public.Network)
	if err != nil || branch != 0 {
		return none
	}
	if o.JabOffer != nil {
		var fee *big.Int
		if len(fees) > 0 {
			fee = fees[0]
		}
		return e.venueValueOfferEvidence(source, o, fields, outputs, inputs, fee)
	}
	for _, asset := range o.Manifest.Offered {
		if e.isFeeReceiptPolicy(asset.Unit[:56]) {
			return none
		}
	}
	excluded := map[string]bool{o.Manifest.MakerAuthority: true}
	if o.JabBuy != nil {
		if !foreignJabNewTreasuries(fields) || !foreignJabProvisionsPaid(o.Base, outputs) {
			return none
		}
	} else if o.Wayup != nil {
		if len(fields) != 1 {
			return none
		}
		offset, ok := fields[0].(uint64)
		if !ok || offset > 255 {
			return none
		}
		payouts := []cardano.ForeignPayout{}
		for _, row := range o.Payments {
			payouts = append(payouts, cardano.ForeignPayout{Address: row.Address, Lovelace: row.Lovelace, Label: row.Label})
		}
		tag, err := cardano.WayupPayoutTag(source.TxHash, source.Index)
		if err != nil || !orderedExternalPayouts(outputs, uint32(offset), payouts, tag) {
			return none
		}
	} else {
		return none
	}
	required := source.Quantity("lovelace")
	for _, row := range o.Payments {
		if row.Address == o.Manifest.RefundAddress {
			required.Add(required, row.Lovelace)
		}
		if a, err := cardano.Address(row.Address, "mainnet", true); err == nil {
			excluded[a.PaymentKeyHash().String()] = true
		}
	}
	refunded := new(big.Int)
	for _, out := range outputs {
		if !fliprNativeValidOutputValue(out) {
			return none
		}
		if out.Address == o.Manifest.RefundAddress && ordinaryValueOutput(out) {
			refunded.Add(refunded, out.Quantity("lovelace"))
		}
		if o.Wayup != nil {
			if _, err := cardano.WayupCancellationAuthority(o.Wayup, out.Address); err == nil {
				if a, err := cardano.Address(out.Address, "mainnet", true); err == nil {
					excluded[a.PaymentKeyHash().String()] = true
				}
			}
		}
	}
	if refunded.Cmp(required) < 0 {
		return none
	}
	if _, ok := marketOrderNetBuyer(source, inputs, outputs, o.Manifest.Offered, nil, excluded); !ok {
		return none
	}
	return SpendEvidence{Action: "buy", Unit: o.Manifest.Offered[0].Unit, OrderID: o.Manifest.OrderID, Members: append([]cardano.Asset{}, o.Manifest.Offered...), PriceLovelace: o.Price.String()}
}

func (e *Engine) venueValueOfferEvidence(source cardano.UTxO, o *cardano.VenueValueOrder, fields []any, outputs map[uint32]cardano.UTxO, inputs []cardano.UTxO, fee *big.Int) SpendEvidence {
	none := SpendEvidence{}
	if !foreignJabNewTreasuries(fields) || !foreignJabProvisionsPaid(o.Base, outputs) {
		return none
	}
	maker := o.Manifest.MakerAuthority
	// Delivery must be additional to every native unit already in the source
	// and every ordinary maker input. MaxUint64 escrow plus one new raw unit is
	// valid across separate outputs, without declaring that unit an NFT.
	net := map[string]*big.Int{}
	add := func(unit string, q *big.Int) {
		if net[unit] == nil {
			net[unit] = new(big.Int)
		}
		net[unit].Add(net[unit], q)
	}
	refund := new(big.Int)
	excluded := map[string]bool{}
	for _, out := range outputs {
		if !fliprNativeValidOutputValue(out) {
			return none
		}
		if a, err := cardano.Address(out.Address, "mainnet", true); err == nil && a.PaymentKeyHash().String() != maker {
			excluded[a.PaymentKeyHash().String()] = true
		}
		if out.Address != o.Manifest.RefundAddress || !ordinaryValueOutput(out) {
			continue
		}
		refund.Add(refund, out.Quantity("lovelace"))
		for _, asset := range out.Assets {
			add(asset.Unit, out.Quantity(asset.Unit))
		}
	}
	for _, asset := range source.Assets {
		add(asset.Unit, new(big.Int).Neg(source.Quantity(asset.Unit)))
	}
	for _, in := range inputs {
		if in.Ref == source.Ref {
			continue
		}
		if a, err := cardano.Address(in.Address, "mainnet", true); err == nil && a.PaymentKeyHash().String() == maker {
			for _, asset := range in.Assets {
				add(asset.Unit, new(big.Int).Neg(in.Quantity(asset.Unit)))
			}
		}
	}
	if refund.Cmp(new(big.Int).Sub(source.Quantity("lovelace"), o.Price)) < 0 {
		return none
	}
	for _, asset := range source.Assets {
		if net[asset.Unit] != nil && net[asset.Unit].Sign() < 0 {
			return none
		}
	}
	unit := ""
	for candidate, q := range net {
		if q.Sign() <= 0 || len(candidate) < 56 || candidate[:56] != o.JabOffer.Wanted.PolicyID || o.JabOffer.Wanted.Kind == "asset" && candidate[56:] != o.JabOffer.Wanted.AssetName {
			continue
		}
		if e.isFeeReceiptPolicy(candidate[:56]) || unit != "" {
			return none
		}
		unit = candidate
	}
	if unit == "" {
		return none
	}
	buyer, ok := marketOrderNetBuyer(source, inputs, outputs, []cardano.Asset{{Unit: unit, Quantity: "1"}}, nil, excluded)
	if !ok || buyer != maker {
		return none
	}
	// The source-bound offer validator authenticates the full treasury schedule.
	// Require one distinct ordinary seller receiving its economic residual and
	// contributing the requested unit through retained ordinary funding.
	sellers := map[string]bool{}
	for _, in := range inputs {
		if in.Ref == source.Ref || in.Quantity(unit).Sign() == 0 {
			continue
		}
		a, err := cardano.Address(in.Address, "mainnet", true)
		if err != nil || a.PaymentKeyHash().String() == maker {
			continue
		}
		key := a.PaymentKeyHash().String()
		paid := new(big.Int)
		for _, out := range outputs {
			if !ordinaryValueOutput(out) {
				continue
			}
			if a, err := cardano.Address(out.Address, "mainnet", true); err == nil && a.PaymentKeyHash().String() == key {
				paid.Add(paid, out.Quantity("lovelace"))
			}
		}
		contributed := new(big.Int)
		for _, input := range inputs {
			if input.Ref == source.Ref {
				continue
			}
			if a, err := cardano.Address(input.Address, "mainnet", true); err == nil && a.PaymentKeyHash().String() == key {
				contributed.Add(contributed, input.Quantity(unit))
			}
		}
		for _, out := range outputs {
			if ordinaryValueOutput(out) {
				if a, err := cardano.Address(out.Address, "mainnet", true); err == nil && a.PaymentKeyHash().String() == key {
					contributed.Sub(contributed, out.Quantity(unit))
				}
			}
		}
		if paid.Cmp(o.Seller) >= 0 && contributed.Sign() > 0 && marketOrderNetADA(source, inputs, outputs, key, fee, o.Seller) {
			sellers[key] = true
		}
	}
	if len(sellers) != 1 {
		return none
	}
	return SpendEvidence{Action: "accept", Unit: unit, OrderID: o.Manifest.OrderID, Members: []cardano.Asset{{Unit: unit, Quantity: "1"}}, PriceLovelace: o.Price.String()}
}
