package store

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const nftSQL = `quantity='1' AND left(lower(asset_name),8) NOT IN ('000643b0','0014df10','001bc280')`

func (db *DB) Collection(ctx context.Context, policy string) (Document, error) {
	return db.Document(ctx, `SELECT `+collectionBodySQL("body", "policy_locked")+` FROM collections WHERE chain='cardano' AND policy_id=$1`, policy)
}
func (db *DB) Collections(ctx context.Context, limit int, after string) ([]Document, error) {
	return db.Documents(ctx, `SELECT `+collectionBodySQL("body", "policy_locked")+` - ARRAY['catalogWindow','catalogEtag'] FROM collections WHERE chain='cardano' AND policy_id>$1 AND COALESCE(nft_count,0)>0 ORDER BY policy_id LIMIT $2`, after, limit)
}
func (db *DB) CollectionBatch(ctx context.Context, ids []string) ([]Document, error) {
	return db.Documents(ctx, `SELECT `+collectionBodySQL("body", "policy_locked")+` - ARRAY['catalogWindow','catalogEtag'] FROM collections WHERE chain='cardano' AND policy_id=ANY($1::text[]) AND COALESCE(nft_count,0)>0 ORDER BY policy_id`, ids)
}
func (db *DB) RecentListings(ctx context.Context, limit int) ([]Document, error) {
	return db.Documents(ctx, `SELECT f.body || jsonb_strip_nulls(jsonb_build_object('name',a.body->>'name','image',a.body->>'image','files',a.body->'files','description',a.body->>'description','traits',a.body->'traits')) || CASE WHEN a.body ? 'metadata' THEN jsonb_build_object('metadata',a.body->'metadata') ELSE '{}'::jsonb END || CASE WHEN f.body ? 'marketOrder' THEN '{}'::jsonb ELSE jsonb_build_object('asset',(f.body->'asset')||jsonb_build_object('quantity',COALESCE(a.quantity,f.body->'asset'->>'quantity'))) END FROM market_listing_cards f LEFT JOIN assets a ON a.chain=f.chain AND a.unit=f.unit WHERE f.chain='cardano' AND `+catalogueCardNFTSQL+` ORDER BY f.listed_at_ms DESC,f.id LIMIT $1`, limit)
}
func (db *DB) RecentOffers(ctx context.Context, limit int) ([]Document, error) {
	return db.Documents(ctx, `SELECT f.body FROM offers f LEFT JOIN assets a ON a.chain=f.chain AND a.unit=f.unit WHERE f.chain='cardano' AND (f.kind='collection' OR `+ordinaryNFTDiscoverySQL("f.body", "a.quantity", "substring(f.unit from 57)")+`) ORDER BY (f.body->>'createdAtSlot')::bigint DESC NULLS LAST,f.id DESC LIMIT $1`, limit)
}
func Stub(asset Document) Document {
	unit := String(asset, "unit")
	if len(unit) < 56 {
		return nil
	}
	name := String(asset, "name")
	if name == "" {
		name = unit[56:]
	}
	ref := Document{"txHash": strings.Repeat("0", 64), "index": 0}
	out := Document{"id": "asset:" + unit, "venue": "aggro", "chain": "cardano", "utxo": ref, "asset": Document{"unit": unit, "policyId": unit[:56], "assetName": unit[56:], "quantity": asset["quantity"]}, "name": name, "image": String(asset, "image"), "priceLovelace": "0", "seller": "", "collectionPolicyId": unit[:56]}
	if String(asset, "quantity") == "" {
		delete(out["asset"].(Document), "quantity")
	}
	for _, k := range []string{"files", "description", "traits", "metadata"} {
		if v := asset[k]; v != nil {
			out[k] = v
		}
	}
	return out
}
func (db *DB) Asset(ctx context.Context, unit string) (Document, error) {
	return db.Document(ctx, `SELECT body FROM assets WHERE chain='cardano' AND unit=$1`, unit)
}
func (db *DB) AssetPage(ctx context.Context, unit string) (Document, error) {
	if len(unit) < 56 {
		return nil, errors.New("invalid asset unit")
	}
	listings, e := db.Documents(ctx, `SELECT body FROM (SELECT f.* FROM market_listing_assets f LEFT JOIN assets a ON a.chain=f.chain AND a.unit=f.unit WHERE f.chain='cardano' AND f.unit=$1 AND `+catalogueResolvableCardSQL+`) eligible ORDER BY `+listingPriceRankSQL+`,price_num,id`, unit)
	if e != nil {
		return nil, e
	}
	offers, e := db.Documents(ctx, `SELECT f.body FROM market_offer_targets f LEFT JOIN assets a ON a.chain=f.chain AND a.unit=f.unit WHERE f.chain='cardano' AND (f.unit=$1 OR (f.body ? 'marketOrder' AND f.kind='collection' AND f.policy_id=left($1,56))) AND (f.kind='collection' OR `+ordinaryNFTDiscoverySQL("f.body", "a.quantity", "substring(f.unit from 57)")+`) ORDER BY f.amount_lovelace::numeric DESC,f.id,f.unit LIMIT 100`, unit)
	if e != nil {
		return nil, e
	}
	peers, e := db.tokenRiotRawPeerOffers(ctx, unit)
	if e != nil {
		return nil, e
	}
	offers = append(offers, peers...)
	sales, e := db.Documents(ctx, `SELECT f.body FROM market_sale_assets f LEFT JOIN assets a ON a.chain=f.chain AND a.unit=f.unit WHERE f.chain='cardano' AND f.unit=$1 AND `+ordinaryNFTDiscoverySQL("f.body", "a.quantity", "substring(f.unit from 57)")+` ORDER BY f.sold_at_ms DESC,f.id LIMIT 100`, unit)
	if e != nil {
		return nil, e
	}
	asset, e := db.Asset(ctx, unit)
	if e != nil {
		return nil, e
	}
	listings = catalogueCards(unit, asset, listings)
	// Historical sales can remain visible with unknown/burned supply without
	// treating them as proof that a current standalone NFT exists.
	resolvedSales := catalogueCards(unit, asset, sales)
	collection, e := db.Collection(ctx, unit[:56])
	if e != nil {
		return nil, e
	}
	collections := []Document{}
	if collection != nil {
		collections = append(collections, collection)
	}
	var resolved any
	if len(listings) > 0 {
		l := listings[0]
		if asset != nil {
			for _, k := range []string{"name", "image", "files", "description", "traits", "metadata"} {
				if v := asset[k]; v != nil {
					l[k] = v
				}
			}
			if a, ok := l["asset"].(map[string]any); ok && MarketOrderDocument(l) == nil {
				a["quantity"] = asset["quantity"]
			}
		}
		resolved = Document{"listing": l, "listed": marketDocumentListed(l)}
	} else if catalogueNFT(unit, asset) {
		stub := Stub(asset)
		listings = append(listings, stub)
		resolved = Document{"listing": stub, "listed": false}
	} else if len(resolvedSales) > 0 {
		sale := resolvedSales[0]
		l := Document{"id": "asset:" + unit, "venue": "aggro", "chain": "cardano", "utxo": Document{"txHash": strings.Repeat("0", 64), "index": 0}, "asset": sale["asset"], "name": sale["name"], "image": sale["image"], "priceLovelace": "0", "seller": "", "collectionPolicyId": unit[:56]}
		resolved = Document{"listing": l, "listed": false}
	}
	if resolved == nil {
		stub := rawOfferTargetStub(unit, offers)
		if stub == nil {
			stub = tokenRiotRawPeerStub(unit, offers)
		}
		if stub == nil {
			stub, e = db.rawOrderHistoryStub(ctx, unit)
			if e != nil {
				return nil, e
			}
		}
		if stub != nil {
			listings = append(listings, stub)
			resolved = Document{"listing": stub, "listed": false}
		}
	}
	return Document{"catalog": Document{"listings": listings, "offers": offers, "sales": sales, "collections": collections}, "resolved": resolved}, nil
}

// latestMintRowSQL and latestMintOrderSQL pick the candidate rows that supply a
// collection's derived logo, banner and latestMintUnit, newest first. The stored
// refresh and the desk lookup share them through latestMintCTE so both always
// name the same asset.
const latestMintRowSQL = `chain='cardano' AND policy_id=$1 AND left(lower(asset_name),8)<>'000643b0' AND image<>''`
const latestMintKeysSQL = `created_at_slot DESC NULLS LAST,fetched_at DESC,asset_name DESC`
const latestMintOrderSQL = `ORDER BY ` + latestMintKeysSQL

// latestMintCTE defines mint(image,unit,is_nft), the one row that supplies a
// collection's derived art: the newest imaged ordinary NFT or, when the policy
// has none, the newest imaged asset of any kind (a fungible token, RFT or
// edition: art without a unit, since only NFTs are served by unit). Art taken
// from a token while an NFT exists would have no unit (#282). The row, its image
// and its unit are one asset. $1 is the policy.
//
// It is two newest-first lookups on assets_policy_latest_image (#257), whose
// keys and predicate are latestMintRowSQL and latestMintKeysSQL: the newest
// imaged NFT, then, only when the policy has none, the newest imaged row of any
// kind. At most one returns a row. The NFT lookup stops at the first NFT, so it
// reads only the newer non-NFT rows before it; the second is one probe. The
// form it replaces ("ORDER BY is_nft DESC, keys") has a computed leading key no
// index can serve, so it read the whole policy. Without the index, a policy
// with an NFT is read once, as before, and one without is read twice.
const latestMintCTE = `mint AS(WITH nft AS(
 SELECT image,unit FROM assets WHERE ` + latestMintRowSQL + ` AND ` + nftSQL + `
 ORDER BY ` + latestMintKeysSQL + ` LIMIT 1)
 SELECT image,unit,true AS is_nft FROM nft
 UNION ALL
 (SELECT image,unit,false FROM assets WHERE ` + latestMintRowSQL + ` AND NOT EXISTS(SELECT FROM nft)
  ORDER BY ` + latestMintKeysSQL + ` LIMIT 1))`

// LatestMint returns the image and unit of the collection's latest mint, read
// from one row so they always describe the same asset. The unit is "" when that
// row is not an ordinary NFT (only when the policy has no imaged NFT), so such
// units never reach the /ipfs/asset route. Both are "" when no asset has an image.
func (db *DB) LatestMint(ctx context.Context, policy string) (string, string, error) {
	mint, err := latestMintRow(ctx, db.Pool, policy)
	if err != nil || !mint.nft {
		return mint.image, "", err
	}
	return mint.image, mint.unit, nil
}

func latestMintRow(ctx context.Context, q Querier, policy string) (latestMint, error) {
	var mint latestMint
	e := q.QueryRow(ctx, `WITH `+latestMintCTE+` SELECT image,unit,is_nft FROM mint`, policy).Scan(&mint.image, &mint.unit, &mint.nft)
	if errors.Is(e, pgx.ErrNoRows) {
		return latestMint{}, nil
	}
	return mint, e
}

// collectionLatestMint returns the latest mint of a collection without scanning
// its assets when the stored row already answers it. RefreshLockedCollection and
// RefreshLockedCollectionMedia store latestMintImage and latestMintUnit from the
// same row (latestMintCTE) that LatestMint reads, so a stored unit is the live
// one and its image the same asset's. A stored empty image means no imaged row
// exists. Anything else without a stored unit (a policy with no imaged NFT, or a
// row derived before the newest-NFT rule, #282) keeps the one-row scan, which
// answers image and unit together.
func (db *DB) collectionLatestMint(ctx context.Context, policy string, collection Document) (string, string, error) {
	if collection != nil {
		if image, ok := collection["latestMintImage"].(string); ok {
			if unit := String(collection, "latestMintUnit"); unit != "" || image == "" {
				return image, unit, nil
			}
		}
	}
	return db.LatestMint(ctx, policy)
}

// StoredLatestMint is collectionLatestMint for callers that have not loaded
// the collection row.
func (db *DB) StoredLatestMint(ctx context.Context, policy string) (string, string, error) {
	collection, err := db.Collection(ctx, policy)
	if err != nil {
		return "", "", err
	}
	return db.collectionLatestMint(ctx, policy, collection)
}

// setLatestMint records the latest mint on a collection and its desk response.
// The unit key is omitted, never stale, when there is no mint.
func setLatestMint(collection Document, image, unit string) {
	collection["latestMintImage"] = image
	delete(collection, "latestMintUnit")
	if unit != "" {
		collection["latestMintUnit"] = unit
	}
}

const pinataIPFSPrefix = "https://gateway.pinata.cloud/ipfs/"

// SwapGatewayMedia is the last-line guard on every write of stored media: an
// asset, listing, offer, sale or activity document never reaches its table with
// image or files[].src in the Pinata gateway form (#289). It is the same literal
// prefix swap as the #252 backfill, applied in place to the document that is
// serialized, so the ON CONFLICT update path is covered too. Writers normalize
// first; the raw metadata subtree is left untouched.
func SwapGatewayMedia(d Document) {
	swap := func(v any) any {
		if s, ok := v.(string); ok {
			if rest, ok := strings.CutPrefix(s, pinataIPFSPrefix); ok && rest != "" {
				return "ipfs://" + rest
			}
		}
		return v
	}
	if v, ok := d["image"]; ok {
		d["image"] = swap(v)
	}
	each := func(row any) {
		if m, ok := row.(map[string]any); ok {
			if v, ok := m["src"]; ok {
				m["src"] = swap(v)
			}
		}
	}
	switch files := d["files"].(type) {
	case []any:
		for _, r := range files {
			each(r)
		}
	case []Document:
		for _, r := range files {
			each(r)
		}
	}
}

// ipfsMediaForms returns the stored forms of an IPFS media value: itself and
// its literal prefix-swapped twin (the pre-#252 gateway URL and ipfs://).
// It returns nil for anything else (/media/, other https, empty), which gets
// no unit.
func ipfsMediaForms(value string) []string {
	if rest, ok := strings.CutPrefix(value, "ipfs://"); ok && rest != "" {
		return []string{value, pinataIPFSPrefix + rest}
	}
	if rest, ok := strings.CutPrefix(value, pinataIPFSPrefix); ok && rest != "" {
		return []string{value, "ipfs://" + rest}
	}
	return nil
}

// collectionMediaUnit is the unit of the newest ordinary NFT of the policy whose
// image is the given collection media, or "" when the media is not IPFS or no
// NFT carries it. Ordering is latestMintOrderSQL, so derived (latest-mint) art
// resolves to latestMintUnit.
func collectionMediaUnit(ctx context.Context, q Querier, policy, value string) (string, error) {
	forms := ipfsMediaForms(value)
	if forms == nil {
		return "", nil
	}
	var unit string
	e := q.QueryRow(ctx, `SELECT unit FROM assets WHERE chain='cardano' AND policy_id=$1 AND `+nftSQL+` AND image=ANY($2::text[]) `+latestMintOrderSQL+` LIMIT 1`, policy, forms).Scan(&unit)
	if errors.Is(e, pgx.ErrNoRows) {
		return "", nil
	}
	return unit, e
}

// RefreshCollectionMediaUnits sets body.logoUnit and body.bannerUnit from the
// collection's current logo and banner, and removes a key whose media is not
// IPFS or matches no NFT. mediaUnitsFor records the resolved logo/banner pair so
// the periodic pass can tell a settled collection from one never resolved.
func RefreshCollectionMediaUnits(ctx context.Context, q Querier, policy string) error {
	var logo, banner string
	e := q.QueryRow(ctx, `SELECT COALESCE(logo,''),COALESCE(banner,'') FROM collections WHERE chain='cardano' AND policy_id=$1`, policy).Scan(&logo, &banner)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	return setCollectionMediaUnits(ctx, q, policy, logo, banner, latestMint{})
}

// latestMint is the row the latest-mint rule chose; the zero value means unknown.
type latestMint struct {
	image, unit string
	nft         bool
}

// setCollectionMediaUnits writes the units of the given logo and banner, using
// one policy scan per distinct value that mint cannot answer. An NFT mint row
// carrying either form of the value is exactly collectionMediaUnit's answer:
// that lookup filters the same candidates further and orders them identically.
// A fungible mint row, or other artwork, can still match an older NFT.
func setCollectionMediaUnits(ctx context.Context, q Querier, policy, logo, banner string, mint latestMint) error {
	unitFor := func(value string) (string, error) {
		if mint.nft && slices.Contains(ipfsMediaForms(value), mint.image) {
			return mint.unit, nil
		}
		return collectionMediaUnit(ctx, q, policy, value)
	}
	logoUnit, e := unitFor(logo)
	if e != nil {
		return e
	}
	bannerUnit := logoUnit
	if banner != logo {
		if bannerUnit, e = unitFor(banner); e != nil {
			return e
		}
	}
	patch := Document{"mediaUnitsFor": logo + "\n" + banner}
	if logoUnit != "" {
		patch["logoUnit"] = logoUnit
	}
	if bannerUnit != "" {
		patch["bannerUnit"] = bannerUnit
	}
	// A non-object body cannot take keys (an array would grow by one element, a
	// scalar raises); it is left alone and the periodic pass skips it.
	_, e = q.Exec(ctx, `UPDATE collections SET body=(body-ARRAY['logoUnit','bannerUnit'])||$2::jsonb WHERE chain='cardano' AND policy_id=$1 AND jsonb_typeof(body)='object'`, policy, JSON(patch))
	return e
}

// BackfillCollectionMediaUnits resolves at most limit collections with an IPFS
// logo or banner whose units were never resolved for the current values, and
// returns how many it settled. A collection with no matching NFT is settled too
// (marker only), so every pass shrinks the backlog and a settled pass is a no-op.
func (db *DB) BackfillCollectionMediaUnits(ctx context.Context, limit int) (int, error) {
	settled := 0
	err := db.WithTx(ctx, func(tx pgx.Tx) error {
		rows, e := tx.Query(ctx, `SELECT policy_id FROM collections WHERE chain='cardano' AND jsonb_typeof(body)='object' AND (logo LIKE 'ipfs://%' OR logo LIKE $2 OR banner LIKE 'ipfs://%' OR banner LIKE $2) AND body->>'mediaUnitsFor' IS DISTINCT FROM COALESCE(logo,'')||E'\n'||COALESCE(banner,'') ORDER BY policy_id LIMIT $1 FOR UPDATE SKIP LOCKED`, limit, pinataIPFSPrefix+"%")
		if e != nil {
			return e
		}
		var policies []string
		for rows.Next() {
			var p string
			if e = rows.Scan(&p); e != nil {
				rows.Close()
				return e
			}
			policies = append(policies, p)
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return e
		}
		for _, p := range policies {
			if e = RefreshCollectionMediaUnits(ctx, tx, p); e != nil {
				return e
			}
		}
		settled = len(policies)
		return nil
	})
	return settled, err
}

// collectionArtRule versions the rule that derives a collection's art. Rule 2
// (#282) takes it from the newest imaged NFT, so art, latestMintUnit, logoUnit
// and bannerUnit name one asset. Rows last derived under rule 1, the newest
// imaged asset of any kind, can show a token's image with no unit.
const collectionArtRule = 2

// collectionArtPendingSQL selects collections whose stored art may predate rule
// 2: art derived from assets (no owner-set or /media/ art) that has an imaged
// latest mint but is not served by unit (no latestMintUnit, and not both
// logoUnit and bannerUnit), and that no pass has settled. Units exist only for
// IPFS art, so this covers non-IPFS art too. A row with both unit keys is served
// by unit, and one rule 1 derived from an NFT is the same row under rule 2, so
// neither is selected; without that limit most collections, which predate the
// latestMintUnit key, would queue ahead of the few that need it. Derived art has
// the same logo and banner, so a row has both unit keys or neither; one with a
// single key is a legacy row whose other art has no unit. $2 is the rule as text.
const collectionArtPendingSQL = `chain='cardano' AND jsonb_typeof(body)='object'
 AND NOT COALESCE(media_owner_set,false) AND COALESCE(logo,'') NOT LIKE '%/media/%' AND COALESCE(banner,'') NOT LIKE '%/media/%'
 AND NOT (body ? 'latestMintUnit' OR (body ? 'logoUnit' AND body ? 'bannerUnit')) AND COALESCE(body->>'latestMintImage',' ')<>''
 AND body->>'mediaArtRule' IS DISTINCT FROM $2`

// BackfillCollectionArt re-derives, under the current rule, at most limit
// collections matching collectionArtPendingSQL, and returns how many it settled.
// Owner-locked art is never touched. Each settled row is marked with
// mediaArtRule, so a policy with no imaged NFT (art without a unit by design) is
// visited once and every pass shrinks the backlog. It is the in-process
// counterpart of an owner-run backfill for collections no catalogue refresh has
// reached since the rule changed; it never needs the owner credential. Each
// collection has its own short transaction, so a row lock is held for one
// policy's refresh only and a concurrent writer or history commit waits for that.
func (db *DB) BackfillCollectionArt(ctx context.Context, limit int) (int, error) {
	rule := strconv.Itoa(collectionArtRule)
	rows, err := db.Pool.Query(ctx, `SELECT policy_id FROM collections WHERE `+collectionArtPendingSQL+` ORDER BY policy_id LIMIT $1`, limit, rule)
	if err != nil {
		return 0, err
	}
	var policies []string
	for rows.Next() {
		var p string
		if err = rows.Scan(&p); err != nil {
			rows.Close()
			return 0, err
		}
		policies = append(policies, p)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return 0, err
	}
	settled := 0
	var failed []error
	for _, p := range policies {
		done := false
		err = db.WithTx(ctx, func(tx pgx.Tx) error {
			// Lock and re-check: another writer may have refreshed or locked the row
			// since the listing, and a locked row is skipped, never waited for.
			var locked string
			e := tx.QueryRow(ctx, `SELECT policy_id FROM collections WHERE policy_id=$1 AND `+collectionArtPendingSQL+` FOR UPDATE SKIP LOCKED`, p, rule).Scan(&locked)
			if errors.Is(e, pgx.ErrNoRows) {
				return nil
			}
			if e != nil {
				return e
			}
			// markIncomplete=false leaves assets_complete as it was.
			if e = RefreshLockedCollectionMedia(ctx, tx, p, false); e != nil {
				return e
			}
			_, e = tx.Exec(ctx, `UPDATE collections SET body=body||jsonb_build_object('mediaArtRule',$2::int) WHERE chain='cardano' AND policy_id=$1`, p, collectionArtRule)
			done = e == nil
			return e
		})
		if err != nil {
			// One policy that cannot be refreshed (a statement timeout, say) must not
			// hold up the others on every pass; it is retried next time.
			failed = append(failed, fmt.Errorf("policy %s: %w", p, err))
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if done {
			settled++
		}
	}
	return settled, errors.Join(failed...)
}

// deskUnitsSQL pages a collection's NFT units in unit order. Each arm reads
// only the first offset+limit+1 units in that order, which is all the union's
// page can contain, so a page costs O(offset+limit), not O(collection) (#373).
// The asset arm walks assets_unit_prefix over the policy's unit range; every
// asset row stores policy_id=left(unit,56) (UpsertAsset), so the range holds
// exactly the policy's rows, and policy_id=$1 keeps the filter exact anyway.
// A policy's listings are few; their arm keeps its collection_policy_id match
// and counts distinct units, since one unit can have several listing rows.
const deskUnitsSQL = `SELECT jsonb_build_object('unit',unit) FROM(
 (SELECT unit FROM assets WHERE chain='cardano' AND unit>=$1 AND unit<$1||'g' AND policy_id=$1 AND ` + nftSQL + ` ORDER BY unit LIMIT $4)
 UNION
 (SELECT DISTINCT l.unit FROM listings l WHERE l.chain='cardano' AND l.collection_policy_id=$1 AND NOT(l.body ? 'marketOrder') AND l.body->'asset'->>'quantity'='1' AND substring(lower(l.unit) from 57 for 8) NOT IN ('000643b0','0014df10','001bc280') AND NOT EXISTS(SELECT 1 FROM assets a WHERE a.chain=l.chain AND a.unit=l.unit) ORDER BY l.unit LIMIT $4)
) u ORDER BY unit LIMIT $2 OFFSET $3`

func (db *DB) Desk(ctx context.Context, policy string, limit, offset int) (Document, error) {
	collection, e := db.Collection(ctx, policy)
	if e != nil {
		return nil, e
	}
	if collection == nil {
		return Document{"collection": nil, "listings": []Document{}, "offers": []Document{}, "sales": []Document{}, "latestMintImage": "", "hasMore": false}, nil
	}
	unitsDocs, e := db.Documents(ctx, deskUnitsSQL, policy, limit+1, offset, offset+limit+1)
	if e != nil {
		return nil, e
	}
	more := len(unitsDocs) > limit
	if more {
		unitsDocs = unitsDocs[:limit]
	}
	units := []string{}
	for _, d := range unitsDocs {
		units = append(units, String(d, "unit"))
	}
	assets, e := db.Documents(ctx, `SELECT body FROM assets WHERE chain='cardano' AND unit=ANY($1::text[]) ORDER BY unit`, units)
	if e != nil {
		return nil, e
	}
	byAsset := map[string]Document{}
	for _, asset := range assets {
		byAsset[String(asset, "unit")] = asset
	}
	asks, e := db.Documents(ctx, `SELECT body FROM market_listing_assets WHERE chain='cardano' AND unit=ANY($1::text[]) ORDER BY `+listingPriceRankSQL+`,price_num,id`, units)
	if e != nil {
		return nil, e
	}
	byUnit := map[string][]Document{}
	for _, ask := range asks {
		asset, _ := ask["asset"].(map[string]any)
		byUnit[String(asset, "unit")] = append(byUnit[String(asset, "unit")], ask)
	}
	rows := []Document{}
	for _, u := range units {
		a := byAsset[u]
		matches := byUnit[u]
		if len(matches) == 0 {
			if a != nil {
				rows = append(rows, Stub(a))
			}
			continue
		}
		for _, ask := range matches {
			for _, k := range []string{"name", "image", "files", "description", "traits", "metadata"} {
				if v := a[k]; v != nil {
					ask[k] = v
				}
			}
			rows = append(rows, ask)
		}
	}
	offers, e := db.Documents(ctx, `SELECT f.body FROM market_offer_targets f LEFT JOIN assets a ON a.chain=f.chain AND a.unit=f.unit WHERE f.chain='cardano' AND f.policy_id=$1 AND (f.kind='collection' OR `+ordinaryNFTDiscoverySQL("f.body", "a.quantity", "substring(f.unit from 57)")+`) ORDER BY f.amount_lovelace::numeric DESC,f.id,f.unit LIMIT $2 OFFSET $3`, policy, limit+1, offset)
	if e != nil {
		return nil, e
	}
	if len(offers) > limit {
		more = true
		offers = offers[:limit]
	}
	image, unit, e := db.collectionLatestMint(ctx, policy, collection)
	if e != nil {
		return nil, e
	}
	setLatestMint(collection, image, unit)
	out := Document{"collection": collection, "listings": rows, "offers": offers, "sales": []Document{}, "latestMintImage": image, "hasMore": more}
	if unit != "" {
		out["latestMintUnit"] = unit
	}
	return out, nil
}

// WalletListings discovers public rows only. Payment-address hints never grant
// cancellation authority; transaction preparation still authenticates the datum
// and requires the actual wallet payment-key signature.
func (db *DB) WalletListings(ctx context.Context, address, stake string, paymentAddresses, paymentKeys []string) ([]Document, error) {
	if len(paymentAddresses) > 400 || len(paymentKeys) > 200 {
		return nil, errors.New("wallet discovery exceeds its safe limit")
	}
	return db.Documents(ctx, `SELECT body FROM listings WHERE chain='cardano' AND (seller=$1 OR ($2<>'' AND seller_stake=$2) OR seller=ANY($3::text[]) OR (body ? 'marketOwnerKey' AND body->>'marketOwnerKey'=ANY($4::text[]))) ORDER BY listed_at_ms DESC,id LIMIT 500`, address, stake, paymentAddresses, paymentKeys)
}
func (db *DB) Home(ctx context.Context) (Document, error) {
	home, e := db.Document(ctx, `SELECT body FROM home_rollups WHERE scope='cardano'`)
	if e != nil {
		return nil, e
	}
	if home == nil {
		return Document{"listings": []Document{}, "offers": []Document{}, "collections": []Document{}, "sales": []Document{}, "listingCount": 0, "collectionCount": 0, "offerCount": 0, "collectionBidCount": 0, "offerTvlLovelace": "0", "volume24hLovelace": "0"}, nil
	}
	home["listings"] = []Document{}
	home["offers"] = []Document{}
	if home["sales"] == nil {
		home["sales"] = []Document{}
	}
	if home["collections"] == nil {
		home["collections"] = []Document{}
	}
	refreshHomePolicyLocks(map[string]any(home), time.Now())
	return home, nil
}

// assetSearchBudget bounds the asset half of Search so a slow name scan cannot
// turn a collection hit into a 503.
var assetSearchBudget = 300 * time.Millisecond

// Search answers the first twelve mixed hits. It is SearchPage without paging.
func (db *DB) Search(ctx context.Context, query string) ([]Document, error) {
	rows, _, err := db.SearchPage(ctx, query, "", 12, 0)
	return rows, err
}

// SearchPage returns collection and asset hits. kind "" mixes collections first
// and fills with assets up to limit; "collection" or "asset" returns only that
// kind and pages by offset. Every hit carries the catalogue unit that serves
// its image: the collection's logoUnit, or the asset's own unit. partial is
// true when the asset half exceeded its budget and its hits were dropped, so a
// caller can tell "no matches" from "too slow".
func (db *DB) SearchPage(ctx context.Context, query, kind string, limit, offset int) (rows []Document, partial bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	runes := []rune(strings.TrimSpace(query))
	if len(runes) > 200 {
		runes = runes[:200]
	}
	// Trigrams cannot bound a one/two-character substring scan. Do not query
	// PostgreSQL until the user has supplied a searchable term.
	if len(runes) < 3 {
		return []Document{}, false, nil
	}
	if limit < 1 {
		limit = 12
	}
	if kind != "" {
		offset = max(offset, 0)
	} else {
		offset = 0
	}
	q := string(runes)
	id := strings.ToLower(strings.Join(strings.Fields(strings.TrimPrefix(strings.ToLower(q), "0x")), ""))
	if !regexp.MustCompile(`^[a-f0-9]{8,120}$`).MatchString(id) {
		id = "!invalid-identifier!"
	}
	escaped := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(q)
	like, prefix := "%"+escaped+"%", escaped+"%"
	out := []Document{}
	if kind != "asset" {
		collections, e := db.Documents(ctx, `SELECT `+collectionBodySQL("body", "policy_locked")+` FROM collections WHERE chain='cardano' AND COALESCE(nft_count,0)>0 AND (policy_id=$1 OR policy_id LIKE $2 OR title ILIKE $3 ESCAPE '\') ORDER BY (policy_id=$1) DESC,(lower(title)=lower($4)) DESC,(title ILIKE $5 ESCAPE '\') DESC,COALESCE(nft_count,0) DESC,title,policy_id LIMIT $6 OFFSET $7`, id, id+"%", like, q, prefix, limit, offset)
		if e != nil {
			return nil, false, e
		}
		for _, c := range collections {
			p := String(c, "policyId")
			title := String(c, "title")
			if title == "" {
				title = p[:min(8, len(p))]
			}
			hit := Document{"kind": "collection", "title": title, "hint": p[:min(8, len(p))], "href": "/collections/cardano/" + p}
			if u := String(c, "logoUnit"); u != "" {
				hit["unit"] = u
			}
			out = append(out, hit)
		}
	}
	if kind == "collection" {
		return out, false, nil
	}
	// The asset name search is best effort. It goes through a trigram index that
	// can match millions of rows for a common term, and an ORDER BY would have to
	// gather every match first: with a few million assets that is a heap fetch per
	// match, far past the budget on a cold, small database. So no query here sorts.
	// Matches come back in index (physical) order, a page costs about offset+limit
	// heap fetches, and the caller bounds the offset. Collections already answered
	// the query, so cap the asset work to its own short budget and drop it rather
	// than fail the request.
	actx, acancel := context.WithTimeout(ctx, assetSearchBudget)
	defer acancel()
	want := limit
	if kind == "" {
		want = max(limit-len(out), 0)
	}
	if want == 0 {
		return out, false, nil
	}
	assets, e := db.Documents(actx, `SELECT body FROM assets WHERE chain='cardano' AND `+nftSQL+` AND (unit=$1 OR unit LIKE $2 OR name ILIKE $3 ESCAPE '\') LIMIT $4 OFFSET $5`, id, id+"%", like, want, offset)
	if e != nil {
		if errors.Is(e, context.DeadlineExceeded) {
			return out, true, nil
		}
		return nil, false, e
	}
	for _, a := range assets {
		u := String(a, "unit")
		out = append(out, Document{"kind": "asset", "title": String(a, "name"), "hint": u[max(0, len(u)-8):], "href": "/asset/cardano/" + u, "unit": u})
	}
	return out, false, nil
}
func (db *DB) Activity(ctx context.Context, policy, unit string) ([]Document, error) {
	projection, focusJoin, collectionPolicy := "", "", "a.policy_id"
	if unit != "" {
		collectionPolicy = "left($1,56)"
		focusJoin = ` LEFT JOIN assets focused ON focused.chain=a.chain AND focused.unit=$1`
		projection = ` || CASE WHEN a.body->>'priceScope'='order' THEN jsonb_build_object('unit',$1::text,'policyId',left($1,56),'name',COALESCE(NULLIF(focused.name,''),substr($1,57)),'image',COALESCE(focused.image,'')) ELSE '{}'::jsonb END`
	} else if policy != "" {
		collectionPolicy = "$1"
		focusJoin = ` LEFT JOIN LATERAL (SELECT unit FROM activity_members m WHERE m.chain=a.chain AND m.activity_id=a.id AND m.policy_id=$1 AND m.unit<>'' ORDER BY CASE m.role WHEN 'traded' THEN 0 WHEN 'offered' THEN 1 ELSE 2 END,m.unit LIMIT 1) member ON true LEFT JOIN assets focused ON focused.chain=a.chain AND focused.unit=member.unit`
		projection = ` || CASE WHEN a.body->>'priceScope'='order' THEN jsonb_build_object('unit',COALESCE(member.unit,''),'policyId',$1::text,'name',COALESCE(NULLIF(focused.name,''),substr(member.unit,57),''),'image',COALESCE(focused.image,'')) ELSE '{}'::jsonb END`
	}
	query := `SELECT a.body||jsonb_build_object('collectionLogo',COALESCE(c.logo,''),'collectionTitle',COALESCE(c.title,''))||jsonb_strip_nulls(jsonb_build_object('collectionLogoUnit',c.body->>'logoUnit'))` + projection + ` FROM activity a LEFT JOIN collections c ON c.chain=a.chain AND c.policy_id=` + collectionPolicy + focusJoin + ` LEFT JOIN assets catalogue ON catalogue.chain=a.chain AND catalogue.unit=a.unit WHERE a.chain='cardano' AND ` + ordinaryNFTDiscoverySQL("a.body", "catalogue.quantity", "COALESCE(catalogue.asset_name,NULLIF(substring(a.unit from 57),''),a.body->'asset'->>'assetName')")
	args := []any{}
	if unit != "" {
		args = append(args, unit)
		query += " AND (a.unit=$1 OR EXISTS(SELECT 1 FROM activity_members m WHERE m.chain=a.chain AND m.activity_id=a.id AND (m.unit=$1 OR (m.role='requested-policy' AND m.policy_id=left($1,56)))))"
	}
	if policy != "" {
		args = append(args, policy)
		if unit == "" {
			query += " AND (a.policy_id=$1 OR EXISTS(SELECT 1 FROM activity_members m WHERE m.chain=a.chain AND m.activity_id=a.id AND m.policy_id=$1))"
		} else {
			query += " AND (a.policy_id=$2 OR EXISTS(SELECT 1 FROM activity_members m WHERE m.chain=a.chain AND m.activity_id=a.id AND m.policy_id=$2))"
		}
	}
	rows, e := db.Documents(ctx, query+` ORDER BY a.at_ms DESC,a.id LIMIT 200`, args...)
	if e != nil {
		return nil, e
	}
	return presentActivity(rows), nil
}

func UpsertAsset(ctx context.Context, q Querier, d Document) error {
	_, err := UpsertAssetInserted(ctx, q, d)
	return err
}

// UpsertAssetInserted is UpsertAsset that also reports whether a new assets row
// was inserted, as opposed to an existing row being updated or deleted.
func UpsertAssetInserted(ctx context.Context, q Querier, d Document) (bool, error) {
	SwapGatewayMedia(d)
	u := String(d, "unit")
	if len(u) < 56 {
		return false, errors.New("invalid asset")
	}
	if String(d, "quantity") == "0" {
		_, e := q.Exec(ctx, `DELETE FROM assets WHERE chain='cardano' AND unit=$1`, u)
		return false, e
	}
	var inserted bool
	e := q.QueryRow(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,complete,fetched_at,created_at_slot,name,image,body,collection_stem) VALUES('cardano',$1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11) ON CONFLICT(chain,unit) DO UPDATE SET quantity=EXCLUDED.quantity,complete=EXCLUDED.complete,fetched_at=EXCLUDED.fetched_at,created_at_slot=COALESCE(assets.created_at_slot,EXCLUDED.created_at_slot),name=EXCLUDED.name,image=EXCLUDED.image,body=EXCLUDED.body,collection_stem=EXCLUDED.collection_stem RETURNING (xmax = 0)`, u, u[:56], u[56:], d["quantity"], d["complete"], assetFetchedAt(d), d["createdAtSlot"], d["name"], d["image"], JSON(d), AssetStem(String(d, "name"))).Scan(&inserted)
	return inserted, e
}
func UpsertListing(ctx context.Context, q Querier, d Document, run string) error {
	normalizeMarketOrder(d)
	SwapGatewayMedia(d)
	a, _ := d["asset"].(map[string]any)
	u := String(a, "unit")
	d["runId"] = run
	d["unit"] = u
	_, e := q.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,seller_stake,price_num,listed_at_ms,needs_meta,run_id,body) SELECT 'cardano',$1,$2,$3,$4,$5,$6,$7,$8,$9,market_order_price_scope($10::jsonb) WHERE NOT EXISTS(SELECT FROM spent_market_outputs WHERE outref=($10::jsonb->'utxo'->>'txHash')||'#'||($10::jsonb->'utxo'->>'index')) ON CONFLICT(chain,id) DO UPDATE SET seller=EXCLUDED.seller,seller_stake=EXCLUDED.seller_stake,price_num=EXCLUDED.price_num,listed_at_ms=EXCLUDED.listed_at_ms,needs_meta=EXCLUDED.needs_meta,run_id=EXCLUDED.run_id,body=EXCLUDED.body`, d["id"], d["collectionPolicyId"], u, d["seller"], d["sellerStake"], d["priceLovelace"], Number(d, "listedAtMs"), String(d, "image") == "", run, JSON(d))
	return e
}
func UpsertOffer(ctx context.Context, q Querier, d Document, run string) error {
	SwapGatewayMedia(d)
	normalizeMarketOrder(d)
	unit := String(d, "policyId") + String(d, "assetName")
	if String(d, "kind") == "collection" {
		unit = ""
	}
	d["unit"] = unit
	d["runId"] = run
	_, e := q.Exec(ctx, `INSERT INTO offers(chain,id,policy_id,unit,kind,run_id,amount_lovelace,body) SELECT 'cardano',$1,$2,$3,$4,$5,$6,market_order_price_scope($7::jsonb) WHERE NOT EXISTS(SELECT FROM spent_market_outputs WHERE outref=($7::jsonb->'utxo'->>'txHash')||'#'||($7::jsonb->'utxo'->>'index')) ON CONFLICT(chain,id) DO UPDATE SET amount_lovelace=EXCLUDED.amount_lovelace,run_id=EXCLUDED.run_id,body=EXCLUDED.body`, d["id"], d["policyId"], unit, d["kind"], run, d["amountLovelace"], JSON(d))
	return e
}
func EnsureCollection(ctx context.Context, q Querier, policy string) error {
	d := Document{"policyId": policy, "chain": "cardano", "title": "", "description": "", "logo": "", "banner": "", "socials": Document{"twitter": "aggro_pro"}, "ownerAddress": "", "assetsComplete": false}
	_, e := q.Exec(ctx, `INSERT INTO collections(chain,policy_id,body) VALUES('cardano',$1,$2::jsonb) ON CONFLICT DO NOTHING`, policy, JSON(d))
	return e
}
func RefreshCollection(ctx context.Context, tx pgx.Tx, policy string) error {
	if e := EnsureCollection(ctx, tx, policy); e != nil {
		return e
	}
	_, e := tx.Exec(ctx, `SELECT policy_id FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, policy)
	if e != nil {
		return e
	}
	return RefreshLockedCollection(ctx, tx, policy)
}

// RefreshLockedCollection aggregates a collection whose row already exists and
// is locked by the caller for update in this same transaction. Callers without
// that guarantee must use RefreshCollection instead.
func RefreshLockedCollection(ctx context.Context, tx pgx.Tx, policy string) error {
	if err := RefreshLockedCollectionWithoutFacets(ctx, tx, policy); err != nil {
		return err
	}
	return RefreshLockedTraitFacets(ctx, tx, policy)
}

// RefreshLockedCollectionWithoutFacets is for callers that hold the global
// history lock: unnesting every asset's traits costs several times the rest of
// the aggregation. They must enqueue a collection refresh, which writes facets.
func RefreshLockedCollectionWithoutFacets(ctx context.Context, tx pgx.Tx, policy string) error {
	// C ordering makes the common prefix of the extrema common to every live
	// nonempty stem. The collection row lock serializes refreshes, including burns.
	var first, last string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(min(NULLIF(collection_stem,'') COLLATE "C"),''),COALESCE(max(NULLIF(collection_stem,'') COLLATE "C"),'') FROM assets WHERE chain='cardano' AND policy_id=$1 AND left(lower(asset_name),8)<>'000643b0'`, policy).Scan(&first, &last); err != nil {
		return err
	}
	_, e := tx.Exec(ctx, `WITH stats AS(
      SELECT count(*) AS total,
       count(DISTINCT CASE WHEN left(lower(asset_name),8) IN ('000643b0','000de140','0014df10','001bc280') THEN substr(lower(asset_name),9) ELSE lower(asset_name) END) AS identities,
       count(*) FILTER(WHERE `+nftSQL+`) AS nfts,
       CASE WHEN bool_or(left(lower(asset_name),8) IN ('000643b0','000de140','0014df10','001bc280')) THEN 'cip-68' ELSE 'cip-25' END AS standard,
       count(DISTINCT NULLIF(collection_stem,'')) FILTER(WHERE left(lower(asset_name),8)<>'000643b0') AS stems,
       max(collection_stem) FILTER(WHERE left(lower(asset_name),8)<>'000643b0') AS stem,
       min(created_at_slot) AS first_slot,max(created_at_slot) AS last_slot
      FROM assets WHERE chain='cardano' AND policy_id=$1
    ),book AS(SELECT min(price_num)::text AS floor FROM listings WHERE chain='cardano' AND collection_policy_id=$1 AND price_num>0 AND NOT (body ? 'nativePrice') AND NOT (body ? 'priceAssets') AND ((NOT(body ? 'marketOrder') AND COALESCE(body->>'priceScope','')<>'order') OR market_order_scalar_nft_price(body)) AND COALESCE(body->>'recoveryOnly','false')<>'true'),
    bids AS(SELECT max(amount_lovelace::numeric)::text AS best FROM offers WHERE chain='cardano' AND policy_id=$1 AND NOT (body ? 'amountAssets') AND ((NOT(body ? 'marketOrder') AND COALESCE(body->>'priceScope','')<>'order') OR market_order_scalar_nft_price(body)) AND COALESCE(body->>'recoveryOnly','false')<>'true'),
    volume AS(SELECT COALESCE((SELECT volume_lovelace::text FROM market_volume_totals WHERE chain='cardano' AND policy_id=$1),'0') AS total),
    `+latestMintCTE+`,
    derived AS(SELECT
      CASE WHEN stats.first_slot IS NULL THEN NULL ELSE to_char(to_timestamp(CASE WHEN stats.first_slot<4492800 THEN 1506203091+stats.first_slot*20 ELSE 1596059091+stats.first_slot-4492800 END) AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') END AS first_mint_at,
      CASE WHEN stats.last_slot IS NULL THEN NULL ELSE to_char(to_timestamp(CASE WHEN stats.last_slot<4492800 THEN 1506203091+stats.last_slot*20 ELSE 1596059091+stats.last_slot-4492800 END) AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') END AS last_mint_at,
      CASE WHEN c.title_owner_set THEN c.title WHEN stats.stems=1 THEN stats.stem ELSE COALESCE(NULLIF($2,''),'Policy '||left($1,8)) END AS title,
      CASE WHEN c.media_owner_set OR c.logo LIKE '%/media/%' OR c.banner LIKE '%/media/%' THEN c.logo ELSE COALESCE((SELECT image FROM mint),c.logo) END AS logo,
      CASE WHEN c.media_owner_set OR c.logo LIKE '%/media/%' OR c.banner LIKE '%/media/%' THEN c.banner ELSE COALESCE((SELECT image FROM mint),c.banner) END AS banner
      FROM collections c,stats WHERE c.chain='cardano' AND c.policy_id=$1)
    UPDATE collections SET title=derived.title,logo=derived.logo,banner=derived.banner,asset_count=stats.identities,nft_count=stats.nfts,on_chain_asset_count=stats.total,
      metadata_standard=stats.standard,first_mint_at=derived.first_mint_at,last_mint_at=derived.last_mint_at,floor_lovelace=book.floor,best_bid_lovelace=bids.best,volume_lovelace=volume.total,
      updated_at=(EXTRACT(EPOCH FROM clock_timestamp())*1000)::bigint,
      body=(collections.body-'latestMintUnit')||jsonb_build_object('title',derived.title,'logo',derived.logo,'banner',derived.banner,'assetCount',stats.identities,'nftCount',stats.nfts,'onChainAssetCount',stats.total,
      'metadataStandard',stats.standard,'firstMintAt',derived.first_mint_at,'lastMintAt',derived.last_mint_at,'latestMintImage',COALESCE((SELECT image FROM mint),''),
      'floorLovelace',book.floor,'bestBidLovelace',bids.best,'volumeLovelace',volume.total)
      ||CASE WHEN COALESCE((SELECT is_nft FROM mint),false) THEN jsonb_build_object('latestMintUnit',(SELECT unit FROM mint)) ELSE '{}'::jsonb END
    FROM stats,book,bids,volume,derived WHERE chain='cardano' AND policy_id=$1`, policy, commonCollectionStem(first, last))
	if e != nil {
		return e
	}
	return RefreshCollectionMediaUnits(ctx, tx, policy)
}

// RefreshLockedCollectionMedia recomputes only the latest-mint artwork fields
// (logo, banner, latestMintImage, latestMintUnit). With markIncomplete it also
// clears assets_complete/assetsComplete, as discovery does; without it the
// completeness flag is left exactly as it was. It
// uses the same row, order and NFT rules as RefreshLockedCollection, so the
// storefront never sees a fresh logo next to a stale latestMintUnit while the
// whole-collection aggregation is deferred. The collection row must exist and
// be locked by the caller. As in RefreshLockedCollection, the previous logo and
// banner are retained when no imaged asset remains.
func RefreshLockedCollectionMedia(ctx context.Context, tx pgx.Tx, policy string, markIncomplete bool) error {
	var logo, banner string
	var mint latestMint
	err := tx.QueryRow(ctx, `WITH `+latestMintCTE+`,
media AS(
 SELECT CASE WHEN media_owner_set OR logo LIKE '%/media/%' OR banner LIKE '%/media/%' THEN logo ELSE COALESCE((SELECT image FROM mint),logo) END AS logo,
 CASE WHEN media_owner_set OR logo LIKE '%/media/%' OR banner LIKE '%/media/%' THEN banner ELSE COALESCE((SELECT image FROM mint),banner) END AS banner
 FROM collections WHERE chain='cardano' AND policy_id=$1
)
UPDATE collections SET assets_complete=CASE WHEN $2::boolean THEN false ELSE assets_complete END,logo=media.logo,banner=media.banner,
 body=(body-'latestMintUnit')||CASE WHEN $2::boolean THEN '{"assetsComplete":false}'::jsonb ELSE '{}'::jsonb END||jsonb_build_object('logo',media.logo,'banner',media.banner,'latestMintImage',COALESCE((SELECT image FROM mint),''))
 ||CASE WHEN COALESCE((SELECT is_nft FROM mint),false) THEN jsonb_build_object('latestMintUnit',(SELECT unit FROM mint)) ELSE '{}'::jsonb END
FROM media WHERE chain='cardano' AND policy_id=$1
RETURNING COALESCE(collections.logo,''),COALESCE(collections.banner,''),COALESCE((SELECT image FROM mint),''),COALESCE((SELECT unit FROM mint),''),COALESCE((SELECT is_nft FROM mint),false)`, policy, markIncomplete).Scan(&logo, &banner, &mint.image, &mint.unit, &mint.nft)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// Keep logoUnit/bannerUnit in step with the logo and banner just written.
	return setCollectionMediaUnits(ctx, tx, policy, logo, banner, mint)
}

// Market writes do not change asset metadata, NFT identities, mint bounds or
// owner-selected artwork. Keep their atomic book/volume rollups independent of
// the expensive catalog aggregation, which runs on completed catalog windows.
func RefreshMarketCollection(ctx context.Context, tx pgx.Tx, policy string) error {
	if err := EnsureCollection(ctx, tx, policy); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT policy_id FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, policy); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `WITH book AS(SELECT min(price_num)::text AS floor FROM listings WHERE chain='cardano' AND collection_policy_id=$1 AND price_num>0 AND NOT (body ? 'nativePrice') AND NOT (body ? 'priceAssets') AND ((NOT(body ? 'marketOrder') AND COALESCE(body->>'priceScope','')<>'order') OR market_order_scalar_nft_price(body)) AND COALESCE(body->>'recoveryOnly','false')<>'true'),bids AS(SELECT max(amount_lovelace::numeric)::text AS best FROM offers WHERE chain='cardano' AND policy_id=$1 AND amount_lovelace ~ '^[0-9]+$' AND NOT (body ? 'amountAssets') AND ((NOT(body ? 'marketOrder') AND COALESCE(body->>'priceScope','')<>'order') OR market_order_scalar_nft_price(body)) AND COALESCE(body->>'recoveryOnly','false')<>'true'),volume AS(SELECT COALESCE((SELECT volume_lovelace::text FROM market_volume_totals WHERE chain='cardano' AND policy_id=$1),'0') AS total) UPDATE collections SET floor_lovelace=book.floor,best_bid_lovelace=bids.best,volume_lovelace=volume.total,updated_at=(EXTRACT(EPOCH FROM clock_timestamp())*1000)::bigint,body=body||jsonb_build_object('floorLovelace',book.floor,'bestBidLovelace',bids.best,'volumeLovelace',volume.total) FROM book,bids,volume WHERE chain='cardano' AND policy_id=$1`, policy)
	return err
}

func (db *DB) RefreshHome(ctx context.Context) error {
	return db.WithTx(ctx, func(tx pgx.Tx) error {
		stats := Document{}
		var listingCount, offerCount, collectionBids, collections int64
		var tvl, volume string
		e := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM listings),(SELECT count(*) FROM offers),(SELECT count(*) FROM offers WHERE kind='collection'),(SELECT count(*) FROM collections WHERE nft_count>0),(SELECT COALESCE(sum(amount_lovelace::numeric),0)::text FROM offers),(SELECT COALESCE(sum(price_lovelace::numeric),0)::text FROM sales WHERE sold_at_ms>EXTRACT(EPOCH FROM now()-interval '1 day')*1000)`).Scan(&listingCount, &offerCount, &collectionBids, &collections, &tvl, &volume)
		if e != nil {
			return e
		}
		stats["listingCount"] = listingCount
		stats["offerCount"] = offerCount
		stats["collectionBidCount"] = collectionBids
		stats["collectionCount"] = collections
		stats["offerTvlLovelace"] = tvl
		stats["volume24hLovelace"] = volume
		var lastSale int64
		if e = tx.QueryRow(ctx, `SELECT COALESCE(max(sold_at_ms),0) FROM sales WHERE chain='cardano'`).Scan(&lastSale); e != nil {
			return e
		}
		if lastSale > 0 {
			stats["lastSaleAt"] = lastSale
		}
		stats["updatedAt"] = time.Now().UnixMilli()
		sold := Document{}
		ranked := Document{}
		unique := map[string]Document{}
		// Window 0 is all time: the last resort when no rolling window has a sale.
		for _, days := range []int{1, 7, 30, 90, 0} {
			key := fmt.Sprint(days)
			rows, e := Documents(ctx, tx, `SELECT body FROM (SELECT DISTINCT ON(s.unit) s.body,s.price_lovelace,s.sold_at_ms,s.id FROM sales s LEFT JOIN assets a ON a.chain=s.chain AND a.unit=s.unit WHERE s.chain='cardano' AND COALESCE(s.body->>'priceScope','')<>'order' AND `+ordinaryNFTDiscoverySQL("s.body", "a.quantity", "COALESCE(a.asset_name,NULLIF(substring(s.unit from 57),''),s.body->'asset'->>'assetName')")+` AND ($1=0 OR s.sold_at_ms>EXTRACT(EPOCH FROM now()-make_interval(days=>$1))*1000) ORDER BY s.unit,s.price_lovelace::numeric DESC,s.sold_at_ms DESC,s.id) highest ORDER BY price_lovelace::numeric DESC,sold_at_ms DESC,id LIMIT 100`, days)
			if e != nil {
				return e
			}
			sold[key] = rows
			rows, e = Documents(ctx, tx, `SELECT jsonb_build_object('collection',`+collectionBodySQL("c.body", "c.policy_locked")+`,'volumeLovelace',s.volume::text,'salesCount',s.count) FROM collections c JOIN(SELECT collection_policy_id,sum(price_lovelace::numeric) volume,count(*) count FROM sales WHERE chain='cardano' AND ($1=0 OR sold_at_ms>EXTRACT(EPOCH FROM now()-make_interval(days=>$1))*1000) GROUP BY collection_policy_id) s ON s.collection_policy_id=c.policy_id WHERE c.chain='cardano' AND c.nft_count>0 ORDER BY s.volume DESC,c.policy_id LIMIT 100`, days)
			if e != nil {
				return e
			}
			ranked[key] = rows
			for _, r := range rows {
				c, _ := r["collection"].(map[string]any)
				unique[String(c, "policyId")] = c
			}
		}
		all := []Document{}
		for _, c := range unique {
			all = append(all, c)
		}
		stats["collections"] = all
		stats["topSold"] = sold
		stats["topCollections"] = ranked
		_, e = tx.Exec(ctx, `INSERT INTO home_rollups(scope,body) VALUES('cardano',$1::jsonb) ON CONFLICT(scope) DO UPDATE SET body=EXCLUDED.body`, JSON(stats))
		return e
	})
}

func assetFetchedAt(d Document) int64 {
	if n := Number(d, "fetchedAt"); n > 0 {
		return n
	}
	return time.Now().UnixMilli()
}

// ListingSellerAt is the seller the indexer recorded for the listing of unit at
// the exact outref, or "" when no such listing is indexed. The owner lookup
// uses it when the live venue output's datum has no served preimage yet.
func (db *DB) ListingSellerAt(ctx context.Context, unit, txHash string, index uint32) (string, error) {
	var seller string
	err := db.Pool.QueryRow(ctx, `SELECT seller FROM listings WHERE chain='cardano' AND unit=$1 AND body->'utxo'->>'txHash'=$2 AND body->'utxo'->>'index'=$3 AND seller<>'' ORDER BY listed_at_ms DESC LIMIT 1`, unit, txHash, strconv.FormatUint(uint64(index), 10)).Scan(&seller)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return seller, err
}
