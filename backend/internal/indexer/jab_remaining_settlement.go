package indexer

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"math/big"
)

func (e *Engine) jabLegacyHistoricalEvidence(ctx context.Context, match provider.Match, branch uint64, fields int, produced []provider.Match) (SpendEvidence, error) {
	actor, inputs, receipt, complete, err := e.legacyJPGValueHistoricalInputs(ctx, match, "jab-legacy")
	if err != nil || !complete {
		return SpendEvidence{}, err
	}
	outputs, valid := externalOutputMap(match, produced)
	if !valid {
		return SpendEvidence{}, nil
	}
	fee, err := e.marketHistoricalFee(ctx, match)
	if err != nil {
		return SpendEvidence{}, err
	}
	for _, source := range inputs {
		if source.Ref == match.UTxO().Ref {
			return e.jabLegacySaleEvidence(source, branch, fields, inputs, outputs, actor, receipt, fee), nil
		}
	}
	return SpendEvidence{}, nil
}

// Only the datum-named NFT trades. Full source escrow and incidental tokens
// return in the exact seller output; minima and overpayments never create volume.
func (e *Engine) jabLegacySaleEvidence(source cardano.UTxO, branch uint64, fields int, inputs []cardano.UTxO, outputs map[uint32]cardano.UTxO, actor, receipt string, fee *big.Int) SpendEvidence {
	none := SpendEvidence{}
	if fee == nil || fee.Sign() < 0 || !fee.IsUint64() || branch != 0 || fields != 0 || source.ReferenceScript != nil || !cardano.Policy.MatchString(actor) {
		return none
	}
	p, err := cardano.PlanJabLegacyPurchase(source, e.Provider.Config.Public.Network)
	if err != nil || actor == p.Order.Owner || e.isFeeReceiptPolicy(p.Order.Sale.Policy) {
		return none
	}
	unit := p.Order.Sale.Policy + p.Order.Sale.Name
	balance := new(big.Int)
	for _, in := range inputs {
		balance.Add(balance, in.Quantity("lovelace"))
		if receipt != "" && in.Quantity(receipt).Sign() != 0 {
			return none
		}
		if in.Ref != source.Ref {
			a, err := cardano.Address(in.Address, "mainnet", true)
			if err != nil || a.PaymentKeyHash().String() != actor || !ordinaryValueOutput(in) || in.Quantity(unit).Sign() != 0 {
				return none
			}
		}
	}
	clean := map[uint32]cardano.UTxO{}
	minted := new(big.Int)
	delivery := 0
	for index, out := range outputs {
		balance.Sub(balance, out.Quantity("lovelace"))
		if !ordinaryValueOutput(out) || !fliprNativeValidOutputValue(out) {
			return none
		}
		a, err := cardano.Address(out.Address, "mainnet", true)
		if err != nil {
			return none
		}
		if out.Quantity(unit).Sign() != 0 {
			if a.PaymentKeyHash().String() != actor || out.Quantity(unit).Cmp(big.NewInt(1)) != 0 {
				return none
			}
			delivery++
		}
		copy := out
		copy.Assets = nil
		for _, asset := range out.Assets {
			if receipt != "" && asset.Unit == receipt {
				if a.PaymentKeyHash().String() != actor || out.Quantity(unit).Cmp(big.NewInt(1)) != 0 {
					return none
				}
				minted.Add(minted, out.Quantity(receipt))
			} else {
				copy.Assets = append(copy.Assets, asset)
			}
		}
		clean[index] = copy
	}
	if balance.Cmp(fee) != 0 || delivery != 1 || receipt != "" && minted.Cmp(big.NewInt(1)) != 0 {
		return none
	}
	buyer, valid := marketOrderNetBuyer(source, inputs, clean, []cardano.Asset{{Unit: unit, Quantity: "1"}}, nil, map[string]bool{p.Order.Owner: true})
	if !valid || buyer != actor {
		return none
	}
	for _, payout := range p.Payouts {
		count := 0
		for _, out := range clean {
			if out.Address != payout.Address {
				continue
			}
			count++
			if out.Quantity("lovelace").Cmp(payout.Lovelace) < 0 {
				return none
			}
			if payout.Label == "Seller" {
				for _, asset := range p.IncidentalAssets {
					if out.Quantity(asset.Unit).Cmp(source.Quantity(asset.Unit)) < 0 {
						return none
					}
				}
			}
		}
		if count != 1 {
			return none
		}
	}
	// Preserve established one-NFT scalar sale semantics. No incidental member
	// or allocation of price to a raw refund is emitted.
	proof := SpendEvidence{Action: "buy", Unit: unit, PriceLovelace: p.NominalPrice.String()}
	if len(p.IncidentalAssets) > 0 {
		manifest, err := cardano.JabLegacySourceManifest(source, p)
		if err != nil {
			return none
		}
		proof.OrderID = manifest.OrderID
		proof.Members = manifest.Offered
	}
	return proof
}
