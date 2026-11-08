package store

import "context"

// ResolveAssets resolves favorites/cart in four set-based reads, independent of
// batch length. Select the same cheapest listing / latest sale as AssetPage.
func (db *DB) ResolveAssets(ctx context.Context, units []string) (Document, error) {
	assets, err := db.Documents(ctx, `SELECT body FROM assets WHERE chain='cardano' AND unit=ANY($1::text[])`, units)
	if err != nil {
		return nil, err
	}
	asks, err := db.Documents(ctx, `SELECT DISTINCT ON (unit) body FROM (SELECT f.* FROM market_listing_assets f LEFT JOIN assets a ON a.chain=f.chain AND a.unit=f.unit WHERE f.chain='cardano' AND f.unit=ANY($1::text[]) AND `+catalogueResolvableCardSQL+`) eligible ORDER BY unit,`+listingPriceRankSQL+`,price_num,id`, units)
	if err != nil {
		return nil, err
	}
	sales, err := db.Documents(ctx, `SELECT DISTINCT ON (unit) body FROM (SELECT f.* FROM market_sale_assets f LEFT JOIN assets a ON a.chain=f.chain AND a.unit=f.unit WHERE f.chain='cardano' AND f.unit=ANY($1::text[]) AND `+catalogueResolvableCardSQL+`) eligible ORDER BY unit,sold_at_ms DESC,id`, units)
	if err != nil {
		return nil, err
	}
	byAsset, byAsk, bySale := map[string]Document{}, map[string]Document{}, map[string]Document{}
	for _, a := range assets {
		byAsset[String(a, "unit")] = a
	}
	for _, a := range asks {
		asset, _ := a["asset"].(map[string]any)
		byAsk[String(asset, "unit")] = a
	}
	for _, a := range sales {
		asset, _ := a["asset"].(map[string]any)
		bySale[String(asset, "unit")] = a
	}
	listings, policies := []Document{}, []string{}
	for _, unit := range units {
		a, listing := byAsset[unit], byAsk[unit]
		if listing != nil && a != nil {
			for _, key := range []string{"name", "image", "files", "description", "traits", "metadata"} {
				if value := a[key]; value != nil {
					listing[key] = value
				}
			}
			if ref, ok := listing["asset"].(map[string]any); ok && MarketOrderDocument(listing) == nil {
				ref["quantity"] = a["quantity"]
			}
		} else if listing == nil && catalogueNFT(unit, a) {
			listing = Stub(a)
		} else if listing == nil && bySale[unit] != nil {
			sale := bySale[unit]
			listing = Document{"id": "asset:" + unit, "venue": "aggro", "chain": "cardano", "utxo": Document{"txHash": zeroHash, "index": 0}, "asset": sale["asset"], "name": sale["name"], "image": sale["image"], "priceLovelace": "0", "seller": "", "collectionPolicyId": unit[:56]}
		}
		if listing != nil {
			listings = append(listings, listing)
			policies = append(policies, unit[:56])
		}
	}
	collections, err := db.CollectionBatch(ctx, policies)
	return Document{"listings": listings, "collections": collections}, err
}

const zeroHash = "0000000000000000000000000000000000000000000000000000000000000000"
