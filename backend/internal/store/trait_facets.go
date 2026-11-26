package store

import (
	"context"
	"sort"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// Until a policy's first refresh or backfill writes its facets, the desk
// aggregates them only if the policy has at most this many asset and listing
// rows. A larger one shows no trait filters for that interval: aggregating it
// would spend the desk's whole timeout and fail the page.
const liveTraitFacetLimit = 25000

// Trait text is publisher-controlled and paths repeat per leaf, so a few
// megabytes of chain metadata can expand to hundreds of megabytes of it. A set
// over any bound is computed as empty: it could not be used as a filter list,
// and serving it would exhaust the desk's timeout or the API's memory.
//
// Bytes are counted per pair as Go's encoder writes them, which can be six
// times the text. Each distinct name costs the response an object, so names are
// bounded too (to as many as one asset can have). At these bounds one response
// peaked near 136 MB of heap. A 164k-asset collection with a short unique value
// on every asset is inside all three.
const (
	maxTraitFacetPairs = 250000
	maxTraitFacetNames = 4096
	maxTraitFacetBytes = 16 << 20
)

// collectionTraitPairsSQL yields (trait, value, count) for exactly the rows
// the desk lists for policy $1 (browse_desk.go), where count is the number of units with
// that pair. It avoids building each row's jsonb. Those rows take their traits:
//   - from the asset, null-stripped as the desk does;
//   - from a plain listing, if the asset has no traits or a JSON null. A market
//     order's projection only ever repeats the asset's traits, so adds nothing;
//   - from a plain quantity-one listing whose unit has no asset row.
//
// OFFSET 0 makes the second branch probe listings by unit for this policy's
// assets. As a plain join the planner read every policy's listings instead.
const collectionTraitPairsSQL = `SELECT trait,value,count(*) AS count FROM (
 SELECT p.trait,p.value FROM assets a CROSS JOIN LATERAL (
  SELECT DISTINCT t->>'trait' AS trait,t->>'value' AS value
  FROM jsonb_array_elements(CASE WHEN jsonb_typeof(a.body->'traits')='array' THEN jsonb_strip_nulls(a.body->'traits') ELSE '[]'::jsonb END) t
 ) p
 WHERE a.chain='cardano' AND a.policy_id=$1 AND a.quantity='1'
 AND left(lower(a.asset_name),8) NOT IN ('000643b0','0014df10','001bc280')
 UNION ALL
 SELECT listed.trait,listed.value FROM (
  SELECT DISTINCT f.unit,t->>'trait' AS trait,t->>'value' AS value FROM (
   SELECT a.unit,own.traits FROM assets a CROSS JOIN LATERAL (
    SELECT l.body->'traits' AS traits FROM listings l
    WHERE l.chain=a.chain AND l.unit=a.unit AND NOT(l.body ? 'marketOrder') OFFSET 0
   ) own
   WHERE a.chain='cardano' AND a.policy_id=$1 AND a.quantity='1'
   AND left(lower(a.asset_name),8) NOT IN ('000643b0','0014df10','001bc280')
   AND COALESCE(jsonb_typeof(a.body->'traits'),'null')='null'
   UNION ALL
   SELECT l.unit,l.body->'traits' FROM listings l
   WHERE l.chain='cardano' AND l.collection_policy_id=$1 AND NOT(l.body ? 'marketOrder')
   AND l.body->'asset'->>'quantity'='1'
   AND left(lower(l.body->'asset'->>'assetName'),8) NOT IN ('000643b0','0014df10','001bc280')
   AND NOT EXISTS(SELECT 1 FROM assets a WHERE a.chain=l.chain AND a.unit=l.unit)
  ) f CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(f.traits)='array' THEN f.traits ELSE '[]'::jsonb END) t
 ) listed
) pairs WHERE trait NOT IN ('Collection','Name','Policy') AND value<>'' GROUP BY trait,value`

// boundedTraitPairsSQL is the set the desk may show, stored or live.
var boundedTraitPairsSQL = `WITH pairs_all AS MATERIALIZED (` + collectionTraitPairsSQL + `)
 SELECT trait,value,count FROM pairs_all WHERE (
  SELECT count(*)<=` + strconv.Itoa(maxTraitFacetNames) + `
   AND COALESCE(sum(pairs),0)<=` + strconv.Itoa(maxTraitFacetPairs) + `
   AND COALESCE(sum(bytes),0)<=` + strconv.Itoa(maxTraitFacetBytes) + `
  FROM (SELECT count(*) AS pairs,sum(` + encodedBytesSQL("trait") + `+` + encodedBytesSQL("value") + `) AS bytes FROM pairs_all GROUP BY trait) names)`

// encodedBytesSQL is a string's length as encoding/json writes it. to_json
// covers quotes, backslashes and controls; Go also escapes <, >, &, U+2028 and
// U+2029, each to six bytes.
func encodedBytesSQL(column string) string {
	return `(octet_length(to_json(` + column + `)::text)
   +5*(octet_length(` + column + `)-octet_length(translate(` + column + `,'<>&','')))
   +(octet_length(` + column + `)-octet_length(translate(` + column + `,U&'\2028\2029',''))))`
}

// refreshTraitFacetsSQL writes only the difference, so an unchanged refresh of
// a large collection does not rewrite its whole set. The FULL JOIN can only be
// a hash or merge join: a nested loop would be quadratic while the new table
// has no statistics. ctid is stable here because the collection row lock
// serializes writers and all parts share this statement's snapshot. No index
// can key trait and value, which have no length bound.
//
// The delete joins on ctid alone. ctid=ANY(ARRAY(...)) plans as a linear array
// search per row, and a chain/policy predicate would let an underestimated
// index scan drive a nested loop over changes; both are quadratic. It is also
// never cached: see traitFacetsExecMode.
//
// The delete runs before the insert, forced by added's read of removed. A table
// analysed with a handful of rows can make the delete a sequential scan per
// change, which must not also read every tuple this statement just inserted.
var refreshTraitFacetsSQL = `WITH next AS (` + boundedTraitPairsSQL + `),
have AS (SELECT ctid AS id,trait,value,count FROM collection_trait_facets WHERE chain='cardano' AND policy_id=$1),
changes AS MATERIALIZED (
 SELECT have.id,next.trait,next.value,next.count FROM next
 FULL JOIN have ON have.trait=next.trait AND have.value=next.value AND have.count=next.count
 WHERE have.id IS NULL OR next.count IS NULL
), removed AS (
 DELETE FROM collection_trait_facets stale USING changes WHERE stale.ctid=changes.id RETURNING 1
), added AS (
 INSERT INTO collection_trait_facets(chain,policy_id,trait,value,count)
 SELECT 'cardano',$1,trait,value,count FROM changes
 WHERE count IS NOT NULL AND (SELECT count(*) FROM removed)>=0
)
INSERT INTO collection_trait_facet_sets(chain,policy_id,refreshed_at) VALUES('cardano',$1,clock_timestamp())
ON CONFLICT(chain,policy_id) DO UPDATE SET refreshed_at=EXCLUDED.refreshed_at`

// traitFacetsExecMode plans each facet statement for its policy and the tables'
// present size. pgx otherwise caches it, PostgreSQL then keeps a generic plan,
// and one made while the new tables were empty scans every policy's rows
// (quadratically, for the delete) however large they grow.
const traitFacetsExecMode = pgx.QueryExecModeExec

// RefreshLockedTraitFacets replaces one policy's facet set atomically: readers
// see the previous set or the new one. The caller holds the collection row lock
// in tx, taken by an earlier statement so this one's snapshot follows the lock.
func RefreshLockedTraitFacets(ctx context.Context, tx pgx.Tx, policy string) error {
	_, err := tx.Exec(ctx, refreshTraitFacetsSQL, traitFacetsExecMode, policy)
	return err
}

// storedTraitFacetsSQL reads the marker and the set in one snapshot. No row
// means never computed; one row with NULLs means computed and empty.
const storedTraitFacetsSQL = `SELECT f.trait,f.value FROM collection_trait_facet_sets s
 LEFT JOIN collection_trait_facets f ON f.chain=s.chain AND f.policy_id=s.policy_id
 WHERE s.chain='cardano' AND s.policy_id=$1`

// traitFacetSizeSQL reads at most $2 entries from each policy index. The ORDER
// BY keeps a large share of the table from becoming a sequential scan.
const traitFacetSizeSQL = `SELECT (SELECT count(*) FROM (SELECT fetched_at FROM assets WHERE chain='cardano' AND policy_id=$1 ORDER BY fetched_at DESC LIMIT $2) a)
 +(SELECT count(*) FROM (SELECT listed_at_ms FROM listings WHERE chain='cardano' AND collection_policy_id=$1 ORDER BY listed_at_ms DESC LIMIT $2) l)`

var liveTraitFacetsSQL = `SELECT trait,value FROM (` + boundedTraitPairsSQL + `) live`

// collectionTraitFacets returns whole-collection facets, sorted by bytes.
func (db *DB) collectionTraitFacets(ctx context.Context, policy string) ([]Document, error) {
	values, stored, err := db.traitValues(ctx, storedTraitFacetsSQL, policy)
	if err != nil {
		return nil, err
	}
	if !stored {
		var size int64
		if err := db.Pool.QueryRow(ctx, traitFacetSizeSQL, policy, liveTraitFacetLimit+1).Scan(&size); err != nil {
			return nil, err
		}
		if size <= liveTraitFacetLimit {
			if values, _, err = db.traitValues(ctx, liveTraitFacetsSQL, policy); err != nil {
				return nil, err
			}
		}
	}
	facets := make([]Document, 0, len(values))
	for trait, list := range values {
		sort.Strings(list)
		facets = append(facets, Document{"trait": trait, "values": list})
	}
	sort.Slice(facets, func(i, j int) bool { return String(facets[i], "trait") < String(facets[j], "trait") })
	return facets, nil
}

// traitValues groups (trait, value) rows and reports whether any row came back.
func (db *DB) traitValues(ctx context.Context, query, policy string) (map[string][]string, bool, error) {
	rows, err := db.Pool.Query(ctx, query, traitFacetsExecMode, policy)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	values, found := map[string][]string{}, false
	for rows.Next() {
		var trait, value *string
		if err := rows.Scan(&trait, &value); err != nil {
			return nil, false, err
		}
		found = true
		if trait != nil && value != nil {
			values[*trait] = append(values[*trait], *value)
		}
	}
	return values, found, rows.Err()
}
