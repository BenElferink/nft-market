package store

// browseAssetRows is the desk's row set before keyset paging (#267), verbatim.
// Tests keep it as the reference for the facet aggregation and for the keyset
// pages: concatenated, those must list exactly these rows in this order.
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
