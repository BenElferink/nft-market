package store

import (
	"encoding/json"
	"fmt"
	"math/big"
)

// A target projection is presentation, never an ask or evidence of global
// supply. The original manifest remains on the offer that requested the unit.
func rawOfferTargetStub(unit string, offers []Document) Document {
	if !marketNativeUnit.MatchString(unit) {
		return nil
	}
	type ref struct {
		TxHash string `json:"txHash"`
		Index  uint32 `json:"index"`
	}
	for _, offer := range offers {
		m := MarketOrderDocument(offer)
		if m == nil || String(m, "network") != "mainnet" || String(m, "profile") != String(offer, "marketProfile") {
			continue
		}
		source, _ := m["source"].(map[string]any)
		var original, shown ref
		if json.Unmarshal(JSON(source["ref"]), &original) != nil || json.Unmarshal(JSON(offer["utxo"]), &shown) != nil || original != shown || len(original.TxHash) != 64 || original.Index > 65535 || String(source, "address") != String(offer, "marketAddress") {
			continue
		}
		if String(m, "orderId") != fmt.Sprintf("%s:%s#%d", String(m, "profile"), original.TxHash, original.Index) {
			continue
		}
		requested := false
		obligations, _ := m["obligations"].([]any)
		positive := func(raw any) bool {
			s, ok := raw.(string)
			if !ok || len(s) > 24 {
				return false
			}
			q, ok := new(big.Int).SetString(s, 10)
			return ok && q.Sign() > 0 && q.String() == s && q.Cmp(new(big.Int).Mul(new(big.Int).SetUint64(^uint64(0)), big.NewInt(256))) <= 0
		}
		for _, raw := range obligations {
			p, _ := raw.(map[string]any)
			exact, _ := p["exact"].(map[string]any)
			assets, _ := exact["assets"].([]any)
			for _, raw := range assets {
				asset, _ := raw.(map[string]any)
				requested = requested || String(asset, "unit") == unit && positive(asset["quantity"])
			}
			wildcards, _ := p["wildcards"].([]any)
			for _, raw := range wildcards {
				wildcard, _ := raw.(map[string]any)
				requested = requested || String(wildcard, "policyId") == unit[:56] && positive(wildcard["quantity"])
			}
		}
		if !requested {
			continue
		}
		stub := Stub(Document{"unit": unit, "name": "Native offer target", "image": ""})
		delete(stub["asset"].(Document), "quantity")
		return stub
	}
	return nil
}
