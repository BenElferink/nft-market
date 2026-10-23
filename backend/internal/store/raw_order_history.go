package store

import (
	"context"
	"encoding/json"
	"fmt"
)

// Historical raw order access is indexed and presentation-only. Existing
// offered/requested memberships are sufficient; no traded NFT rows are added.
func (db *DB) rawOrderHistoryStub(ctx context.Context, unit string) (Document, error) {
	events, err := db.Documents(ctx, `SELECT a.body FROM (SELECT DISTINCT activity_id FROM activity_members WHERE chain='cardano' AND unit=$1 AND role IN ('offered','requested','traded') ORDER BY activity_id LIMIT 32) m JOIN activity a ON a.chain='cardano' AND a.id=m.activity_id WHERE jsonb_typeof(a.body->'marketOrder')='object' ORDER BY a.at_ms DESC,a.id LIMIT 32`, unit)
	if err != nil {
		return nil, err
	}
	for _, event := range events {
		m := MarketOrderDocument(event)
		if m == nil || String(m, "network") != "mainnet" {
			continue
		}
		source, _ := m["source"].(map[string]any)
		var ref struct {
			TxHash string `json:"txHash"`
			Index  uint32 `json:"index"`
		}
		if json.Unmarshal(JSON(source["ref"]), &ref) != nil || len(ref.TxHash) != 64 || ref.Index > 65535 || String(m, "orderId") != fmt.Sprintf("%s:%s#%d", String(m, "profile"), ref.TxHash, ref.Index) {
			continue
		}
		return Stub(Document{"unit": unit, "name": "Recorded native order", "image": ""}), nil
	}
	return nil, nil
}
