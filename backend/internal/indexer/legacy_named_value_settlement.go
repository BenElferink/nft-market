package indexer

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"math/big"
)

func (e *Engine) legacyNamedHistoricalEvidence(ctx context.Context, match provider.Match, branch uint64, fields int, produced []provider.Match) (SpendEvidence, error) {
	p, err := cardano.MarketProfileForAddress(match.Address, e.Provider.Config.Public.Network)
	if err != nil {
		return SpendEvidence{}, nil
	}
	actor, inputs, receipt, complete, err := e.legacyJPGValueHistoricalInputs(ctx, match, p.ID)
	if err != nil || !complete {
		return SpendEvidence{}, err
	}
	outputs, valid := externalOutputMap(match, produced)
	if !valid {
		return SpendEvidence{}, nil
	}
	for _, source := range inputs {
		if source.Ref == match.UTxO().Ref {
			return e.legacyNamedSaleEvidence(source, branch, fields, inputs, outputs, actor, receipt), nil
		}
	}
	return SpendEvidence{}, nil
}

func (e *Engine) legacyNamedSaleEvidence(source cardano.UTxO, branch uint64, fields int, inputs []cardano.UTxO, outputs map[uint32]cardano.UTxO, actor, receipt string) SpendEvidence {
	none := SpendEvidence{}
	if branch != 0 || fields != 0 {
		return none
	}
	order, err := cardano.DecodeForeignOrder(source, e.Provider.Config.Public.Network)
	if err != nil || order.LegacyNamedValue == nil || actor == order.Owner {
		return none
	}
	manifest := order.LegacyNamedValue
	unit := order.Policy + order.Name
	if e.isFeeReceiptPolicy(order.Policy) {
		return none
	}
	for _, in := range inputs {
		if receipt != "" && in.Quantity(receipt).Sign() != 0 {
			return none
		}
		if in.Ref != source.Ref {
			a, e2 := cardano.Address(in.Address, "mainnet", true)
			if e2 != nil || a.PaymentKeyHash().String() != actor || !ordinaryValueOutput(in) {
				return none
			}
		}
	}
	clean := map[uint32]cardano.UTxO{}
	minted := new(big.Int)
	for i, out := range outputs {
		copy := out
		copy.Assets = nil
		for _, asset := range out.Assets {
			if receipt != "" && asset.Unit == receipt {
				a, e2 := cardano.Address(out.Address, "mainnet", true)
				if e2 != nil || a.PaymentKeyHash().String() != actor || !ordinaryValueOutput(out) {
					return none
				}
				minted.Add(minted, out.Quantity(receipt))
			} else {
				copy.Assets = append(copy.Assets, asset)
			}
		}
		clean[i] = copy
	}
	if receipt != "" && minted.Cmp(big.NewInt(1)) != 0 {
		return none
	}
	buyer, valid := marketOrderNetBuyer(source, inputs, clean, manifest.Offered, nil, map[string]bool{order.Owner: true})
	if !valid || buyer != actor {
		return none
	}
	required := map[string]*big.Int{order.Seller: source.Quantity("lovelace")}
	for _, row := range manifest.Obligations {
		if required[row.Address] == nil {
			required[row.Address] = new(big.Int)
		}
		required[row.Address].Add(required[row.Address], mustMarketQuantity(row.Exact.Lovelace))
	}
	paid := map[string]*big.Int{}
	refund := map[string]*big.Int{}
	for _, out := range clean {
		if !ordinaryValueOutput(out) {
			continue
		}
		a, e2 := cardano.Address(out.Address, "mainnet", true)
		if e2 != nil {
			continue
		}
		addr := cardano.Enterprise(out.Address)
		if paid[addr] == nil {
			paid[addr] = new(big.Int)
		}
		paid[addr].Add(paid[addr], out.Quantity("lovelace"))
		if a.PaymentKeyHash().String() == order.Owner {
			for _, asset := range out.Assets {
				if refund[asset.Unit] == nil {
					refund[asset.Unit] = new(big.Int)
				}
				refund[asset.Unit].Add(refund[asset.Unit], out.Quantity(asset.Unit))
			}
		}
	}
	for addr, q := range required {
		if paid[addr] == nil || paid[addr].Cmp(q) < 0 {
			return none
		}
	}
	for _, asset := range source.Assets {
		if asset.Unit != unit && (refund[asset.Unit] == nil || refund[asset.Unit].Cmp(source.Quantity(asset.Unit)) < 0) {
			return none
		}
	}
	// Incidental units never become sale members or a duplicate share of the price.
	price := order.Price
	// Incidental escrow does not change Flipr's established datum-price volume.
	// Rational ceiling shares and physical output minima remain funding terms.
	if order.Legacy != nil && order.Legacy.Flipr != nil {
		price = order.Legacy.Flipr.Price
	}
	return SpendEvidence{Action: "buy", Unit: unit, OrderID: manifest.OrderID, Members: manifest.Offered, PriceLovelace: price.String()}
}
