package baseline

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// CollectionTraitFacetsUpgrade is additive, like the metadata datum index: it
// writes no operations.forward_upgrades receipt. Every released image refuses
// an unknown receipt, so a receipt would make a code rollback impossible. The
// objects themselves are verified instead.
const CollectionTraitFacetsUpgrade = "collection-trait-facets-v1"

//go:embed upgrades/collection-trait-facets-v1.sql
var collectionTraitFacetsSQL string

// VerifyCollectionTraitFacets is read-only and works under each runtime role
// that uses the tables: columns, owner, indexes, key and privileges exactly,
// and nothing attached that could alter a write or read. The
// coalesce matters: bool_and skips NULL, which a missing index or ACL yields.
func VerifyCollectionTraitFacets(ctx context.Context, q Querier) error {
	var valid bool
	err := q.QueryRow(ctx, `SELECT count(*)=2 AND bool_and(coalesce(c.relkind='r' AND c.relpersistence='p' AND NOT c.relrowsecurity AND NOT c.relforcerowsecurity
 AND c.relowner=(SELECT datdba FROM pg_catalog.pg_database WHERE datname=current_database())
 AND e.columns=(SELECT string_agg(a.attname||' '||pg_catalog.format_type(a.atttypid,a.atttypmod)||CASE WHEN a.attnotnull THEN '' ELSE ' null' END
   ||CASE WHEN a.atthasdef THEN ' default' ELSE '' END
   ||CASE WHEN a.attidentity<>'' OR a.attgenerated<>'' THEN ' generated' ELSE '' END
   ||CASE WHEN a.attcollation<>(SELECT t.typcollation FROM pg_catalog.pg_type t WHERE t.oid=a.atttypid) THEN ' collate' ELSE '' END,',' ORDER BY a.attnum)
  FROM pg_catalog.pg_attribute a WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped)
 AND e.index_def=(SELECT string_agg(pg_catalog.pg_get_indexdef(i.indexrelid)||CASE WHEN i.indisvalid AND i.indisready THEN '' ELSE ' invalid' END,';') FROM pg_catalog.pg_index i WHERE i.indrelid=c.oid)
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_constraint k WHERE k.conrelid=c.oid AND k.contype NOT IN ('n','p'))
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_trigger t WHERE t.tgrelid=c.oid)
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_rewrite w WHERE w.ev_class=c.oid)
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_inherits h WHERE c.oid IN (h.inhparent,h.inhrelid))
 AND e.privileges=(SELECT string_agg(coalesce(r.rolname,'PUBLIC')||' '||a.privilege_type||CASE WHEN a.is_grantable THEN '*' ELSE '' END,',' ORDER BY coalesce(r.rolname,'PUBLIC') COLLATE "C",a.privilege_type COLLATE "C")
  FROM pg_catalog.aclexplode(c.relacl) a LEFT JOIN pg_catalog.pg_roles r ON r.oid=a.grantee WHERE a.grantee<>c.relowner)
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_attribute a WHERE a.attrelid=c.oid AND a.attacl IS NOT NULL),false))
 FROM (VALUES
  ('collection_trait_facets','chain text,policy_id text,trait text,value text,count bigint',
   'CREATE INDEX collection_trait_facets_policy ON catalogue.collection_trait_facets USING btree (chain, policy_id)',$1::text),
  ('collection_trait_facet_sets','chain text,policy_id text,refreshed_at timestamp with time zone',
   'CREATE UNIQUE INDEX collection_trait_facet_sets_pkey ON catalogue.collection_trait_facet_sets USING btree (chain, policy_id)',$1::text)
 ) e(name,columns,index_def,privileges)
 JOIN pg_catalog.pg_class c ON c.oid=pg_catalog.to_regclass('catalogue.'||e.name)`, collectionTraitFacetsPrivileges).Scan(&valid)
	if err != nil || !valid {
		return errors.New("required collection trait facet tables unavailable or differ")
	}
	return nil
}

const collectionTraitFacetsPrivileges = "aggro_render_api SELECT,aggro_render_backup SELECT," +
	"aggro_render_broker DELETE,aggro_render_broker INSERT,aggro_render_broker SELECT,aggro_render_broker UPDATE"

// ApplyCollectionTraitFacets creates the two empty tables in one short owner
// transaction. It never fills them, replaces them or repairs a differing table;
// the separate, batched backfill command fills them after the runtime rollout.
func ApplyCollectionTraitFacets(ctx context.Context, conn *pgx.Conn) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return false, refusalOf(err)
	}
	defer rollbackQuietly(tx)
	if err = forwardPrelude(ctx, tx); err != nil {
		return false, refusalOf(err)
	}
	if err = VerifyForwardUpgrade(ctx, tx); err != nil {
		return false, &Refusal{"receipt-mismatch"}
	}
	applied, err := applyCollectionTraitFacetsTx(ctx, tx)
	if err != nil {
		return false, refusalOf(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return false, refusalOf(err)
	}
	return applied, nil
}

// applyCollectionTraitFacetsTx assumes forwardPrelude ran in tx.
func applyCollectionTraitFacetsTx(ctx context.Context, tx pgx.Tx) (bool, error) {
	var present bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('catalogue.collection_trait_facets') IS NOT NULL OR to_regclass('catalogue.collection_trait_facet_sets') IS NOT NULL`).Scan(&present); err != nil {
		return false, err
	}
	if !present {
		if _, err := tx.Exec(ctx, collectionTraitFacetsSQL); err != nil {
			return false, err
		}
	}
	if err := VerifyCollectionTraitFacets(ctx, tx); err != nil {
		return false, &Refusal{"post-state-mismatch"}
	}
	return !present, nil
}
