package baseline

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// AssetsDeskNameIndex orders a collection's unlisted NFTs for the desk's keyset
// pages (#267). Like the metadata datum index it is additive and writes no
// forward-upgrade receipt, so a code rollback needs nothing. The desk query is
// correct without it, only O(policy size), so no runtime refuses to start
// without it.
const AssetsDeskNameIndex = "assets_desk_name"

//go:embed upgrades/assets-desk-name-index-v1.sql
var assetsDeskNameIndexSQL string

// assetsDeskNameIndexDef is pg_get_indexdef of the installed index.
var assetsDeskNameIndexDef = strings.TrimSuffix(strings.Replace(strings.TrimSpace(assetsDeskNameIndexSQL), "CREATE INDEX CONCURRENTLY ", "CREATE INDEX ", 1), ";")

// VerifyAssetsDeskNameIndex is read-only: the index exists, is valid and ready,
// is the exact definition and is owned by the database owner.
func VerifyAssetsDeskNameIndex(ctx context.Context, q Querier) error {
	var valid bool
	err := q.QueryRow(ctx, `SELECT i.indisvalid AND i.indisready AND i.indislive AND NOT i.indisunique AND NOT i.indisexclusion
 AND i.indrelid='catalogue.assets'::regclass AND c.relowner=(SELECT datdba FROM pg_catalog.pg_database WHERE datname=current_database())
 AND pg_catalog.pg_get_indexdef(i.indexrelid)=$1
 FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid=i.indexrelid
 WHERE i.indexrelid=pg_catalog.to_regclass('catalogue.assets_desk_name')`, assetsDeskNameIndexDef).Scan(&valid)
	if err != nil || !valid {
		return errors.New("assets desk name index unavailable or differs")
	}
	return nil
}

// applyAssetsDeskNameIndexTx builds the index inside a fresh install's single
// transaction, where catalogue.assets is empty.
func applyAssetsDeskNameIndexTx(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, assetsDeskNameIndexDef)
	return err
}

// InstallAssetsDeskNameIndex builds the index on an existing database with
// CREATE INDEX CONCURRENTLY, outside a transaction, so reads and writes of
// catalogue.assets continue. It needs the database owner and an idle platform
// fence, holds the maintenance lock for the build, and never drops or repairs
// an index: an existing one is only verified, and an INVALID one left by a
// cancelled build is refused for the operator to inspect. The caller bounds it.
func InstallAssetsDeskNameIndex(ctx context.Context, conn *pgx.Conn) (bool, error) {
	return installIndexConcurrently(ctx, conn, concurrentIndex{
		name: "catalogue." + AssetsDeskNameIndex, label: "assets desk index", sql: assetsDeskNameIndexSQL, verify: VerifyAssetsDeskNameIndex,
	})
}

// concurrentIndex is one additive owner-built index on a live table.
type concurrentIndex struct {
	name, label, sql string
	verify           func(context.Context, Querier) error
}

// installIndexConcurrently is the shared body of the CREATE INDEX CONCURRENTLY
// installers: owner, identity, the baseline lock and an idle platform fence,
// verify-only for an existing index, one build process, and a server-side
// statement_timeout inside the caller's bound.
func installIndexConcurrently(ctx context.Context, conn *pgx.Conn, index concurrentIndex) (bool, error) {
	if err := verifyOwner(ctx, conn); err != nil {
		return false, err
	}
	if err := VerifyIdentity(ctx, conn); err != nil {
		return false, err
	}
	var locked bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, lockKey).Scan(&locked); err != nil || !locked {
		return false, errors.New(index.label + " owner lock unavailable")
	}
	defer unlockQuietly(conn, lockKey)
	var idle bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(1095191378)`).Scan(&idle); err != nil || !idle {
		return false, errors.New(index.label + " maintenance fence unavailable")
	}
	defer unlockQuietly(conn, 1095191378)
	if err := conn.QueryRow(ctx, `SELECT kind='' FROM operations.platform_change_fence WHERE singleton`).Scan(&idle); err != nil || !idle {
		return false, errors.New(index.label + " maintenance is active")
	}
	var exists bool
	if err := conn.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, index.name).Scan(&exists); err != nil {
		return false, err
	}
	if exists {
		return false, index.verify(ctx, conn)
	}
	// One process, no parallel workers: the database serves the API meanwhile.
	if _, err := conn.Exec(ctx, `SET max_parallel_maintenance_workers=0`); err != nil {
		return false, err
	}
	// The caller's bound only closes the client socket; the server would keep
	// building, and holding the fence, until it finished. Stop it server-side
	// first, so a timed-out build ends (leaving an INVALID index) and unlocks.
	if deadline, ok := ctx.Deadline(); ok {
		limit := time.Until(deadline) - 30*time.Second
		if limit < time.Second {
			return false, errors.New(index.label + " bound too short")
		}
		if _, err := conn.Exec(ctx, fmt.Sprintf(`SET statement_timeout=%d`, limit.Milliseconds())); err != nil {
			return false, err
		}
	}
	if _, err := conn.Exec(ctx, index.sql); err != nil {
		return false, errors.New(index.label + " build failed; inspect any invalid index before retrying")
	}
	return true, index.verify(ctx, conn)
}

func unlockQuietly(conn *pgx.Conn, key int64) {
	cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	_, _ = conn.Exec(cleanup, `SELECT pg_advisory_unlock($1)`, key)
}
