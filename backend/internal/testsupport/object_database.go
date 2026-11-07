// Package testsupport contains guarded disposable PostgreSQL18 test fixtures.
package testsupport

import (
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"
)

// ObjectDatabase refuses production targets and installs only the fresh baseline.
func ObjectDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return testdb.OpenNamed(t, "OBJECT_TEST_DATABASE_URL", "aggro_object_ci")
}
