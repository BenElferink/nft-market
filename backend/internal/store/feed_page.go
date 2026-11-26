package store

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrFeedPage = errors.New("invalid market feed filters or cursor")

const maxFeedTime int64 = 9007199254740991

type FeedPageOptions struct {
	Chain, Venue, Query, Cursor string
	Limit                       int
	From, To, AsOf              *int64
}
type FeedPage struct {
	Items      []Document `json:"items"`
	NextCursor *string    `json:"nextCursor"`
	HasMore    bool       `json:"hasMore"`
	AsOf       int64      `json:"asOf"`
}
type feedCursor struct {
	Version int    `json:"v"`
	Kind    string `json:"kind"`
	Chain   string `json:"chain"`
	Venue   string `json:"venue"`
	Query   string `json:"q"`
	From    int64  `json:"from"`
	To      int64  `json:"to"`
	AsOf    int64  `json:"asOf"`
	At      int64  `json:"at"`
	ID      string `json:"id"`
}

func feedScope(kind string, o FeedPageOptions) (feedCursor, int, error) {
	c := feedCursor{Version: 1, Kind: kind, Chain: o.Chain, Venue: o.Venue, Query: strings.ToLower(strings.Join(strings.Fields(o.Query), " ")), AsOf: time.Now().UnixMilli()}
	if kind != "listings" && kind != "sales" {
		return c, 0, ErrFeedPage
	}
	if c.Chain == "" {
		c.Chain = "cardano"
	}
	if c.Chain != "cardano" && c.Chain != "midnight" {
		return c, 0, ErrFeedPage
	}
	if c.Venue == "jpg-v3" {
		c.Venue = "jpg-v2"
	}
	switch c.Venue {
	case "", "aggro", "jpg-v2", "wayup", "flipr", "jamonbread", "crashr", "tokhun", "cnftio", "genesishouse", "tokenriot", "spacebudz":
	default:
		return c, 0, ErrFeedPage
	}
	if !utf8.ValidString(o.Query) || utf8.RuneCountInString(o.Query) > 200 || strings.ContainsRune(o.Query, 0) {
		return c, 0, ErrFeedPage
	}
	limit := o.Limit
	if limit == 0 {
		limit = 36
	}
	if limit < 1 || limit > 100 {
		return c, 0, ErrFeedPage
	}
	var position *feedCursor
	if o.Cursor != "" {
		if len(o.Cursor) > 4096 {
			return c, 0, ErrFeedPage
		}
		raw, err := base64.RawURLEncoding.Strict().DecodeString(o.Cursor)
		if err != nil {
			return c, 0, ErrFeedPage
		}
		var parsed feedCursor
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if d.Decode(&parsed) != nil || d.Decode(new(any)) != io.EOF {
			return c, 0, ErrFeedPage
		}
		canonical, _ := json.Marshal(parsed)
		if !bytes.Equal(raw, canonical) || parsed.Version != 1 || parsed.ID == "" || len(parsed.ID) > 2048 || strings.ContainsRune(parsed.ID, 0) {
			return c, 0, ErrFeedPage
		}
		position = &parsed
		c.AsOf = parsed.AsOf
	}
	if o.AsOf != nil {
		c.AsOf = *o.AsOf
	}
	c.To = c.AsOf
	if o.From != nil {
		c.From = *o.From
	}
	if o.To != nil {
		c.To = *o.To
	}
	if c.From < 0 || c.To < c.From || c.AsOf < c.To || c.AsOf > maxFeedTime {
		return c, 0, ErrFeedPage
	}
	if position != nil {
		p := *position
		if p.Kind != c.Kind || p.Chain != c.Chain || p.Venue != c.Venue || p.Query != c.Query || p.From != c.From || p.To != c.To || p.AsOf != c.AsOf || p.At < c.From || p.At > c.To {
			return c, 0, ErrFeedPage
		}
		c.At = p.At
		c.ID = p.ID
	}
	return c, limit, nil
}

// ValidateFeedPage enforces the same scope and cursor rules before database access.
func ValidateFeedPage(kind string, o FeedPageOptions) error {
	_, _, err := feedScope(kind, o)
	return err
}

// MarketFeedPage reads chronological pages without counting the entire match set.
// asOf is a timestamp upper bound, not a snapshot of mutable indexed state.
func (db *DB) MarketFeedPage(ctx context.Context, kind string, o FeedPageOptions) (FeedPage, error) {
	out := FeedPage{Items: []Document{}}
	c, limit, err := feedScope(kind, o)
	if err != nil {
		return out, err
	}
	out.AsOf = c.AsOf
	if c.Chain == "midnight" {
		return out, nil
	}
	table, at, policy := "market_listing_cards", "listed_at_ms", "collection_policy_id"
	if kind == "sales" {
		table = "market_sale_cards"
		at = "sold_at_ms"
	}
	args := []any{c.Chain, c.From, c.To}
	where := []string{"f.chain=$1", "f." + at + ">=$2", "f." + at + "<=$3"}
	param := func(value any) string { args = append(args, value); return fmt.Sprintf("$%d", len(args)) }
	if c.Venue != "" {
		// Both provider versions share the same public filter/cursor scope.
		venue := " IN ('jpg-v2','jpg-v3')"
		if c.Venue != "jpg-v2" {
			venue = "=" + param(c.Venue)
		}
		where = append(where, "f.body->>'venue'"+venue)
		if kind == "listings" {
			// Card projections preserve the source venue. Constrain candidates
			// before their lateral member projection; keep the final card filter
			// and all eligibility checks, without limiting candidates early.
			where = append(where, "f.id IN (SELECT id FROM listings WHERE chain=$1 AND body->>'venue'"+venue+")")
		}
	}
	if c.Query != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(c.Query)
		p := param("%" + escaped + "%")
		membership := "market_order_members m"
		identity := "m.document_kind='listings' AND m.document_id=f.id"
		if kind == "sales" {
			membership, identity = "sale_members m", "m.sale_id=f.id"
		}
		where = append(where, "(f.id ILIKE "+p+" OR f.unit ILIKE "+p+" OR f."+policy+" ILIKE "+p+" OR COALESCE(NULLIF(a.name,''),f.body->>'name','') ILIKE "+p+" OR COALESCE(collection.title,'') ILIKE "+p+
			" OR EXISTS(SELECT 1 FROM "+membership+" LEFT JOIN assets member_asset ON member_asset.chain=m.chain AND member_asset.unit=m.unit LEFT JOIN collections member_collection ON member_collection.chain=m.chain AND member_collection.policy_id=m.policy_id WHERE m.chain=f.chain AND "+identity+" AND (m.unit ILIKE "+p+" OR m.policy_id ILIKE "+p+" OR COALESCE(member_asset.name,'') ILIKE "+p+" OR COALESCE(member_collection.title,'') ILIKE "+p+")))")
	}
	if c.ID != "" {
		p, id := param(c.At), param(c.ID)
		where = append(where, "f."+at+"<="+p+" AND (f."+at+"<"+p+" OR f.id>"+id+")")
	}
	body := `f.body || jsonb_build_object('id',f.id,'chain',f.chain)`
	if kind == "listings" {
		where = append(where, `f.seller<>'' AND ((f.price_num>0 AND f.price_num=trunc(f.price_num) AND f.price_num NOT IN ('NaN'::numeric,'Infinity'::numeric,'-Infinity'::numeric)) OR (f.price_num=0 AND (f.body ? 'marketOrder' OR (jsonb_typeof(f.body->'nativePrice')='object' AND f.body->'nativePrice'->>'policyId' ~ '^[a-f0-9]{56}$' AND f.body->'nativePrice'->>'quantity' ~ '^[1-9][0-9]*$') OR jsonb_array_length(CASE WHEN jsonb_typeof(f.body->'priceAssets')='array' THEN f.body->'priceAssets' ELSE '[]'::jsonb END)>0))) AND COALESCE(f.body->>'recoveryOnly','false')<>'true'`, catalogueCardNFTSQL)
		body += ` || jsonb_strip_nulls(jsonb_build_object('name',a.body->>'name','image',a.body->>'image','files',a.body->'files','description',a.body->>'description','traits',a.body->'traits')) || CASE WHEN a.body ? 'metadata' THEN jsonb_build_object('metadata',a.body->'metadata') ELSE '{}'::jsonb END || CASE WHEN f.body ? 'marketOrder' THEN '{}'::jsonb ELSE jsonb_build_object('asset',(f.body->'asset')||jsonb_build_object('quantity',COALESCE(a.quantity,f.body->'asset'->>'quantity'))) END || jsonb_build_object('seller',f.seller,'priceLovelace',trunc(f.price_num)::text)`
	} else {
		where = append(where, ordinaryNFTDiscoverySQL("f.body", "a.quantity", "COALESCE(a.asset_name,NULLIF(substring(f.unit from 57),''),f.body->'asset'->>'assetName')"))
		body += ` || jsonb_build_object('name',COALESCE(NULLIF(a.name,''),f.body->>'name',''),'image',COALESCE(NULLIF(a.image,''),f.body->>'image',''),'priceLovelace',f.price_lovelace)`
	}
	rows, err := db.Pool.Query(ctx, "SELECT "+body+",f."+at+" FROM "+table+" f LEFT JOIN assets a ON a.chain=f.chain AND a.unit=f.unit LEFT JOIN collections collection ON collection.chain=f.chain AND collection.policy_id=f."+policy+" WHERE "+strings.Join(where, " AND ")+" ORDER BY f."+at+" DESC,f.id ASC LIMIT "+param(limit+1), args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var times []int64
	for rows.Next() {
		var d Document
		var stamp int64
		if err = rows.Scan(ScanDocument(&d), &stamp); err != nil {
			return out, err
		}
		if kind == "listings" {
			delete(d, "listedAt")
			if stamp > 0 {
				d["listedAt"] = time.UnixMilli(stamp).UTC().Format(time.RFC3339Nano)
			}
		} else {
			d["soldAt"] = time.UnixMilli(stamp).UTC().Format(time.RFC3339Nano)
		}
		out.Items = append(out.Items, d)
		times = append(times, stamp)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		out.HasMore = true
		c.At = times[limit-1]
		c.ID = String(out.Items[limit-1], "id")
		raw, _ := json.Marshal(c)
		encoded := base64.RawURLEncoding.EncodeToString(raw)
		out.NextCursor = &encoded
	}
	return out, nil
}
