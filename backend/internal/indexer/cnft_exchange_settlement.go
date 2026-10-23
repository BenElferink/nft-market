package indexer

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func (e *Engine) cnftExchangeHistoricalEvidence(ctx context.Context, m provider.Match, produced []provider.Match) (SpendEvidence, bool, error) {
	p, err := cardano.MarketProfileForAddress(m.Address, e.Provider.Config.Public.Network)
	if err != nil || p.ID != "cnft-v3-exchanger" {
		return SpendEvidence{}, false, nil
	}
	h, err := e.cnftHistoricalEvidence(ctx, m, produced, true)
	if err != nil || h == nil {
		return SpendEvidence{}, true, err
	}
	return e.cnftExchangeProof(h), true, nil
}

// Redemption proves the complete coupled transaction, then attributes one
// zero-volume owner reward to each original escrow. Counter funds are not sales.
func (e *Engine) cnftExchangeProof(h *cnftHistoryEvidence) SpendEvidence {
	none := SpendEvidence{}
	if h == nil || len(h.Inputs) != len(h.Refs) || len(h.Scripts) < 2 || len(h.Scripts) > 33 || !cnftNativeConserved(h) {
		return none
	}
	var counter *cardano.UTxO
	escrows := []cardano.UTxO{}
	foundSource := false
	for i, id := range h.Refs {
		var u *cardano.UTxO
		for j := range h.Inputs {
			if h.Inputs[j].Ref.String() == id {
				u = &h.Inputs[j]
				break
			}
		}
		if u == nil {
			return none
		}
		redeemer, scripted := h.Scripts[i]
		if !scripted {
			if cnftKey(u.Address) == "" || u.DatumHash != "" || u.Datum != nil || u.DatumType == "inline" || u.ReferenceScript != nil {
				return none
			}
			continue
		}
		raw, err := cardano.Datum(redeemer)
		branch, fields, ok := cardano.Constr(raw)
		if err != nil || !ok || branch != 0 || len(fields) != 0 {
			return none
		}
		if u.ReferenceScript != nil {
			return none
		}
		raw, err = cardano.AuthenticateCNFTSource(*u, "cnft-v3-exchanger", "mainnet")
		if err != nil {
			return none
		}
		d, err := cardano.ParseCNFTExchangerDatum(raw)
		if err != nil {
			return none
		}
		if d.Kind == "counter" {
			if counter != nil {
				return none
			}
			copy := *u
			counter = &copy
		} else {
			escrows = append(escrows, *u)
			foundSource = foundSource || u.Ref == h.Source.Ref
		}
	}
	if counter == nil || !foundSource || len(escrows) < 1 || len(escrows) > 32 || len(escrows)+1 != len(h.Scripts) {
		return none
	}
	actor, err := cardano.FromKeys(h.Actor, "", "mainnet")
	if err != nil {
		return none
	}
	plan, err := cardano.PlanCNFTExchange(*counter, escrows, "mainnet", actor)
	if err != nil || len(plan.Mint) != 1 || len(h.Mints) != 1 || len(h.MintRedeemers) != 1 || !cnftMintAction(h, plan.Mint[0]) {
		return none
	}
	mint := plan.Mint[0]
	if h.Mints[mint.Policy+mint.Name] == nil || h.Mints[mint.Policy+mint.Name].Cmp(mint.Quantity) != 0 {
		return none
	}
	wanted := map[string]cardano.CNFTValue{}
	var continuation *cardano.CNFTOutput
	for _, o := range plan.Outputs {
		if o.DatumCBOR != "" {
			copy := o
			continuation = &copy
			continue
		}
		key := cnftKey(o.Address)
		if wanted[key] == nil {
			wanted[key] = cardano.CNFTValue{}
		}
		cnftAddValue(wanted[key], o.Value)
	}
	if continuation == nil {
		return none
	}
	count := 0
	actual := cnftValuesByKey(h.Outputs)
	for _, u := range h.Outputs {
		if u.Address != counter.Address {
			continue
		}
		count++
		if u.ReferenceScript != nil {
			return none
		}
		raw, err := cardano.AuthenticateCNFTSource(u, "cnft-v3-exchanger", "mainnet")
		if err != nil || !cnftSameData(raw, continuation.Datum) || u.Quantity("lovelace").Cmp(cnftValueAt(continuation.Value, "")) < 0 || len(u.Assets) != len(cnftNativeAssets(continuation.Value)) {
			return none
		}
		for _, a := range u.Assets {
			if u.Quantity(a.Unit).Cmp(cnftValueAt(continuation.Value, a.Unit)) != 0 {
				return none
			}
		}
	}
	if count != 1 {
		return none
	}
	for key, v := range wanted {
		if !cnftCoversValue(actual[key], v) || !cnftCoversNative(cnftNetValue(h, key, false, nil), cnftNativeAssets(v)) {
			return none
		}
	}
	state, err := cardano.CNFTExchangeCounterState(*counter, escrows)
	if err != nil {
		return none
	}
	manifest, err := cardano.CNFTExchangeEscrowManifest(h.Source, false, "")
	if err != nil {
		return none
	}
	q := h.Source.Quantity(state.ActivityUnit)
	if q.Sign() <= 0 {
		return none
	}
	return SpendEvidence{Action: "redeem-activity", OrderID: manifest.OrderID, PriceLovelace: "0", PriceAssets: []cardano.Asset{{Unit: state.RewardUnit, Quantity: q.String()}}}
}
