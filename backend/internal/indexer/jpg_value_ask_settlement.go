package indexer

import (
	"context"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func (e *Engine) jpgValueAskHistoricalEvidence(ctx context.Context, m provider.Match, branch uint64, fieldCount int, produced []provider.Match) (SpendEvidence, error) {
	none := SpendEvidence{}
	_, inputs, _, complete, err := e.jpgV2HistoricalInputs(ctx, m, true)
	if err != nil || !complete {
		return none, err
	}
	var source *cardano.UTxO
	scripts := 0
	for i, input := range inputs {
		if _, err := cardano.Address(input.Address, e.Provider.Config.Public.Network, true); err == nil {
			continue
		}
		scripts++
		if input.Ref == m.UTxO().Ref {
			source = &inputs[i]
		}
	}
	if scripts != 1 || source == nil {
		return none, nil
	}
	outputs, valid := externalOutputMap(m, produced)
	if !valid {
		return none, nil
	}
	proof := e.jpgValueAskSaleEvidence(*source, branch, fieldCount, outputs)
	if proof.Action == "" {
		return proof, nil
	}
	ask, err := cardano.ParseJPGValueAsk(*source, e.Provider.Config.Public.Network)
	if err != nil {
		return none, nil
	}
	excluded := map[string]bool{ask.Owner: true}
	for _, p := range ask.Payouts {
		if a, e := cardano.Address(p.Address, "mainnet", true); e == nil {
			excluded[a.PaymentKeyHash().String()] = true
		}
	}
	if _, valid := marketOrderNetBuyer(*source, inputs, outputs, []cardano.Asset{{Unit: ask.Unit, Quantity: "1"}}, ask.PriceAssets, excluded); !valid {
		return none, nil
	}
	return proof, nil
}

// JPG Accept authenticates recipient obligations, not buyer delivery or escrow
// return. Reconstruct all three, including same-address obligation sums.
func (e *Engine) jpgValueAskSaleEvidence(input cardano.UTxO, branch uint64, fieldCount int, outputs map[uint32]cardano.UTxO) SpendEvidence {
	none := SpendEvidence{}
	if branch != 1 || fieldCount != 0 {
		return none
	}
	ask, err := cardano.ParseJPGValueAsk(input, e.Provider.Config.Public.Network)
	if err != nil || e.isFeeReceiptPolicy(ask.Unit[:56]) {
		return none
	}
	for _, a := range ask.PriceAssets {
		if e.isFeeReceiptPolicy(a.Unit[:56]) {
			return none
		}
	}
	buyer := ""
	for _, out := range outputs {
		if !fliprNativeValidOutputValue(out) {
			return none
		}
		if out.Quantity(ask.Unit).Sign() != 0 {
			if buyer != "" || out.Quantity(ask.Unit).Cmp(big.NewInt(1)) != 0 || out.DatumHash != "" || out.Datum != nil || out.DatumType != "" && out.DatumType != "none" || out.ReferenceScript != nil {
				return none
			}
			if _, err := cardano.Address(out.Address, "mainnet", true); err != nil || SameWallet(out.Address, ask.RefundAddress) {
				return none
			}
			buyer = out.Address
		}
	}
	if buyer == "" {
		return none
	}
	for _, p := range ask.Payouts {
		if SameWallet(p.Address, buyer) {
			return none
		}
	}
	wanted, paid := map[string]map[string]*big.Int{}, map[string]map[string]*big.Int{}
	add := func(into map[string]map[string]*big.Int, address, unit string, q *big.Int) {
		if into[address] == nil {
			into[address] = map[string]*big.Int{}
		}
		if into[address][unit] == nil {
			into[address][unit] = new(big.Int)
		}
		into[address][unit].Add(into[address][unit], q)
	}
	for _, p := range ask.Payouts {
		add(wanted, p.Address, "", p.Lovelace)
		for _, a := range p.Assets {
			q, _ := new(big.Int).SetString(a.Quantity, 10)
			add(wanted, p.Address, a.Unit, q)
		}
	}
	add(wanted, ask.RefundAddress, "", ask.SourceLovelace)
	for _, out := range outputs {
		if wanted[out.Address] == nil || out.DatumType == "inline" || out.ReferenceScript != nil {
			continue
		}
		add(paid, out.Address, "", out.Quantity("lovelace"))
		for _, a := range out.Assets {
			q, _ := new(big.Int).SetString(a.Quantity, 10)
			add(paid, out.Address, a.Unit, q)
		}
	}
	for address, value := range wanted {
		for unit, q := range value {
			if q.Sign() > 0 && (paid[address] == nil || paid[address][unit] == nil || paid[address][unit].Cmp(q) < 0) {
				return none
			}
		}
	}
	orderID, err := cardano.CanonicalMarketOrderID("jpg-v2-swap", input.Ref)
	if err != nil {
		return none
	}
	return SpendEvidence{Action: "buy", Unit: ask.Unit, OrderID: orderID, Members: []cardano.Asset{{Unit: ask.Unit, Quantity: "1"}}, PriceLovelace: ask.Price.String(), PriceAssets: append([]cardano.Asset(nil), ask.PriceAssets...)}
}
