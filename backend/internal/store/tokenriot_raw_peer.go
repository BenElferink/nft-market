package store

import (
	"context"
	"encoding/json"
	"fmt"
)

// Source memberships, rather than a fabricated requested NFT, locate native
// Offerings whose authentic counterpart contains only ADA.
func (db *DB) tokenRiotRawPeerOffers(ctx context.Context, unit string) ([]Document, error) {
	return db.Documents(ctx, `SELECT o.body FROM market_order_members m JOIN offers o ON o.chain=m.chain AND o.id=m.document_id WHERE m.chain='cardano' AND m.unit=$1 AND m.document_kind='offers' AND m.role='offered' AND o.body->>'marketProfile'='tokenriot-market' AND jsonb_typeof(o.body->'targetSourceOrder')='object' ORDER BY o.amount_lovelace::numeric DESC,o.id LIMIT 100`, unit)
}
func tokenRiotRawPeerStub(unit string, offers []Document) Document {
	if !marketNativeUnit.MatchString(unit) {
		return nil
	}
	type ref struct {
		TxHash string `json:"txHash"`
		Index  uint32 `json:"index"`
	}
	for _, offer := range offers {
		m := MarketOrderDocument(offer)
		p := MarketOrderDocument(Document{"marketOrder": offer["targetSourceOrder"]})
		if m == nil || p == nil || String(m, "profile") != "tokenriot-market" || String(offer, "marketProfile") != "tokenriot-market" || String(p, "profile") != "tokenriot-market" || String(m, "network") != "mainnet" || String(p, "network") != "mainnet" {
			continue
		}
		source, _ := m["source"].(map[string]any)
		peer, _ := p["source"].(map[string]any)
		var original, shown, target, bound ref
		if json.Unmarshal(JSON(source["ref"]), &original) != nil || json.Unmarshal(JSON(offer["utxo"]), &shown) != nil || original != shown || len(original.TxHash) != 64 || original.Index > 65535 || json.Unmarshal(JSON(peer["ref"]), &target) != nil || json.Unmarshal(JSON(offer["targetListing"]), &bound) != nil || target != bound || len(target.TxHash) != 64 || target.Index > 65535 || String(source, "address") != String(offer, "marketAddress") || String(peer, "address") != String(source, "address") || String(m, "orderId") != fmt.Sprintf("tokenriot-market:%s#%d", original.TxHash, original.Index) || String(p, "orderId") != fmt.Sprintf("tokenriot-market:%s#%d", target.TxHash, target.Index) {
			continue
		}
		offered, _ := m["offered"].([]any)
		for _, raw := range offered {
			a, _ := raw.(map[string]any)
			if String(a, "unit") == unit {
				stub := Stub(Document{"unit": unit, "name": "Native Token Riot Offering", "image": ""})
				return stub
			}
		}
	}
	return nil
}
