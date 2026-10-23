package indexer

import (
	"context"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

// Incidental source quantities require retained complete funding and the exact
// empty-mint/native-receipt context. Gross output holdings cannot prove delivery.
func (e *Engine) fliprNativeValueHistoricalEvidence(ctx context.Context, match provider.Match, branch uint64, fields int, produced []provider.Match) (SpendEvidence, error) {
	actor, inputs, receipt, complete, err := e.legacyJPGValueHistoricalInputs(ctx, match, "flipr-v2")
	if err != nil || !complete {
		return SpendEvidence{}, err
	}
	outputs, valid := externalOutputMap(match, produced)
	if !valid {
		return SpendEvidence{}, nil
	}
	for _, source := range inputs {
		if source.Ref == match.UTxO().Ref {
			return e.fliprNativeValueSaleEvidence(source, branch, fields, inputs, outputs, actor, receipt), nil
		}
	}
	return SpendEvidence{}, nil
}

func (e *Engine) fliprNativeValueSaleEvidence(source cardano.UTxO, branch uint64, fields int, inputs []cardano.UTxO, outputs map[uint32]cardano.UTxO, actor, receipt string) SpendEvidence {
	none := SpendEvidence{}
	if branch != 0 || fields != 0 || len(source.Assets) <= 1 || source.ReferenceScript != nil {
		return none
	}
	order, err := cardano.ParseForeignFliprNative(source, e.Provider.Config.Public.Network)
	if err != nil || order.RecoveryOnly || order.LegacyNamedValue == nil || actor == order.Owner || !cardano.Policy.MatchString(actor) || e.isFeeReceiptPolicy(order.Policy) || e.isFeeReceiptPolicy(order.FliprNative.PaymentPolicy) {
		return none
	}
	unit := order.Policy + order.Name
	for _, in := range inputs {
		if receipt != "" && in.Quantity(receipt).Sign() != 0 {
			return none
		}
		if in.Ref != source.Ref {
			a, e2 := cardano.Address(in.Address, "mainnet", true)
			if e2 != nil || a.PaymentKeyHash().String() != actor || !ordinaryValueOutput(in) || in.Quantity(unit).Sign() != 0 {
				return none
			}
		}
	}
	clean := map[uint32]cardano.UTxO{}
	minted := new(big.Int)
	for i, out := range outputs {
		if !fliprNativeValidOutputValue(out) || out.DatumType == "inline" || out.ReferenceScript != nil {
			return none
		}
		copy := out
		copy.Assets = nil
		for _, asset := range out.Assets {
			if receipt != "" && asset.Unit == receipt {
				a, e2 := cardano.Address(out.Address, "mainnet", true)
				if e2 != nil || a.PaymentKeyHash().String() != actor || !ordinaryValueOutput(out) || out.Quantity(unit).Cmp(big.NewInt(1)) != 0 {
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
	manifest := order.LegacyNamedValue
	buyer, valid := marketOrderNetBuyer(source, inputs, clean, manifest.Offered, nil, map[string]bool{order.Owner: true})
	if !valid || buyer != actor {
		return none
	}
	// One physical buyer output carries exactly the source NFT. This preserves
	// the independent V1/V2 source and destination guards.
	delivery := 0
	for _, out := range clean {
		if q := out.Quantity(unit); q.Sign() != 0 {
			a, e2 := cardano.Address(out.Address, "mainnet", true)
			if e2 != nil || a.PaymentKeyHash().String() != actor || !ordinaryValueOutput(out) || q.Cmp(big.NewInt(1)) != 0 {
				return none
			}
			delivery++
		}
	}
	if delivery != 1 {
		return none
	}
	required := map[string]map[string]*big.Int{}
	paid := map[string]map[string]*big.Int{}
	add := func(target map[string]map[string]*big.Int, address, unit string, q *big.Int) {
		if target[address] == nil {
			target[address] = map[string]*big.Int{}
		}
		if target[address][unit] == nil {
			target[address][unit] = new(big.Int)
		}
		target[address][unit].Add(target[address][unit], q)
	}
	// Refund and price are additive at an aliased owner/payment unit, even when
	// the sum needs more than one ledger output's Word64 capacity.
	add(required, order.Seller, "lovelace", source.Quantity("lovelace"))
	for _, asset := range source.Assets {
		if asset.Unit != unit {
			add(required, order.Seller, asset.Unit, source.Quantity(asset.Unit))
		}
	}
	for _, row := range manifest.Obligations {
		for _, asset := range row.Exact.Assets {
			add(required, cardano.Enterprise(row.Address), asset.Unit, mustMarketQuantity(asset.Quantity))
		}
	}
	for _, out := range clean {
		if _, e2 := cardano.Address(out.Address, "mainnet", true); e2 != nil {
			continue
		}
		address := cardano.Enterprise(out.Address)
		add(paid, address, "lovelace", out.Quantity("lovelace"))
		for _, asset := range out.Assets {
			add(paid, address, asset.Unit, out.Quantity(asset.Unit))
		}
	}
	for address, value := range required {
		for unit, q := range value {
			if paid[address][unit] == nil || paid[address][unit].Cmp(q) < 0 {
				return none
			}
		}
	}
	return SpendEvidence{Action: "buy", Unit: unit, OrderID: manifest.OrderID, Members: append([]cardano.Asset{}, manifest.Offered...), PriceLovelace: "0", PriceAssets: []cardano.Asset{{Unit: order.FliprNative.PaymentPolicy + order.FliprNative.PaymentName, Quantity: order.FliprNative.Quantity.String()}}}
}
