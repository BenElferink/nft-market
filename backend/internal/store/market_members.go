package store

import (
	"context"
	"encoding/json"
	"sort"
)

// MarketOrderDocument normalizes a producer's typed manifest or a JSON document.
// Protocol authentication belongs to cardano; store cannot import that package.
func MarketOrderDocument(d Document) Document {
	if d["marketOrder"] == nil {
		return nil
	}
	var manifest Document
	if json.Unmarshal(JSON(d["marketOrder"]), &manifest) != nil || String(manifest, "orderId") == "" {
		return nil
	}
	return manifest
}

func normalizeMarketOrder(d Document) {
	if manifest := MarketOrderDocument(d); manifest != nil {
		d["orderId"] = String(manifest, "orderId")
		d["priceScope"] = "order"
	}
}

// MarketDocumentPolicies includes every offered unit and requested exact or
// wildcard policy. It never treats a representative asset as the whole order.
func MarketDocumentPolicies(d Document) []string {
	policies := map[string]bool{}
	add := func(policy string) {
		if len(policy) == 56 && marketNativeUnit.MatchString(policy) {
			policies[policy] = true
		}
	}
	add(String(d, "collectionPolicyId"))
	add(String(d, "policyId"))
	manifest := MarketOrderDocument(d)
	if offered, ok := manifest["offered"].([]any); ok {
		for _, raw := range offered {
			asset, _ := raw.(map[string]any)
			if unit := String(asset, "unit"); len(unit) >= 56 {
				add(unit[:56])
			}
		}
	}
	if rows, ok := manifest["obligations"].([]any); ok {
		for _, raw := range rows {
			row, _ := raw.(map[string]any)
			exact, _ := row["exact"].(map[string]any)
			if assets, ok := exact["assets"].([]any); ok {
				for _, raw := range assets {
					asset, _ := raw.(map[string]any)
					if unit := String(asset, "unit"); len(unit) >= 56 {
						add(unit[:56])
					}
				}
			}
			if wildcards, ok := row["wildcards"].([]any); ok {
				for _, raw := range wildcards {
					wildcard, _ := raw.(map[string]any)
					add(String(wildcard, "policyId"))
				}
			}
		}
	}
	out := make([]string, 0, len(policies))
	for policy := range policies {
		out = append(out, policy)
	}
	sort.Strings(out)
	return out
}

// UpsertSale stores one economic settlement. Membership triggers index traded
// quantities atomically and the existing volume trigger applies the total once.
func UpsertSale(ctx context.Context, q Querier, d Document) error {
	SwapGatewayMedia(d)
	asset, _ := d["asset"].(map[string]any)
	_, err := q.Exec(ctx, `INSERT INTO sales(chain,id,collection_policy_id,unit,sold_at_ms,price_lovelace,body) VALUES('cardano',$1,$2,$3,$4,$5,market_order_price_scope($6::jsonb))
 ON CONFLICT(chain,id) DO UPDATE SET collection_policy_id=EXCLUDED.collection_policy_id,unit=EXCLUDED.unit,sold_at_ms=EXCLUDED.sold_at_ms,price_lovelace=EXCLUDED.price_lovelace,body=EXCLUDED.body`,
		d["id"], d["collectionPolicyId"], String(asset, "unit"), Number(d, "soldAtMs"), d["priceLovelace"], JSON(d))
	return err
}
