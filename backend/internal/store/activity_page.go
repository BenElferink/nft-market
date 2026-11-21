package store

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/jackc/pgx/v5"
)

var ErrActivityCursor = errors.New("invalid activity cursor")

type ActivityPageOptions struct {
	Chain, Venue, Cursor string
	Limit                int
}

type ActivityPage struct {
	Items      []Document `json:"items"`
	NextCursor *string    `json:"nextCursor"`
}

type activityCursor struct {
	Version int    `json:"v"`
	Chain   string `json:"chain"`
	Venue   string `json:"venue"`
	At      int64  `json:"at"`
	ID      string `json:"id"`
}

func activityScope(o ActivityPageOptions) (string, string) {
	chain, venue := o.Chain, o.Venue
	if chain == "" {
		chain = "cardano"
	}
	if venue == "jpg-v3" {
		venue = "jpg-v2"
	}
	return chain, venue
}

// ValidateActivityCursor rejects malformed cursors and reuse with a different
// filter scope. Cursors carry positions only; they grant no data access.
func ValidateActivityCursor(o ActivityPageOptions) error {
	_, err := decodeActivityCursor(o)
	return err
}

func decodeActivityCursor(o ActivityPageOptions) (*activityCursor, error) {
	if o.Cursor == "" {
		return nil, nil
	}
	if len(o.Cursor) > 4096 {
		return nil, ErrActivityCursor
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(o.Cursor)
	if err != nil {
		return nil, ErrActivityCursor
	}
	var c activityCursor
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	chain, venue := activityScope(o)
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || c.Version != 1 || c.Chain != chain || c.Venue != venue || c.At < 0 || c.ID == "" || len(c.ID) > 2048 || strings.ContainsRune(c.ID, 0) {
		return nil, ErrActivityCursor
	}
	canonical, _ := json.Marshal(c)
	if !bytes.Equal(raw, canonical) {
		return nil, ErrActivityCursor
	}
	return &c, nil
}

func (db *DB) ActivityPage(ctx context.Context, o ActivityPageOptions) (ActivityPage, error) {
	out := ActivityPage{Items: []Document{}}
	cursor, err := decodeActivityCursor(o)
	if err != nil {
		return out, err
	}
	chain, venue := activityScope(o)
	if chain == "midnight" {
		return out, nil
	}
	limit := o.Limit
	if limit < 1 || limit > 100 {
		limit = 36
	}
	position, pageLimit := "", "$3"
	args := []any{chain, venue}
	if cursor != nil {
		// Keep the timestamp bound explicit so the ordered index can seek
		// into deep history even when PostgreSQL uses a generic prepared plan.
		position = " AND a.at_ms <= $4 AND (a.at_ms < $4 OR a.id > $3)"
		pageLimit = "$5"
		args = append(args, cursor.ID, cursor.At)
	}
	args = append(args, limit+1)
	// Suppression is evaluated against the entire chain before LIMIT, rather
	// than against the fetched page. The correlated lookups have dedicated
	// indexes, so deep history does not require loading all activity into Go.
	tx, err := db.Pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	// Historical suppression estimates can trigger seconds of JIT startup
	// for a page that otherwise scans in milliseconds. Keep this setting local
	// to the read-only transaction so pooled connections retain their defaults.
	if _, err = tx.Exec(ctx, `SET LOCAL jit=off`); err != nil {
		return out, err
	}
	rows, err := Documents(ctx, tx, `SELECT a.body || jsonb_build_object(
	 'id',a.id,'atMs',a.at_ms,'kind',a.kind,'chain',a.chain,
	 'unit',COALESCE(a.unit,''),'policyId',a.policy_id,
	 'collectionLogo',COALESCE(c.logo,''),'collectionTitle',COALESCE(c.title,''),
	 'name',COALESCE(NULLIF(asset.name,''),a.body->>'name',a.body->>'assetName',''),
	 'image',COALESCE(NULLIF(asset.image,''),a.body->>'image',''))
	 || jsonb_strip_nulls(jsonb_build_object('collectionLogoUnit',c.body->>'logoUnit'))
	 FROM activity a LEFT JOIN collections c ON c.chain=a.chain AND c.policy_id=a.policy_id
	 LEFT JOIN assets asset ON asset.chain=a.chain AND asset.unit=a.unit
	 WHERE a.chain=$1
	 AND `+ordinaryNFTDiscoverySQL("a.body", "asset.quantity", "COALESCE(asset.asset_name,NULLIF(substring(a.unit from 57),''),a.body->'asset'->>'assetName')")+`
	 AND ($2='' OR a.body->>'venue'=$2 OR ($2='jpg-v2' AND a.body->>'venue' IN ('jpg-v2','jpg-v3')))
	 `+position+`
	 AND NOT (a.kind='list' AND EXISTS (
	   SELECT 1 FROM activity suppressor WHERE suppressor.chain=a.chain
	   AND jsonb_typeof(suppressor.body->'suppressListingIds')='array'
	   AND (suppressor.body->'suppressListingIds') ? COALESCE(a.body->>'listingId','')))
	 AND NOT (a.kind='sale' AND EXISTS (
	   SELECT 1 FROM activity accepted WHERE accepted.chain=a.chain AND accepted.kind='accept'
	   AND COALESCE(accepted.body->>'txHash','')=COALESCE(a.body->>'txHash','')
	   AND CASE WHEN COALESCE(a.body->>'orderId','')<>'' THEN accepted.body->>'orderId'=a.body->>'orderId'
	    ELSE COALESCE(accepted.body->>'orderId','')='' AND COALESCE(accepted.unit,'')=COALESCE(a.unit,'') END))
	 ORDER BY a.at_ms DESC,a.id ASC LIMIT `+pageLimit, args...)
	if err != nil {
		return out, err
	}
	if err = tx.Commit(ctx); err != nil {
		return out, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		raw, _ := json.Marshal(activityCursor{Version: 1, Chain: chain, Venue: venue, At: Number(last, "atMs"), ID: String(last, "id")})
		encoded := base64.RawURLEncoding.EncodeToString(raw)
		out.NextCursor = &encoded
	}
	out.Items = presentActivity(rows)
	for _, event := range out.Items {
		// The new card contract adds structured metadata without changing the
		// existing drawer's /activity presentation or navigation.
		event["title"] = String(event, "title")
		if event["amountLovelace"] == nil {
			delete(event, "amountLovelace")
		}
		if event["offerKind"] == "collection" {
			event["title"] = String(event, "collectionTitle")
			if policy := String(event, "policyId"); policy != "" {
				event["href"] = "/collections/cardano/" + policy
			}
		}
	}
	return out, nil
}
