package baseline

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// This additive operational index never changes the immutable baseline receipt.
//
//go:embed upgrades/metadata-datum-index-v1.sql
var metadataDatumIndexSQL string

func VerifyMetadataDatumIndex(ctx context.Context, q Querier) error {
	var valid bool
	err := q.QueryRow(ctx, `SELECT i.indisvalid AND i.indisready AND i.indislive AND NOT i.indisunique AND NOT i.indisexclusion
 AND i.indrelid='catalogue.chain_history_outputs'::regclass AND c.relowner=(SELECT datdba FROM pg_catalog.pg_database WHERE datname=current_database())
 AND pg_catalog.pg_get_indexdef(i.indexrelid)='CREATE INDEX chain_history_datum_metadata_page ON catalogue.chain_history_outputs USING btree (((body ->> ''datum_hash''::text)), outref)'
 FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid=i.indexrelid
 WHERE i.indexrelid=pg_catalog.to_regclass('catalogue.chain_history_datum_metadata_page')`).Scan(&valid)
	if err != nil || !valid {
		return errors.New("required metadata datum paging index unavailable or differs")
	}
	return nil
}

// InstallMetadataDatumIndex requires temporary owner access and an idle platform
// fence. It refuses any existing mismatched/invalid index, never drops objects,
// and runs the static concurrent artifact outside a transaction.
func InstallMetadataDatumIndex(ctx context.Context, conn *pgx.Conn) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	if err := verifyOwner(ctx, conn); err != nil {
		return false, err
	}
	if err := VerifyIdentity(ctx, conn); err != nil {
		return false, err
	}
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, lockKey).Scan(&locked); err != nil || !locked {
		return false, errors.New("metadata index owner lock unavailable")
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_, _ = conn.Exec(cleanup, `SELECT pg_advisory_unlock($1)`, lockKey)
	}()
	var idle bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(1095191378)`).Scan(&idle); err != nil || !idle {
		return false, errors.New("metadata index maintenance fence unavailable")
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_, _ = conn.Exec(cleanup, `SELECT pg_advisory_unlock(1095191378)`)
	}()
	if err := conn.QueryRow(ctx, `SELECT kind='' FROM operations.platform_change_fence WHERE singleton`).Scan(&idle); err != nil || !idle {
		return false, errors.New("metadata index maintenance is active")
	}
	var exists bool
	if err := conn.QueryRow(ctx, `SELECT to_regclass('catalogue.chain_history_datum_metadata_page') IS NOT NULL`).Scan(&exists); err != nil {
		return false, err
	}
	if exists {
		return false, VerifyMetadataDatumIndex(ctx, conn)
	}
	if _, err := conn.Exec(ctx, metadataDatumIndexSQL); err != nil {
		return false, errors.New("metadata index installation failed; inspect any invalid index before retrying")
	}
	return true, VerifyMetadataDatumIndex(ctx, conn)
}
