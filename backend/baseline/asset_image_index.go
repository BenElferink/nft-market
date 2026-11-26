package baseline

import (
	"context"
	_ "embed"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

// AssetLatestImageIndex serves the latest-mint media lookup (latestMintCTE in
// internal/store/catalog.go, #257). Its keys and predicate are exactly that
// query's. It is additive and optional: no runtime checks for it, it writes no
// forward-upgrade receipt, and dropping it again needs no code change.
const AssetLatestImageIndex = "assets_policy_latest_image"

//go:embed upgrades/asset-latest-image-index-v1.sql
var assetLatestImageIndexSQL string

// assetLatestImageIndexDef is pg_get_indexdef of the installed index.
var assetLatestImageIndexDef = strings.TrimSuffix(strings.Replace(strings.TrimSpace(assetLatestImageIndexSQL), "CREATE INDEX CONCURRENTLY ", "CREATE INDEX ", 1), ";")

// VerifyAssetLatestImageIndex is read-only: the index exists, is valid and
// ready, is the exact definition and is owned by the database owner.
func VerifyAssetLatestImageIndex(ctx context.Context, q Querier) error {
	var valid bool
	err := q.QueryRow(ctx, `SELECT i.indisvalid AND i.indisready AND i.indislive AND NOT i.indisunique AND NOT i.indisexclusion
 AND i.indrelid='catalogue.assets'::regclass AND c.relowner=(SELECT datdba FROM pg_catalog.pg_database WHERE datname=current_database())
 AND pg_catalog.pg_get_indexdef(i.indexrelid)=$1
 FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid=i.indexrelid
 WHERE i.indexrelid=pg_catalog.to_regclass('catalogue.assets_policy_latest_image')`, assetLatestImageIndexDef).Scan(&valid)
	if err != nil || !valid {
		return errors.New("asset latest image index unavailable or differs")
	}
	return nil
}

// InstallAssetLatestImageIndex builds the index with CREATE INDEX CONCURRENTLY
// under the same rules as InstallAssetsDeskNameIndex. The caller bounds it.
func InstallAssetLatestImageIndex(ctx context.Context, conn *pgx.Conn) (bool, error) {
	return installIndexConcurrently(ctx, conn, concurrentIndex{
		name: "catalogue." + AssetLatestImageIndex, label: "asset latest image index", sql: assetLatestImageIndexSQL, verify: VerifyAssetLatestImageIndex,
	})
}
