package store

import (
	"context"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

func TestRuntimePoolRequiresFiniteWorkloadAllocation(t *testing.T) {
	c := config.Config{DatabaseURL: "postgres://fixture:synthetic@dpg-fixture/db", DatabaseServerName: "dpg-fixture", Runtime: config.DatabaseRuntime{Platform: config.RuntimeRender, Mode: config.DatabaseRenderTLS, Workload: "api"}}
	c.DatabaseMaxConnections = config.APIDatabaseMaxConnections + 1
	if _, err := databasePoolConfig(c); err == nil {
		t.Fatal("excess overlap budget admitted")
	}
	c.DatabaseMaxConnections = config.APIDatabaseMaxConnections
	pc, err := databasePoolConfig(c)
	if err != nil || pc.MaxConns != config.APIDatabaseMaxConnections || pc.MinConns != 0 || pc.MaxConnIdleTime != 5*time.Minute {
		t.Fatal("runtime pool bounds", err)
	}
	c.Runtime.Workload = "operator"
	c.DatabaseMaxConnections = 1
	if db, err := Open(context.Background(), c); err == nil || db != nil {
		t.Fatal("runtime API admitted operator")
	}
}
func TestOwnerOperatorIdentityAndNoImplicitBootstrap(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if err = verifyOwnerOperator(ctx, conn.Conn()); err != nil {
		t.Fatal("actual owner unavailable", err)
	}
	if _, err = conn.Exec(ctx, "SET ROLE aggro_render_broker"); err != nil {
		t.Fatal(err)
	}
	if err = verifyOwnerOperator(ctx, conn.Conn()); err == nil {
		t.Fatal("impersonated runtime admitted as owner")
	}
	if _, err = conn.Exec(ctx, "RESET ROLE; DROP TABLE operations.database_identity"); err != nil {
		t.Fatal(err)
	}
	if err = verifyOwnerOperator(ctx, conn.Conn()); err == nil {
		t.Fatal("missing baseline accepted")
	}
	var exists bool
	if err = conn.QueryRow(ctx, "SELECT to_regclass('operations.database_identity') IS NOT NULL").Scan(&exists); err != nil || exists {
		t.Fatal("operator silently installed schema", err)
	}
}
func TestDatabaseCloseContextBoundsCheckedOutWork(t *testing.T) {
	_, raw := integrationDB(t)
	db := singleConnectionDB(t, raw, "")
	conn, err := db.Pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err = db.CloseContext(ctx); err == nil {
		t.Fatal("checked-out work silently closed")
	}
	conn.Release()
	db.Close()
}
