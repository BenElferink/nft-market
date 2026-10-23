package indexer

import (
	"context"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

// A successful retained two-C1 group authenticates the owner's source waiver.
// Every other input and empty mint remain necessary for raw net attribution.
func (e *Engine) jpgPairedValueHistoricalEvidence(ctx context.Context, match provider.Match, branch uint64, fields int, produced []provider.Match) (SpendEvidence, bool, error) {
	none := SpendEvidence{}
	if branch != 1 || fields != 0 {
		return none, false, nil
	}
	actor, inputs, valid, complete, err := e.jpgV2HistoricalInputs(ctx, match, true)
	if err != nil {
		return none, true, err
	}
	scripts := []cardano.UTxO{}
	for _, input := range inputs {
		if p, er := cardano.MarketProfileForAddress(input.Address, e.Provider.Config.Public.Network); er == nil && p.ID == "jpg-v2-swap" {
			scripts = append(scripts, input)
		}
	}
	if len(scripts) != 2 {
		return none, false, nil
	}
	if !valid || !complete {
		return none, true, nil
	}
	var ask, offer *cardano.UTxO
	for _, source := range scripts {
		copy := source
		if len(source.Assets) == 0 {
			if offer != nil {
				return none, true, nil
			}
			offer = &copy
		} else {
			if ask != nil {
				return none, true, nil
			}
			ask = &copy
		}
	}
	if ask == nil || offer == nil {
		return none, true, nil
	}
	parsed, er := cardano.ParseJPGPairedSource(*ask, e.Provider.Config.Public.Network)
	if er != nil || parsed.Manifest.MakerAuthority != actor {
		return none, true, nil
	}
	outputs, ok := externalOutputMap(match, produced)
	if !ok {
		return none, true, nil
	}
	fee, err := e.marketHistoricalFee(ctx, match)
	if err != nil || fee == nil {
		return none, true, err
	}
	proof := e.jpgPairedValueSaleEvidence(*ask, *offer, actor, inputs, outputs, fee)
	if (proof.Action == "accept" || proof.Action == "accept-unpriced") && match.UTxO().Ref == ask.Ref {
		return SpendEvidence{Action: "offer-source", OrderID: parsed.Manifest.OrderID, Unit: ask.Assets[0].Unit}, true, nil
	}
	return proof, true, nil
}

func (e *Engine) jpgPairedValueSaleEvidence(ask, offer cardano.UTxO, actor string, inputs []cardano.UTxO, outputs map[uint32]cardano.UTxO, fee *big.Int) SpendEvidence {
	none := SpendEvidence{}
	a, err := cardano.ParseJPGPairedSource(ask, e.Provider.Config.Public.Network)
	if err != nil || a.Manifest.MakerAuthority != actor {
		return none
	}
	proof := e.jpgValueOfferSaleEvidence(offer, 1, 0, outputs, inputs, fee, ask)
	if proof.Action != "accept" && proof.Action != "accept-unpriced" {
		return none
	}
	remaining := map[string]*big.Int{}
	for _, asset := range ask.Assets {
		remaining[asset.Unit] = new(big.Int).Set(ask.Quantity(asset.Unit))
	}
	for _, member := range proof.Members {
		if remaining[member.Unit] != nil {
			remaining[member.Unit].Sub(remaining[member.Unit], mustMarketQuantity(member.Quantity))
			if remaining[member.Unit].Sign() < 0 {
				remaining[member.Unit].SetInt64(0)
			}
		}
	}
	exactRefund, paddedRefunds := false, 0
	for _, out := range outputs {
		if out.Address != a.Manifest.RefundAddress || !ordinaryValueOutput(out) || out.Quantity("lovelace").Cmp(ask.Quantity("lovelace")) < 0 {
			continue
		}
		exact := true
		positive := 0
		for unit, q := range remaining {
			if q.Sign() > 0 {
				positive++
			}
			if out.Quantity(unit).Cmp(q) != 0 {
				exact = false
			}
		}
		if len(out.Assets) != positive {
			exact = false
		}
		if exact {
			if out.Quantity("lovelace").Cmp(ask.Quantity("lovelace")) == 0 {
				// Equivalent exact outputs establish the same complete source
				// refund. Distinct seller proceeds and change are not refunds.
				exactRefund = true
			} else {
				paddedRefunds++
			}
		}
	}
	if !exactRefund && paddedRefunds != 1 {
		return none
	}
	return proof
}
