package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// The desk lists a collection's NFTs in keyset pages (#267). Rows come from two
// streams that partition the collection exactly:
//
//   - L, listing-backed rows: every market_listing_assets row of the policy
//     joined to its asset, plus quantity-one listings without an asset row. This
//     is O(listings), so its bodies, filters and order are built as before.
//   - U, unlisted NFTs: the policy's NFTs with no such listing row, read in
//     index order from assets_desk_name, so a page reads O(limit) rows.
//
// Both are cut after the cursor, limited, merged on the full sort key and
// limited again; jsonb is built for U rows only after the merge. Sort keys, in
// SQL collation (Go never compares them):
//
//	price asc   listed DESC, price ASC,  lname, aname, id
//	price desc  listed DESC, price DESC, lname, aname, id
//	name asc    lname ASC,  aname ASC,  id ASC
//	name desc   lname DESC, aname DESC, id DESC
//
// lname is the lower-cased display name, or the hex asset name when it is
// missing or empty (as an unlisted NFT displays it), cut to 256 characters
// (see deskUnlistedName), aname the hex asset name (the unit's suffix within one
// policy) and id the row's body id. U rows are unlisted, priced 0 and have id
// 'asset:'||unit.

// ErrDeskCursor is a malformed cursor, or one from another query.
var ErrDeskCursor = errors.New("invalid desk cursor")

// MaxDeskOffset bounds legacy offset paging: the storefront feed ends at 10,000
// rows, and an offset page reads offset+limit rows of each stream.
const MaxDeskOffset = 10000

type deskCursor struct {
	Version int    `json:"v"`
	Sort    string `json:"s"`
	Dir     string `json:"d"`
	Scope   string `json:"f"`
	Listed  bool   `json:"l"`
	Price   string `json:"p"`
	Name    string `json:"n"`
	Asset   string `json:"a"`
	ID      string `json:"i"`
}

// deskCursorPrice is numeric text as PostgreSQL prints it. Only the raw size
// bounds the key fields: each is a bound parameter, and a check stricter than
// the data would turn a real row's cursor into a permanent 400.
var deskCursorPrice = regexp.MustCompile(`^(-?[0-9]+(\.[0-9]+)?|NaN|-?Infinity)$`)

// deskScope digests the filters a cursor belongs to; traits are order-free.
func deskScope(policy string, o BrowseOptions) string {
	pairs := make([]string, 0, len(o.Traits))
	for _, t := range o.Traits {
		pair, _ := json.Marshal([]string{String(t, "trait"), String(t, "value")})
		pairs = append(pairs, string(pair))
	}
	sort.Strings(pairs)
	scope, _ := json.Marshal([]any{policy, o.Query, o.Venue, pairs})
	sum := sha256.Sum256(scope)
	return hex.EncodeToString(sum[:8])
}

// ValidateDeskCursor rejects malformed cursors and reuse with another sort,
// direction or filter set. Cursors carry positions only; they grant no access.
func ValidateDeskCursor(policy string, o BrowseOptions) error {
	_, err := decodeDeskCursor(policy, o)
	return err
}

func decodeDeskCursor(policy string, o BrowseOptions) (*deskCursor, error) {
	if o.Cursor == "" {
		return nil, nil
	}
	if len(o.Cursor) > 8192 {
		return nil, ErrDeskCursor
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(o.Cursor)
	if err != nil {
		return nil, ErrDeskCursor
	}
	var c deskCursor
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || c.Version != 1 || c.Sort != o.Sort || c.Dir != o.Direction || c.Scope != deskScope(policy, o) ||
		!deskCursorPrice.MatchString(c.Price) || c.ID == "" || strings.ContainsRune(c.ID+c.Name+c.Asset, 0) {
		return nil, ErrDeskCursor
	}
	canonical, _ := json.Marshal(c)
	if !bytes.Equal(raw, canonical) {
		return nil, ErrDeskCursor
	}
	return &c, nil
}

func encodeDeskCursor(c deskCursor) string {
	raw, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// priceSign is the sign of a cursor price against U's constant 0. NaN sorts
// above every number in PostgreSQL.
func priceSign(price string) int {
	switch price {
	case "NaN", "Infinity":
		return 1
	case "-Infinity":
		return -1
	}
	r, ok := new(big.Rat).SetString(price)
	if !ok {
		return 1
	}
	return r.Sign()
}

const deskNFT = `left(lower(a.asset_name),8) NOT IN ('000643b0','0014df10','001bc280')`

// deskListedRows is stream L before filters and ordering. Bodies, prices and the
// listed predicate are exactly the pre-keyset desk's (archived NFT-446).
// The asset side is reached only through each listing's unit (assets_pkey), at
// O(listings) cost, whatever plan is chosen:
//   - "left(a.unit,56)=$1" is a.policy_id=$1 (an asset's policy is its unit's
//     prefix), but no index can drive from it: a cached generic plan otherwise
//     hash-joined every asset of the policy, 200k rows for 2,000 listings;
//   - "quantity IS NOT DISTINCT FROM '1'" filters as quantity='1' does without
//     matching the trigram indexes' partial predicate, through which the planner
//     probed the join at ~450 buffers a listing.
const deskListedRows = `SELECT body,listed,price,left(lower(COALESCE(NULLIF(body->>'name',''),aname)),256) AS lname,aname,body->>'id' AS id,asset_name,unit FROM (
 SELECT l.body || jsonb_strip_nulls(jsonb_build_object('name',a.body->>'name','image',a.body->>'image',
    'files',a.body->'files','description',a.body->'description','traits',a.body->'traits')) || CASE WHEN a.body ? 'metadata' THEN jsonb_build_object('metadata',a.body->'metadata') ELSE '{}'::jsonb END
    || CASE WHEN l.body ? 'marketOrder' THEN '{}'::jsonb ELSE jsonb_build_object('asset',(l.body->'asset')||jsonb_build_object('quantity',a.quantity)) END AS body,
  l.price_num AS price,
  ((l.price_num>0 OR l.body ? 'nativePrice' OR l.body ? 'priceAssets' OR l.body ? 'marketOrder' OR l.body->>'recoveryOnly'='true') AND l.seller<>'') AS listed,
  a.asset_name AS aname,a.asset_name,a.unit
 FROM market_listing_assets l JOIN assets a ON a.chain=l.chain AND a.unit=l.unit
 WHERE l.chain='cardano' AND l.collection_policy_id=$1 AND a.chain='cardano' AND left(a.unit,56)=$1 AND a.quantity IS NOT DISTINCT FROM '1' AND ` + deskNFT + `
 UNION ALL
 SELECT l.body,l.price_num,((l.price_num>0 OR l.body ? 'nativePrice' OR l.body ? 'priceAssets' OR l.body->>'recoveryOnly'='true') AND l.seller<>''),
  substr(l.unit,57),l.body->'asset'->>'assetName',l.unit
 FROM listings l WHERE l.chain='cardano' AND l.collection_policy_id=$1 AND NOT(l.body ? 'marketOrder')
 AND l.body->'asset'->>'quantity'='1'
 AND left(lower(l.body->'asset'->>'assetName'),8) NOT IN ('000643b0','0014df10','001bc280')
 AND NOT EXISTS(SELECT 1 FROM assets a WHERE a.chain=l.chain AND a.unit=l.unit)
) r
 WHERE ($2='' OR strpos(lower(body->>'name'),$2)>0 OR strpos(lower(body->>'venue'),$2)>0 OR strpos(lower(asset_name),$2)>0 OR strpos(unit,$2)>0)
 AND ($3='' OR body->>'venue'=$3 OR ($3 IN ('jpg-v2','jpg-v3') AND body->>'venue' IN ('jpg-v2','jpg-v3')))
 AND ($4::jsonb='[]'::jsonb OR COALESCE(body->'traits','[]'::jsonb) @> $4::jsonb)`

// deskUnlistedName is the index's sort expression; queries must repeat it, and
// the index predicate, literally. Names sort on their first 256 characters: a
// btree entry over 2,704 bytes fails the write, and display names are publisher
// text of any length.
const deskUnlistedName = `left(lower(COALESCE(NULLIF(a.name,''),a.asset_name)),256)`

// deskUnlistedBody is the pre-keyset stub body of an unlisted NFT.
const deskUnlistedBody = `jsonb_build_object('id','asset:'||a.unit,'venue','aggro','chain','cardano',
    'utxo',jsonb_build_object('txHash',repeat('0',64),'index',0),
    'asset',jsonb_build_object('unit',a.unit,'policyId',a.policy_id,'assetName',a.asset_name,'quantity',a.quantity),
    'name',COALESCE(NULLIF(a.body->>'name',''),a.asset_name),'image',COALESCE(a.body->>'image',''),
    'priceLovelace','0','seller','','collectionPolicyId',a.policy_id)
    || jsonb_strip_nulls(jsonb_build_object('files',a.body->'files','description',a.body->'description','traits',a.body->'traits')) || CASE WHEN a.body ? 'metadata' THEN jsonb_build_object('metadata',a.body->'metadata') ELSE '{}'::jsonb END`

// deskExecMode plans every page for its own policy. pgx otherwise caches the
// statement and PostgreSQL then keeps a generic plan made for an average policy
// (a few listings, a few hundred NFTs), which can read a whole huge collection.
const deskExecMode = pgx.QueryExecModeExec

// browseDeskAssets returns one page of the desk's NFTs and, when more follow,
// the cursor of the next page.
func (db *DB) browseDeskAssets(ctx context.Context, policy string, o BrowseOptions) ([]Document, string, error) {
	cursor, err := decodeDeskCursor(policy, o)
	if err != nil {
		return nil, "", err
	}
	sql, args := deskAssetsQuery(policy, o, cursor)
	rows, err := db.Pool.Query(ctx, sql, append([]any{deskExecMode}, args...)...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	out, keys := []Document{}, []Document{}
	for rows.Next() {
		var body, key Document
		if err = rows.Scan(ScanDocument(&body), ScanDocument(&key)); err != nil {
			return nil, "", err
		}
		out, keys = append(out, body), append(keys, key)
	}
	if err = rows.Err(); err != nil {
		return nil, "", err
	}
	if len(out) <= o.Limit {
		return out, "", nil
	}
	// The next page starts after the last row returned, not the probe row.
	out, last := out[:o.Limit], keys[o.Limit-1]
	listed, _ := last["l"].(bool)
	next := deskCursor{Version: 1, Sort: o.Sort, Dir: o.Direction, Scope: deskScope(policy, o), Listed: listed,
		Price: String(last, "p"), Name: String(last, "n"), Asset: String(last, "a"), ID: String(last, "i")}
	return out, encodeDeskCursor(next), nil
}

// deskAssetsQuery builds the page statement. Only the predicates a page needs
// are written, so each statement shape plans for its own index bounds; limits
// are validated integers written as literals for the same reason.
func deskAssetsQuery(policy string, o BrowseOptions, cursor *deskCursor) (string, []any) {
	offset := min(max(o.Offset, 0), MaxDeskOffset)
	if cursor != nil {
		offset = 0
	}
	page := o.Limit + 1
	stream := strconv.Itoa(offset + page)
	args := []any{policy, o.Query, o.Venue, string(JSON(o.Traits))}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	byName, desc := o.Sort == "name", o.Direction == "desc"
	var order, uOrder string
	switch {
	case byName && desc:
		order, uOrder = "lname DESC,aname DESC,id DESC", "lname DESC,a.asset_name DESC"
	case byName:
		order, uOrder = "lname,aname,id", "lname,a.asset_name"
	case desc:
		order, uOrder = "listed DESC,price DESC,lname,aname,id", "lname,a.asset_name"
	default:
		order, uOrder = "listed DESC,price,lname,aname,id", "lname,a.asset_name"
	}
	lAfter, uAfter, uSkip := "", "", o.Venue != "" && o.Venue != "aggro"
	if cursor != nil {
		name, asset, id := arg(cursor.Name), arg(cursor.Asset), arg(cursor.ID)
		tail := "(lname,aname,id)>(" + name + "," + asset + "," + id + ")"
		uTail := "(" + deskUnlistedName + ",a.asset_name,'asset:'||a.unit)>(" + name + "," + asset + "," + id + ")"
		if byName && desc {
			tail = strings.Replace(tail, ")>(", ")<(", 1)
			uTail = strings.Replace(uTail, ")>(", ")<(", 1)
		}
		if byName {
			lAfter, uAfter = " AND "+tail, " AND "+uTail
		} else {
			cmp := ">"
			if desc {
				cmp = "<"
			}
			listed, price := arg(cursor.Listed), arg(cursor.Price)+"::numeric"
			lAfter = " AND ((" + listed + " AND NOT listed) OR (listed=" + listed + " AND (price" + cmp + price + " OR (price=" + price + " AND " + tail + "))))"
			// U is unlisted and priced 0: after a listed cursor all of it follows;
			// otherwise the cursor's price decides whether U precedes, ties or follows.
			if !cursor.Listed {
				switch sign := priceSign(cursor.Price); {
				case sign == 0:
					uAfter = " AND " + uTail
				case (sign > 0) != desc:
					uSkip = true
				}
			}
		}
	}
	uFilter := ""
	if q := o.Query; q != "" && !strings.Contains("aggro", q) {
		// The whole name, as the listed stream searches it; only the order is cut.
		uFilter += " AND (strpos(lower(COALESCE(NULLIF(a.name,''),a.asset_name)),$2)>0 OR strpos(lower(a.asset_name),$2)>0 OR strpos(a.unit,$2)>0)"
	}
	if len(o.Traits) > 0 {
		uFilter += " AND COALESCE(a.body->'traits','[]'::jsonb) @> $4::jsonb"
	}
	unlisted := `SELECT NULL::jsonb AS body,false AS listed,0::numeric AS price,lname,aname,'asset:'||unit AS id,unit FROM (
 SELECT ` + deskUnlistedName + ` AS lname,a.asset_name AS aname,a.unit FROM assets a
 WHERE a.policy_id=$1 AND a.chain='cardano' AND a.quantity='1' AND ` + deskNFT + uAfter + uFilter + `
 AND NOT EXISTS(SELECT 1 FROM listings l WHERE l.chain='cardano' AND l.unit=a.unit AND NOT(l.body ? 'marketOrder') AND l.collection_policy_id=left(a.unit,56))
 AND NOT EXISTS(SELECT 1 FROM market_order_members m JOIN listings l ON l.chain=m.chain AND l.id=m.document_id
  WHERE m.chain='cardano' AND m.unit=a.unit AND m.document_kind='listings' AND m.role='offered' AND l.body ? 'marketOrder')
 ORDER BY ` + uOrder + ` LIMIT ` + stream + `) u`
	if uSkip {
		unlisted = `SELECT NULL::jsonb,false,0::numeric,'','','',NULL::text WHERE false`
	}
	sql := `WITH l AS (SELECT body,listed,price,lname,aname,id,NULL::text AS unit FROM (` + deskListedRows + `) r WHERE true` + lAfter + `
 ORDER BY ` + order + ` LIMIT ` + stream + `),
 page AS (SELECT * FROM (SELECT * FROM l UNION ALL ` + unlisted + `) m ORDER BY ` + order + ` LIMIT ` + strconv.Itoa(page) + ` OFFSET ` + strconv.Itoa(offset) + `)
SELECT COALESCE(p.body,` + deskUnlistedBody + `),jsonb_build_object('l',p.listed,'p',p.price::text,'n',p.lname,'a',p.aname,'i',p.id)
 FROM page p LEFT JOIN assets a ON p.unit IS NOT NULL AND a.chain='cardano' AND a.unit=p.unit ORDER BY ` + order
	return sql, args
}
