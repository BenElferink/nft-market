package store

import (
	"context"
	"sort"
	"time"
)

// BrowseOptions are validated at the HTTP boundary. Ordering is still selected
// from fixed SQL fragments here; no caller-supplied SQL is interpolated.
type BrowseOptions struct {
	Query, Policy, Sort, Direction, Venue, View string
	Traits                                      []Document
	Limit, Offset                               int
}

func (db *DB) BrowseCollections(ctx context.Context, after string, o BrowseOptions) ([]Document, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	order := "COALESCE(volume_lovelace,'0')::numeric"
	switch o.Sort {
	case "title":
		order = "lower(title)"
	case "floor":
		order = "COALESCE(floor_lovelace,'0')::numeric"
	}
	dir := "DESC"
	if o.Direction == "asc" {
		dir = "ASC"
	}
	return db.Documents(ctx, `SELECT `+collectionBodySQL("body", "policy_locked")+` - ARRAY['catalogWindow','catalogEtag'] FROM collections
	 WHERE chain='cardano' AND COALESCE(nft_count,0)>0 AND policy_id>$1
	 AND ($2='' OR strpos(lower(title),$2)>0 OR strpos(lower(description),$2)>0 OR strpos(policy_id,$2)>0)
	 AND ($3='all' OR ($3='locked' AND `+CollectionPolicyLockedSQL("body", "policy_locked")+` IS TRUE) OR ($3='open' AND `+CollectionPolicyLockedSQL("body", "policy_locked")+` IS FALSE))
	 ORDER BY `+order+` `+dir+`,lower(title),policy_id LIMIT $4 OFFSET $5`, after, o.Query, o.Policy, o.Limit, o.Offset)
}

// Materialize effective public rows before filtering/paging, including unlisted
// NFTs and listing-only assets. Catalog supply/metadata take precedence over asks.
const browseAssetRows = `WITH rows AS (
 SELECT a.unit, a.asset_name,
 CASE WHEN l.id IS NULL THEN
   jsonb_build_object('id','asset:'||a.unit,'venue','aggro','chain','cardano',
    'utxo',jsonb_build_object('txHash',repeat('0',64),'index',0),
    'asset',jsonb_build_object('unit',a.unit,'policyId',a.policy_id,'assetName',a.asset_name,'quantity',a.quantity),
    'name',COALESCE(NULLIF(a.body->>'name',''),a.asset_name),'image',COALESCE(a.body->>'image',''),
    'priceLovelace','0','seller','','collectionPolicyId',a.policy_id)
    || jsonb_strip_nulls(jsonb_build_object('files',a.body->'files','description',a.body->'description','traits',a.body->'traits')) || CASE WHEN a.body ? 'metadata' THEN jsonb_build_object('metadata',a.body->'metadata') ELSE '{}'::jsonb END
 ELSE l.body || jsonb_strip_nulls(jsonb_build_object('name',a.body->>'name','image',a.body->>'image',
    'files',a.body->'files','description',a.body->'description','traits',a.body->'traits')) || CASE WHEN a.body ? 'metadata' THEN jsonb_build_object('metadata',a.body->'metadata') ELSE '{}'::jsonb END
    || CASE WHEN l.body ? 'marketOrder' THEN '{}'::jsonb ELSE jsonb_build_object('asset',(l.body->'asset')||jsonb_build_object('quantity',a.quantity)) END END AS body,
 COALESCE(l.price_num,0) AS price,
 (l.id IS NOT NULL AND (l.price_num>0 OR l.body ? 'nativePrice' OR l.body ? 'priceAssets' OR l.body ? 'marketOrder' OR l.body->>'recoveryOnly'='true') AND l.seller<>'') AS listed
 FROM assets a LEFT JOIN market_listing_assets l ON l.chain=a.chain AND l.unit=a.unit
 WHERE a.chain='cardano' AND a.policy_id=$1 AND a.quantity='1'
 AND left(lower(a.asset_name),8) NOT IN ('000643b0','0014df10','001bc280')
 UNION ALL
 SELECT l.unit,l.body->'asset'->>'assetName',l.body,l.price_num,((l.price_num>0 OR l.body ? 'nativePrice' OR l.body ? 'priceAssets' OR l.body->>'recoveryOnly'='true') AND l.seller<>'')
 FROM listings l WHERE l.chain='cardano' AND l.collection_policy_id=$1 AND NOT(l.body ? 'marketOrder')
 AND l.body->'asset'->>'quantity'='1'
 AND left(lower(l.body->'asset'->>'assetName'),8) NOT IN ('000643b0','0014df10','001bc280')
 AND NOT EXISTS(SELECT 1 FROM assets a WHERE a.chain=l.chain AND a.unit=l.unit)
) `

func (db *DB) BrowseDesk(ctx context.Context, policy string, o BrowseOptions) (Document, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	collection, err := db.Collection(ctx, policy)
	if err != nil {
		return nil, err
	}
	rows, offers, facets := []Document{}, []Document{}, []Document{}
	moreAssets, moreOffers := false, false
	if collection != nil && o.View != "offers" {
		order, dir := "listed DESC,price", "ASC"
		if o.Sort == "name" {
			order = "lower(body->>'name')"
		}
		if o.Direction == "desc" {
			dir = "DESC"
		}
		rows, err = db.Documents(ctx, browseAssetRows+`SELECT body FROM rows
		 WHERE ($2='' OR strpos(lower(body->>'name'),$2)>0 OR strpos(lower(body->>'venue'),$2)>0
		 OR strpos(lower(asset_name),$2)>0 OR strpos(unit,$2)>0)
		 AND ($3='' OR body->>'venue'=$3 OR ($3 IN ('jpg-v2','jpg-v3') AND body->>'venue' IN ('jpg-v2','jpg-v3'))) AND ($4::jsonb='[]'::jsonb OR COALESCE(body->'traits','[]'::jsonb) @> $4::jsonb)
		 ORDER BY `+order+` `+dir+`,lower(body->>'name'),unit,body->>'id' LIMIT $5 OFFSET $6`,
			policy, o.Query, o.Venue, JSON(o.Traits), o.Limit+1, o.Offset)
		if err != nil {
			return nil, err
		}
		moreAssets = len(rows) > o.Limit
		if moreAssets {
			rows = rows[:o.Limit]
		}
	}
	if collection != nil && o.View != "assets" {
		offers, err = db.Documents(ctx, `SELECT body FROM market_offer_targets WHERE chain='cardano' AND policy_id=$1 AND (kind='collection' OR body ? 'marketOrder')
		 AND ($2='' OR body->>'venue'=$2 OR ($2 IN ('jpg-v2','jpg-v3') AND body->>'venue' IN ('jpg-v2','jpg-v3'))) ORDER BY amount_lovelace::numeric DESC,id LIMIT $3 OFFSET $4`, policy, o.Venue, o.Limit+1, o.Offset)
		if err != nil {
			return nil, err
		}
		moreOffers = len(offers) > o.Limit
		if moreOffers {
			offers = offers[:o.Limit]
		}
	}
	// Facets describe the whole collection, independently of the current query.
	// Fetch them only for the initial desk, rather than on every scrolling batch.
	if collection != nil && o.View == "all" {
		pairs, e := db.Documents(ctx, browseAssetRows+`SELECT DISTINCT jsonb_build_object('trait',t->>'trait','value',t->>'value') AS body
		 FROM rows CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(body->'traits')='array' THEN body->'traits' ELSE '[]'::jsonb END) t
		 WHERE t->>'trait' NOT IN ('Collection','Name','Policy') AND COALESCE(t->>'value','')<>''
		 ORDER BY body`, policy)
		if e != nil {
			return nil, e
		}
		byTrait := map[string]int{}
		for _, pair := range pairs {
			trait := String(pair, "trait")
			index, ok := byTrait[trait]
			if !ok {
				index = len(facets)
				byTrait[trait] = index
				facets = append(facets, Document{"trait": trait, "values": []string{}})
			}
			facets[index]["values"] = append(facets[index]["values"].([]string), String(pair, "value"))
		}
		for _, facet := range facets {
			sort.Strings(facet["values"].([]string))
		}
		sort.Slice(facets, func(i, j int) bool { return String(facets[i], "trait") < String(facets[j], "trait") })
	}
	image, unit := "", ""
	if collection != nil {
		image, err = db.LatestMint(ctx, policy)
		if err == nil {
			unit, err = db.LatestMintUnit(ctx, policy)
		}
	}
	if err != nil {
		return nil, err
	}
	if collection != nil {
		setLatestMint(collection, image, unit)
	}
	out := Document{"collection": collection, "listings": rows, "offers": offers, "sales": []Document{}, "latestMintImage": image,
		"hasMore": moreAssets || moreOffers, "hasMoreAssets": moreAssets, "hasMoreOffers": moreOffers, "facets": facets}
	if unit != "" {
		out["latestMintUnit"] = unit
	}
	return out, nil
}
