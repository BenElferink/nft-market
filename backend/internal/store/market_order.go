package store

import (
	"math/big"
	"regexp"
)

// ADA, native-priced and recovery-only rows have distinct ranking domains.
// A raw native quantity or a recovery placeholder never becomes an ADA floor.
const listingPriceRankSQL = `CASE WHEN body->>'recoveryOnly'='true' THEN 2 WHEN body->>'priceScope'='order' THEN 3 WHEN body ? 'nativePrice' OR body ? 'priceAssets' THEN 1 WHEN price_num>0 THEN 0 ELSE 3 END`

var marketNativeUnit = regexp.MustCompile(`^[a-f0-9]{56}([a-f0-9]{2}){0,32}$`)

func marketDocumentListed(d Document) bool {
	if String(d, "seller") == "" {
		return false
	}
	if recovery, ok := d["recoveryOnly"].(bool); ok && recovery {
		return true
	}
	if manifest := MarketOrderDocument(d); manifest != nil {
		if String(d, "marketProfile") == "cnft-v3-auction" && d["auction"] != nil {
			offered, ok := manifest["offered"].([]any)
			return ok && len(offered) > 0
		}
		rows, ok := manifest["obligations"].([]any)
		return ok && len(rows) > 0
	}
	if native, ok := d["nativePrice"].(map[string]any); ok && String(native, "policyId") != "" {
		n, valid := new(big.Int).SetString(String(native, "quantity"), 10)
		return valid && n.Sign() > 0
	}
	if assets, ok := d["priceAssets"].([]any); ok && len(assets) > 0 && len(assets) <= 256 {
		seen := map[string]bool{}
		for _, raw := range assets {
			a, ok := raw.(map[string]any)
			if !ok {
				return false
			}
			unit := String(a, "unit")
			n, valid := new(big.Int).SetString(String(a, "quantity"), 10)
			if !marketNativeUnit.MatchString(unit) || !valid || n.Sign() <= 0 || seen[unit] {
				return false
			}
			seen[unit] = true
		}
		return true
	}
	n, valid := new(big.Int).SetString(String(d, "priceLovelace"), 10)
	return valid && n.Sign() > 0
}
