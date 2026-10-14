package store

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestIncrementalVolumeSurvivesDuplicatesCorrectionsRollbackAndConcurrentSales(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	other := strings.Repeat("b", 56)
	insert := `INSERT INTO sales(chain,id,collection_policy_id,unit,price_lovelace,body) VALUES('cardano',$1,$2,$2||'01',$3,'{}') ON CONFLICT(chain,id) DO UPDATE SET collection_policy_id=EXCLUDED.collection_policy_id,price_lovelace=EXCLUDED.price_lovelace`
	assertVolume := func(policy, want string) {
		t.Helper()
		var got string
		if err := db.Pool.QueryRow(ctx, `SELECT COALESCE((SELECT volume_lovelace::text FROM market_volume_totals WHERE chain='cardano' AND policy_id=$1),'0')`, policy).Scan(&got); err != nil || got != want {
			t.Fatalf("volume %s: got %s want %s: %v", policy, got, want, err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := db.Pool.Exec(ctx, insert, "sale", p, "900719925474099300000"); err != nil {
			t.Fatal(err)
		}
	}
	assertVolume(p, "900719925474099300000")
	if _, err := db.Pool.Exec(ctx, insert, "sale", p, "7"); err != nil {
		t.Fatal(err)
	}
	assertVolume(p, "7")
	if _, err := db.Pool.Exec(ctx, insert, "sale", other, "11"); err != nil {
		t.Fatal(err)
	}
	assertVolume(p, "0")
	assertVolume(other, "11")
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, insert, "rollback", p, "50"); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	assertVolume(p, "0")
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if _, err := db.Pool.Exec(ctx, insert, fmt.Sprintf("sale-%d-%d", i, j), p, "100"); err != nil {
					t.Error(err)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	assertVolume(p, "12000")
	if _, err = db.Pool.Exec(ctx, `DELETE FROM sales WHERE id='sale'`); err != nil {
		t.Fatal(err)
	}
	assertVolume(other, "0")
	if err = db.WithTx(ctx, func(tx pgx.Tx) error { return RefreshMarketCollection(ctx, tx, p) }); err != nil {
		t.Fatal(err)
	}
	collection, err := db.Collection(ctx, p)
	if err != nil || String(collection, "volumeLovelace") != "12000" {
		t.Fatalf("public collection disagrees: %v %v", collection, err)
	}
	// An aborted write must not leak a delta, including after connection death.
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tx, err = conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, insert, "crash", p, "77"); err != nil {
		t.Fatal(err)
	}
	conn.Conn().Close(ctx)
	conn.Release()
	assertVolume(p, "12000")
}

func TestVolumeLookupUsesOneIndexedAggregateWithLargeHistory(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO sales(chain,id,collection_policy_id,unit,price_lovelace,body) SELECT 'cardano','history-'||i,$1,$1||'01','100','{}' FROM generate_series(1,20000) i`, p); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO market_volume_totals(chain,policy_id,volume_lovelace) SELECT 'cardano',lpad(to_hex(i),56,'0'),0 FROM generate_series(1,2000) i; ANALYZE market_volume_totals`); err != nil {
		t.Fatal(err)
	}
	var plan string
	if err := db.Pool.QueryRow(ctx, `EXPLAIN (FORMAT JSON) SELECT volume_lovelace FROM market_volume_totals WHERE chain='cardano' AND policy_id=$1`, p).Scan(&plan); err != nil || !strings.Contains(plan, "Index Scan") {
		t.Fatalf("unindexed volume lookup: %s %v", plan, err)
	}
	if err := db.WithTx(ctx, func(tx pgx.Tx) error { return RefreshMarketCollection(ctx, tx, p) }); err != nil {
		t.Fatal(err)
	}
	collection, err := db.Collection(ctx, p)
	if err != nil || String(collection, "volumeLovelace") != "2000000" {
		t.Fatalf("historical total mismatch: %v %v", collection, err)
	}
}

func TestVolumeAdditiveMigrationBackfillsExistingSales(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	// Recreate an already-indexed pre-004 installation in this isolated test DB.
	if _, err := db.Pool.Exec(ctx, `DROP TRIGGER sales_volume_row ON sales; DROP TRIGGER sales_volume_truncate ON sales;
 DROP FUNCTION maintain_market_volume(); DROP TABLE market_volume_totals;
 DELETE FROM schema_migrations WHERE id='004_market_volume';
 INSERT INTO sales(chain,id,collection_policy_id,unit,price_lovelace,body)
 VALUES('cardano','before-migration','`+p+`','`+p+`01','12345678901234567890','{}')`); err != nil {
		t.Fatal(err)
	}
	applied, err := db.Migrate(ctx)
	if err != nil || len(applied) != 1 || applied[0] != "004_market_volume" {
		t.Fatalf("additive migration: %v %v", applied, err)
	}
	if _, err = db.Pool.Exec(ctx, `UPDATE sales SET price_lovelace='12345678901234567891' WHERE id='before-migration'`); err != nil {
		t.Fatal(err)
	}
	var total string
	if err = db.Pool.QueryRow(ctx, `SELECT volume_lovelace::text FROM market_volume_totals WHERE chain='cardano' AND policy_id=$1`, p).Scan(&total); err != nil || total != "12345678901234567891" {
		t.Fatalf("backfill/trigger mismatch: %s %v", total, err)
	}
}
