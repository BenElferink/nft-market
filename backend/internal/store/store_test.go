package store

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

func integrationDB(t *testing.T) (*DB, string) {
	t.Helper()
	return &DB{Pool: testdb.Open(t)}, os.Getenv("TEST_DATABASE_URL")
}
func TestDatabaseURLRejectsTLSAndHostOverrides(t *testing.T) {
	for _, query := range []string{"host=remote.example", "hostaddr=192.0.2.1", "options=-c%20statement_timeout%3D0", "sslmode=disable", "sslrootcert=/tmp/ca", "ssl=no-verify"} {
		c := config.Config{DatabaseURL: "postgresql://qa@dpg-fixture/qa?" + query, DatabaseServerName: "dpg-fixture", Runtime: config.DatabaseRuntime{Platform: config.RuntimeRender, Mode: config.DatabaseRenderTLS, Workload: "api"}}
		if _, err := databasePoolConfig(c); err == nil || !strings.Contains(err.Error(), "may not override") {
			t.Fatal("database policy override accepted", err)
		}
	}
}
func TestDatabaseRefusesImplicitAndLocalProductionModes(t *testing.T) {
	for _, c := range []config.Config{{DatabaseURL: "postgresql://qa@127.0.0.1/aggro_go_ci"}, {DatabaseURL: "postgresql://qa@127.0.0.1/aggro_go_ci", DatabaseServerName: "127.0.0.1", Runtime: config.DatabaseRuntime{Platform: config.RuntimeRender, Mode: config.DatabaseRenderTLS, Workload: "api"}}} {
		if db, err := Open(context.Background(), c); err == nil || db != nil {
			t.Fatal("implicit or local production pool admitted")
		}
	}
}

func reopenIntegrationDB(ctx context.Context, db *DB) (*DB, error) {
	pool, err := pgxpool.NewWithConfig(ctx, db.Pool.Config().Copy())
	if err != nil {
		return nil, err
	}
	return &DB{Pool: pool}, nil
}
