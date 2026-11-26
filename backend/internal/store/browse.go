package store

import (
	"context"
	"time"
)

// BrowseOptions are validated at the HTTP boundary. Ordering is still selected
// from fixed SQL fragments here; no caller-supplied SQL is interpolated.
type BrowseOptions struct {
	Query, Policy, Sort, Direction, Venue, View string
	Traits                                      []Document
	Limit, Offset                               int
	// Cursor is the desk's opaque nextAssetCursor; it excludes Offset.
	Cursor string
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
	 ORDER BY `+order+` `+dir+`,COALESCE(nft_count,0) DESC,lower(title),policy_id LIMIT $4 OFFSET $5`, after, o.Query, o.Policy, o.Limit, o.Offset)
}

func (db *DB) BrowseDesk(ctx context.Context, policy string, o BrowseOptions) (Document, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	collection, err := db.Collection(ctx, policy)
	if err != nil {
		return nil, err
	}
	rows, offers, facets := []Document{}, []Document{}, []Document{}
	moreAssets, moreOffers := false, false
	var nextAssets string
	if collection != nil && o.View != "offers" {
		rows, nextAssets, err = db.browseDeskAssets(ctx, policy, o)
		if err != nil {
			return nil, err
		}
		moreAssets = nextAssets != ""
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
		facets, err = db.collectionTraitFacets(ctx, policy)
		if err != nil {
			return nil, err
		}
	}
	image, unit := "", ""
	if collection != nil {
		image, unit, err = db.collectionLatestMint(ctx, policy, collection)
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
	if nextAssets != "" {
		out["nextAssetCursor"] = nextAssets
	}
	return out, nil
}
