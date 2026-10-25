package rehearsal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/migrations"
	"github.com/jackc/pgx/v5"
)

// This opt-in regression consumes one fresh disposable PG16 server. The same
// loopback/bootstrap guards as the logical rehearsal refuse a reused server,
// production ports, credentials and remote routing before any fixture mutation.
func TestLegacy023ProductionUpgrade(t *testing.T) {
	raw := os.Getenv("AGGRO_LEGACY023_LOCAL_URL")
	if raw == "" {
		t.Skip("AGGRO_LEGACY023_LOCAL_URL absent; fresh local PG16 upgrade not run")
	}
	if _, err := LocalURL(raw); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := Bootstrap(ctx, raw); err != nil {
		t.Fatal(err)
	}
	p, err := connect(ctx, raw, "aggro_migrator", Database)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	files, err := migrations.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".sql") {
			continue
		}
		n, err := strconv.Atoi(file.Name()[:3])
		if err != nil || n > 23 {
			continue
		}
		body, err := migrations.Files.ReadFile(file.Name())
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(body)
		if err := pgx.BeginFunc(ctx, p, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(body)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `INSERT INTO schema_migrations(id,checksum) VALUES($1,$2)`, strings.TrimSuffix(file.Name(), ".sql"), hex.EncodeToString(sum[:]))
			return err
		}); err != nil {
			t.Fatalf("initialize %s: %v", file.Name(), err)
		}
	}
	var initial int
	if err := p.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&initial); err != nil || initial != 22 {
		t.Fatalf("expected actual schema023 baseline: count=%d error=%v", initial, err)
	}
	seed := []string{
		`INSERT INTO chain_history_transactions(transaction_id,slot,outputs) VALUES(repeat('a',64),120,'[{"datum_cbor":"d8799f00ff","quantity":"18446744073709551615"}]')`,
		`INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body) VALUES(repeat('a',64)||'#0',repeat('a',64),0,'local-legacy023',120,ARRAY[repeat('b',56)||'01'],'{"datum_cbor":"d8799f00ff"}')`,
		`INSERT INTO chain_history_datums(hash,cbor) VALUES('b7afc0e9c25e4fa2933e0ed75b11024f44b271223ddeb5e919c9ed09489e29a1','d8799f00ff')`,
		`INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,listed_at_ms,body) VALUES('cardano','legacy023-listing',repeat('b',56),repeat('b',56)||'01','local-legacy-seller',9007199254740993,1,'{"id":"legacy023-listing","priceLovelace":"9007199254740993"}')`,
		`INSERT INTO sales(chain,id,collection_policy_id,unit,sold_at_ms,price_lovelace,body) VALUES('cardano','legacy023-sale',repeat('b',56),repeat('b',56)||'01',1,'9007199254740993','{"id":"legacy023-sale","priceLovelace":"9007199254740993"}')`,
		`INSERT INTO signed_write_receipts(id,created_at) VALUES('legacy023-resync',1)`,
		`INSERT INTO indexer_jobs(id,queue,payload,idempotency_key,claim_token,locked_until,attempts) VALUES('00000000-0000-4000-8000-000000000265','legacy023-claim','{"kind":"fixture-only"}','legacy023-idempotency',41,'2099-01-01',2)`,
	}
	for _, query := range seed {
		if _, err := p.Exec(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	queries := map[string]string{
		"transactions": `SELECT jsonb_build_array(transaction_id,slot,outputs)::text FROM chain_history_transactions ORDER BY transaction_id`,
		"outputs":      `SELECT jsonb_build_array(outref,transaction_id,output_index,address,created_slot,spent_slot,spend_tx,units,body)::text FROM chain_history_outputs ORDER BY outref`,
		"datums":       `SELECT jsonb_build_array(hash,cbor)::text FROM chain_history_datums ORDER BY hash`,
		"listings":     `SELECT to_jsonb(l)::text FROM listings l ORDER BY id`,
		"sales":        `SELECT to_jsonb(s)::text FROM sales s ORDER BY id`,
		"resync":       `SELECT to_jsonb(r)::text FROM signed_write_receipts r ORDER BY id`,
		"claims":       `SELECT jsonb_build_array(id,queue,payload,idempotency_key,claim_token,locked_until,attempts)::text FROM indexer_jobs ORDER BY id`,
	}
	snapshot := func() map[string][]string {
		t.Helper()
		result := map[string][]string{}
		for name, query := range queries {
			rows, err := p.Query(ctx, query)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var value string
				if err := rows.Scan(&value); err != nil {
					rows.Close()
					t.Fatal(err)
				}
				result[name] = append(result[name], value)
			}
			rows.Close()
			if rows.Err() != nil || len(result[name]) != 1 {
				t.Fatalf("legacy fixture coverage %s: count=%d error=%v", name, len(result[name]), rows.Err())
			}
		}
		return result
	}
	before := snapshot()
	inventory, err := Inventory()
	if err != nil {
		t.Fatal(err)
	}
	var expectedUpgrade []string
	var expectedLedger [][2]string
	var latest string
	for _, migration := range inventory {
		if migration.Phase != "transactional" {
			continue
		}
		id := strings.TrimSuffix(migration.ID, ".sql")
		n, err := strconv.Atoi(id[:3])
		if err != nil {
			t.Fatalf("invalid embedded migration identity %q: %v", id, err)
		}
		expectedLedger = append(expectedLedger, [2]string{id, migration.SHA256})
		if n > 23 {
			expectedUpgrade = append(expectedUpgrade, id)
		}
		latest = id[:3]
	}
	db := &store.DB{Pool: p}
	applied, err := db.Migrate(ctx)
	if err != nil || !reflect.DeepEqual(applied, expectedUpgrade) {
		t.Fatalf("production runner upgrade: applied=%v expected=%v error=%v", applied, expectedUpgrade, err)
	}
	rows, err := p.Query(ctx, `SELECT id,checksum FROM schema_migrations ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var actualLedger [][2]string
	for rows.Next() {
		var item [2]string
		if err := rows.Scan(&item[0], &item[1]); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		actualLedger = append(actualLedger, item)
	}
	rows.Close()
	if rows.Err() != nil || !reflect.DeepEqual(actualLedger, expectedLedger) {
		t.Fatalf("actual migration identities/checksums differ from embedded inventory: error=%v", rows.Err())
	}
	if !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("schema023 original bytes/economic/signed/claim data changed")
	}
	unknownQuery := `SELECT count(*)=1 AND bool_and(transaction_index IS NULL AND reference_inputs IS NULL AND required_extra_signatories IS NULL AND spending_inputs IS NULL AND spending_redeemers IS NULL AND transaction_mint IS NULL AND minting_redeemers IS NULL AND validity_interval IS NULL AND transaction_fee IS NULL AND NOT spends_inputs) FROM chain_history_transactions`
	assertUnknown := func(want bool) {
		t.Helper()
		var unknown bool
		if err := p.QueryRow(ctx, unknownQuery).Scan(&unknown); err != nil || unknown != want {
			t.Fatalf("legacy unknown evidence: got=%v want=%v error=%v", unknown, want, err)
		}
	}
	assertUnknown(true)
	var outputUnknown bool
	if err := p.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(created_tx_index IS NULL AND spent_tx_index IS NULL) FROM chain_history_outputs`).Scan(&outputUnknown); err != nil || !outputUnknown {
		t.Fatal("legacy output ordinals became known", err)
	}
	// Negative controls run in rolled-back transactions: a valid changed byte
	// representation and a known-empty/zero claim must invalidate the guards.
	for _, control := range []struct{ query, guard string }{
		{`UPDATE chain_history_transactions SET outputs='[{"datum_cbor":"d8799f1800ff"}]'`, "bytes"},
		{`UPDATE chain_history_transactions SET reference_inputs='[]',transaction_fee='0'`, "unknown"},
	} {
		tx, err := p.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(context.Background())
		if _, err := tx.Exec(ctx, control.query); err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		var value string
		if control.guard == "bytes" {
			err = tx.QueryRow(ctx, queries["transactions"]).Scan(&value)
			if err != nil || value == before["transactions"][0] {
				t.Fatal("changed original bytes escaped comparison", err)
			}
		} else {
			var unknown bool
			if err := tx.QueryRow(ctx, unknownQuery).Scan(&unknown); err != nil || unknown {
				t.Fatal("known empty/zero escaped legacy unknown guard", err)
			}
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
	assertUnknown(true)
	if !reflect.DeepEqual(before, snapshot()) {
		t.Fatal("negative control rollback changed original state")
	}
	if applied, err := db.Migrate(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("upgrade replay was not a no-op: applied=%v error=%v", applied, err)
	}
	var invalid int
	if err := p.QueryRow(ctx, `SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid=i.indrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN('public','console_auth','console_observe') AND (NOT i.indisvalid OR NOT i.indisready)`).Scan(&invalid); err != nil || invalid != 0 {
		t.Fatal("upgrade left invalid/unready indexes", err)
	}
	concurrent := 0
	for _, migration := range inventory {
		if migration.Phase != "concurrent-after-transactional" {
			continue
		}
		concurrent++
		var ready bool
		if err := p.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relname=$1 AND i.indisvalid AND i.indisready)`, migration.Index).Scan(&ready); err != nil || !ready {
			t.Fatalf("expected concurrent index %s is missing or unready: %v", migration.Index, err)
		}
	}
	if concurrent == 0 {
		t.Fatal("concurrent-index inventory is empty")
	}
	t.Logf("schema023->%s: 22 immutable baseline migrations, %d exact production upgrades, %d ledger identities/checksums, 7 preserved legacy groups, 2 rolled-back negative controls; %d expected concurrent indexes ready", latest, len(expectedUpgrade), len(actualLedger), concurrent)
}
