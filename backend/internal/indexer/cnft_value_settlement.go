package indexer

import (
	"context"
	"encoding/hex"
	"math/big"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/registry"
)

// Exact raw Value settlement uses the source branch and complete retained
// inputs. A compatibility ask/offer label is never commercial authority.
func (e *Engine) cnftValueHistoricalEvidence(ctx context.Context, m provider.Match, produced []provider.Match) (SpendEvidence, bool, error) {
	none := SpendEvidence{}
	profile, err := cardano.MarketProfileForAddress(m.Address, e.Provider.Config.Public.Network)
	if err != nil || profile.ID != "cnft-v1" && profile.ID != "cnft-v2" && profile.ID != "cnft-v3-direct" {
		return none, false, nil
	}
	h, err := e.cnftHistoricalEvidence(ctx, m, produced, true)
	if err != nil || h == nil {
		return none, true, err
	}
	return e.cnftValueProof(h, profile.ID), true, nil
}
func cnftValuesByKey(outputs []cardano.UTxO) map[string]cardano.CNFTValue {
	result := map[string]cardano.CNFTValue{}
	for _, u := range outputs {
		if u.DatumHash != "" || u.Datum != nil || u.DatumType == "inline" || u.ReferenceScript != nil {
			continue
		}
		key := cnftKey(u.Address)
		if key == "" {
			continue
		}
		v, err := cardano.CNFTSourceValue(u)
		if err != nil {
			continue
		}
		if result[key] == nil {
			result[key] = cardano.CNFTValue{}
		}
		cnftAddValue(result[key], v)
	}
	return result
}
func cnftValueAt(v cardano.CNFTValue, unit string) *big.Int {
	if v[unit] != nil {
		return new(big.Int).Set(v[unit])
	}
	return new(big.Int)
}
func cnftNetValue(h *cnftHistoryEvidence, key string, originalOwner bool, adjust cardano.CNFTValue) cardano.CNFTValue {
	outputs := cnftValuesByKey(h.Outputs)
	result := cardano.CNFTValue{}
	cnftAddValue(result, outputs[key])
	for _, u := range h.Inputs {
		if u.Ref == h.Source.Ref && !originalOwner {
			continue
		}
		inputKey := cnftKey(u.Address)
		if u.Ref == h.Source.Ref && originalOwner {
			inputKey = key
		}
		if inputKey != key {
			continue
		}
		for _, a := range u.Assets {
			if result[a.Unit] == nil {
				result[a.Unit] = new(big.Int)
			}
			result[a.Unit].Sub(result[a.Unit], u.Quantity(a.Unit))
		}
	}
	cnftAddValue(result, adjust)
	return result
}
func cnftNativeAssets(v cardano.CNFTValue) []cardano.Asset {
	_, assets := cardano.CNFTValueAssets(v)
	return assets
}
func cnftCoversNative(actual cardano.CNFTValue, wanted []cardano.Asset) bool {
	for _, a := range wanted {
		q, ok := new(big.Int).SetString(a.Quantity, 10)
		if !ok || q.Sign() <= 0 || cnftValueAt(actual, a.Unit).Cmp(q) < 0 {
			return false
		}
	}
	return true
}
func (e *Engine) cnftValueMintSet(h *cnftHistoryEvidence, p *cardano.CNFTPlan) bool {
	expected := map[string]*big.Int{}
	for _, m := range p.Mint {
		expected[m.Policy+m.Name] = m.Quantity
		if !cnftMintAction(h, m) {
			return false
		}
	}
	if len(h.MintRedeemers) != len(p.Mint) {
		return false
	}
	keys := registry.FeeAuthorizationKeys("mainnet")
	if r := e.Provider.Config.Public.Release; r != nil && r.ServiceFeeVersion == "holder-v1" {
		keys = append(keys, r.FeeAuthorizationKeyHash)
	}
	for unit, q := range h.Mints {
		if want := expected[unit]; want != nil {
			if want.Cmp(q) != 0 {
				return false
			}
			continue
		}
		receipt := false
		for _, key := range keys {
			r, err := cardano.NewLegacyFeeReceipt(key, h.Source.Ref)
			if err == nil && r.Unit == unit && q.Cmp(big.NewInt(1)) == 0 && p.Action == "buy" {
				receipt = true
				break
			}
		}
		if !receipt {
			return false
		}
	}
	return true
}
func cnftNativeConserved(h *cnftHistoryEvidence) bool {
	in, out := cardano.CNFTValue{}, cardano.CNFTValue{}
	for _, u := range h.Inputs {
		v, err := cardano.CNFTSourceValue(u)
		if err != nil {
			return false
		}
		cnftAddValue(in, v)
	}
	for unit, q := range h.Mints {
		if in[unit] == nil {
			in[unit] = new(big.Int)
		}
		in[unit].Add(in[unit], q)
		if in[unit].Sign() < 0 {
			return false
		}
	}
	for _, u := range h.Outputs {
		v, err := cardano.CNFTSourceValue(u)
		if err != nil {
			return false
		}
		cnftAddValue(out, v)
	}
	for unit, q := range in {
		if unit != "" && q.Sign() != 0 && (out[unit] == nil || out[unit].Cmp(q) != 0) {
			return false
		}
	}
	for unit, q := range out {
		if unit != "" && q.Sign() != 0 && (in[unit] == nil || in[unit].Cmp(q) != 0) {
			return false
		}
	}
	return true
}
func cnftValuePaid(h *cnftHistoryEvidence, p *cardano.CNFTPlan) bool {
	wanted := map[string]cardano.CNFTValue{}
	escrows := map[string]cardano.CNFTOutput{}
	actual := cnftValuesByKey(h.Outputs)
	for i, o := range p.Outputs {
		if o.DatumCBOR != "" {
			raw, err := cardano.Datum(o.DatumCBOR)
			if err != nil {
				return false
			}
			d, err := cardano.ParseCNFTExchangerDatum(raw)
			if err != nil || d.Kind != "escrow" || escrows[d.Owner].Address != "" {
				return false
			}
			escrows[d.Owner] = o
			continue
		}
		key := cnftKey(o.Address)
		if key == "" {
			return false
		}
		if wanted[key] == nil {
			wanted[key] = cardano.CNFTValue{}
		}
		cnftAddValue(wanted[key], o.Value)
		if i < p.ExactPayoutCount {
			if i >= len(h.Outputs) {
				return false
			}
			a := h.Outputs[i]
			if a.Address != o.Address || a.DatumHash != "" || a.Datum != nil || len(a.Assets) != 0 || a.Quantity("lovelace").Cmp(o.Value[""]) != 0 {
				return false
			}
		}
	}
	for key, v := range wanted {
		if !cnftCoversValue(actual[key], v) {
			return false
		}
	}
	for _, u := range h.Outputs {
		if u.Address != cnftScriptAddressForIndexer(cardano.CNFTExchangerHash) {
			continue
		}
		raw, err := cardano.AuthenticatedDatum(u)
		if err != nil {
			return false
		}
		d, err := cardano.ParseCNFTExchangerDatum(raw)
		if err != nil || d.Kind != "escrow" {
			return false
		}
		o, ok := escrows[d.Owner]
		if !ok || u.Quantity("lovelace").Cmp(o.Value[""]) < 0 || len(u.Assets) != len(cnftNativeAssets(o.Value)) {
			return false
		}
		for _, asset := range u.Assets {
			if u.Quantity(asset.Unit).Cmp(cnftValueAt(o.Value, asset.Unit)) != 0 {
				return false
			}
		}
		delete(escrows, d.Owner)
	}
	return len(escrows) == 0 && cnftNativeConserved(h)
}
func (e *Engine) cnftValueProof(h *cnftHistoryEvidence, profile string) SpendEvidence {
	none := SpendEvidence{}
	if h == nil || len(h.Inputs) != len(h.Refs) || len(h.Scripts) != 1 {
		return none
	}
	o, err := cardano.DecodeCNFTOrder(h.Source, profile, "mainnet")
	if err != nil {
		return none
	}
	actor, err := cardano.FromKeys(h.Actor, "", "mainnet")
	if err != nil {
		return none
	}
	sourceIndex := -1
	for i, r := range h.Refs {
		if r == h.Source.Ref.String() {
			sourceIndex = i
			break
		}
	}
	redeemer, err := cardano.Datum(h.Scripts[sourceIndex])
	branch, fields, ok := cardano.Constr(redeemer)
	if sourceIndex < 0 || err != nil || !ok {
		return none
	}
	if branch == 2 || branch == 3 {
		return e.cnftDirectCloseProof(h, o, branch, fields)
	}
	if branch != 1 || o.Owner == h.Actor {
		return none
	}
	manifest, err := cardano.CNFTValueManifest(h.Source, o, nil, "")
	if err != nil {
		return none
	}
	var p *cardano.CNFTPlan
	var members, priceAssets []cardano.Asset
	price := new(big.Int)
	action := "buy"
	if o.Legacy != nil {
		if len(fields) != 0 {
			return none
		}
		net := cnftNetValue(h, h.Actor, false, nil)
		selected := []cardano.Asset{}
		for _, a := range h.Source.Assets {
			q := cnftValueAt(net, a.Unit)
			if !e.isFeeReceiptPolicy(a.Unit[:56]) && q.Sign() > 0 && q.Cmp(h.Source.Quantity(a.Unit)) <= 0 {
				selected = append(selected, cardano.Asset{Unit: a.Unit, Quantity: q.String()})
			}
		}
		sort.Slice(selected, func(i, j int) bool { return selected[i].Unit < selected[j].Unit })
		if len(selected) == 0 {
			return none
		}
		p, err = cardano.PlanCNFTLegacySpend(h.Source, profile, "mainnet", actor, "buy", "", selected)
		members = selected
		price.Set(o.Legacy.Price)
	} else if o.Direct != nil {
		if len(fields) != 1 {
			return none
		}
		rows, ok := fields[0].([]any)
		if !ok || len(rows) < 1 || len(rows) > 80 {
			return none
		}
		b, f, ok := cardano.Constr(rows[0])
		if !ok || b != 0 || len(f) != 2 {
			return none
		}
		key, ok := f[0].([]byte)
		if !ok || hex.EncodeToString(key) != h.Actor {
			return none
		}
		delivery, err := cardano.ParseCNFTValue(f[1])
		if err != nil {
			return none
		}
		selected := cnftNativeAssets(delivery)
		for _, kind := range []string{"buy", "accept"} {
			candidate, e := cardano.PlanCNFTDirectSpend(h.Source, "mainnet", actor, kind, "", cnftSlotMilliseconds(h.Validity.InvalidBefore), cnftSlotMilliseconds(h.Validity.InvalidAfter), selected)
			if e == nil && cnftSameData(redeemer, candidate.Redeemer) {
				if p != nil {
					return none
				}
				p = candidate
			}
		}
		if p == nil {
			return none
		}
		adjust := cardano.CNFTValue{}
		if p.Action == "buy" {
			members = selected
			for _, row := range o.Direct.Payouts {
				price.Add(price, cnftValueAt(row.Value, ""))
				if row.Key != h.Actor {
					cnftAddValue(adjust, row.Value)
				}
			}
			total := cardano.CNFTValue{}
			for _, row := range o.Direct.Payouts {
				cnftAddValue(total, row.Value)
			}
			priceAssets = cnftNativeAssets(total)
			if !cnftCoversNative(cnftNetValue(h, h.Actor, false, adjust), members) {
				return none
			}
		} else {
			action = "accept"
			price.Set(cnftValueAt(delivery, ""))
			priceAssets = selected
			wanted := cardano.CNFTValue{}
			for _, row := range o.Direct.Payouts {
				if row.Key == o.Owner {
					cnftAddValue(wanted, row.Value)
				}
			}
			members = cnftNativeAssets(wanted)
			for _, row := range p.SourceTransfers {
				if row.Key != o.Owner {
					cnftAddValue(adjust, row.Value)
				}
			}
			if !cnftCoversNative(cnftNetValue(h, o.Owner, true, adjust), members) {
				return none
			}
		}
	} else {
		return none
	}
	if err != nil || p == nil || len(members) == 0 || !e.cnftValueMintSet(h, p) || !cnftValuePaid(h, p) || price.Sign() == 0 && !validNativeConsideration(priceAssets) {
		return none
	}
	for _, a := range append(append([]cardano.Asset{}, members...), priceAssets...) {
		if len(a.Unit) < 56 || e.isFeeReceiptPolicy(a.Unit[:56]) {
			return none
		}
	}
	if len(priceAssets) == 0 {
		priceAssets = nil
	}
	return SpendEvidence{Action: action, OrderID: manifest.OrderID, Members: members, Unit: members[0].Unit, PriceLovelace: price.String(), PriceAssets: priceAssets}
}
