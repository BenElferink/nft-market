package indexer

import (
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"math/big"
)

// marketOrderNetBuyer proves economic acquisition from complete retained Values.
// A buyer's pre-existing fungibles returning as change are not source delivery.
// Consideration in a received unit is debited separately, without an ADA conversion.
// Callers must authenticate every historical input and an empty native mint.
func marketOrderNetBuyer(source cardano.UTxO, inputs []cardano.UTxO, outputs map[uint32]cardano.UTxO, offered, consideration []cardano.Asset, excludedKeys map[string]bool) (string, bool) {
	if len(inputs) == 0 || len(inputs) > 256 || len(outputs) == 0 || len(outputs) > 256 || len(offered) == 0 || len(consideration) > 0 && !validNativeConsideration(consideration) {
		return "", false
	}
	incoming, outgoing := map[string]map[string]*big.Int{}, map[string]map[string]*big.Int{}
	inTotal, outTotal := map[string]*big.Int{}, map[string]*big.Int{}
	add := func(total map[string]*big.Int, unit string, q *big.Int) {
		if total[unit] == nil {
			total[unit] = new(big.Int)
		}
		total[unit].Add(total[unit], q)
	}
	addWallet := func(total map[string]map[string]*big.Int, key, unit string, q *big.Int) {
		if total[key] == nil {
			total[key] = map[string]*big.Int{}
		}
		add(total[key], unit, q)
	}
	seen := map[cardano.Ref]bool{}
	foundSource := false
	for _, in := range inputs {
		if seen[in.Ref] || !fliprNativeValidOutputValue(in) {
			return "", false
		}
		seen[in.Ref] = true
		for _, a := range in.Assets {
			add(inTotal, a.Unit, in.Quantity(a.Unit))
		}
		if in.Ref == source.Ref {
			foundSource = true
			continue
		}
		address, err := cardano.Address(in.Address, "mainnet", true)
		if err != nil {
			return "", false
		}
		for _, a := range in.Assets {
			addWallet(incoming, address.PaymentKeyHash().String(), a.Unit, in.Quantity(a.Unit))
		}
	}
	if !foundSource {
		return "", false
	}
	for _, out := range outputs {
		if !fliprNativeValidOutputValue(out) {
			return "", false
		}
		for _, a := range out.Assets {
			add(outTotal, a.Unit, out.Quantity(a.Unit))
		}
		if out.DatumType == "inline" || out.DatumHash != "" || out.Datum != nil || out.ReferenceScript != nil {
			continue
		}
		address, err := cardano.Address(out.Address, "mainnet", true)
		if err != nil {
			continue
		}
		key := address.PaymentKeyHash().String()
		if excludedKeys[key] {
			continue
		}
		for _, a := range out.Assets {
			addWallet(outgoing, key, a.Unit, out.Quantity(a.Unit))
		}
	}
	if len(inTotal) != len(outTotal) {
		return "", false
	}
	for unit, q := range inTotal {
		if outTotal[unit] == nil || outTotal[unit].Cmp(q) != 0 {
			return "", false
		}
	}
	price := map[string]*big.Int{}
	for _, a := range consideration {
		add(price, a.Unit, mustMarketQuantity(a.Quantity))
	}
	buyer := ""
	for key, value := range outgoing {
		valid := true
		for _, a := range offered {
			quantity := mustMarketQuantity(a.Quantity)
			if quantity == nil || !quantity.IsUint64() || quantity.Sign() <= 0 {
				return "", false
			}
			if value[a.Unit] == nil || value[a.Unit].Cmp(quantity) < 0 {
				valid = false
				break
			}
			acquired := new(big.Int)
			if value[a.Unit] != nil {
				acquired.Set(value[a.Unit])
			}
			if incoming[key][a.Unit] != nil {
				acquired.Sub(acquired, incoming[key][a.Unit])
			}
			if price[a.Unit] != nil {
				acquired.Add(acquired, price[a.Unit])
			}
			if acquired.Cmp(quantity) < 0 {
				valid = false
				break
			}
		}
		if valid {
			if buyer != "" {
				return "", false
			}
			buyer = key
		}
	}
	return buyer, buyer != ""
}
func mustMarketQuantity(raw string) *big.Int {
	q, ok := new(big.Int).SetString(raw, 10)
	if !ok || q.String() != raw {
		return nil
	}
	return q
}
