package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestStableLoyaltySeesUnretainedTransactionsAndRejectsPhaseTwoFailures(t *testing.T) {
	for _, deferred := range []bool{false, true} {
		name := "per-block"
		if deferred {
			name = "deferred-collections"
		}
		t.Run(name, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			persist := func(block Block) error {
				return e.DB.WithTx(ctx, func(tx pgx.Tx) error {
					if !deferred {
						return e.persistHistoryBlock(ctx, tx, block)
					}
					policies := map[string]bool{}
					if err := e.persistHistoryBlockDeferred(ctx, tx, block, policies); err != nil {
						return err
					}
					return e.refreshHistoryCollections(ctx, tx, policies)
				})
			}
			activationHash := strings.Repeat("a", 64)
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO loyalty_programs(id,network,activation_slot,activation_hash,enabled) VALUES('test','mainnet',100,$1,true)`, activationHash); err != nil {
				t.Fatal(err)
			}
			if err := persist(Block{Slot: 100, Hash: activationHash}); err != nil {
				t.Fatal(err)
			}
			successful, failed := strings.Repeat("b", 64), strings.Repeat("c", 64)
			for i, hash := range []string{successful, failed} {
				quoteID := strings.Repeat(string(rune('d'+i)), 64)
				if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO loyalty_quotes(id,program_id,network,release_id,payment_address,actor,identity_verified,action,asset_count,operation_fingerprint,confirmed_count,tier,service_lovelace,expires_at,expires_at_slot,body_hash) VALUES($1,'test','mainnet','r','wallet','actor',true,'publish',1,'fingerprint',0,0,5000000,clock_timestamp()+interval '5 minutes',500,$2)`, quoteID, hash); err != nil {
					t.Fatal(err)
				}
				if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO loyalty_candidates(network,body_hash,program_id,quote_id,actor,identity_verified,action,expires_at_slot) VALUES('mainnet',$1,'test',$2,'actor',true,'publish',500)`, hash, quoteID); err != nil {
					t.Fatal(err)
				}
			}
			rawSuccess := historyRawTx(successful, []any{}, []any{}, store.Document{})
			rawFailed := historyRawTx(failed, []any{}, []any{}, store.Document{})
			rawFailed["spends"] = "collaterals"
			rawFailed["collaterals"] = []any{}
			if err := persist(Block{Slot: 150, Hash: strings.Repeat("f", 64), Transactions: []store.Document{rawSuccess, rawFailed}}); err != nil {
				t.Fatal(err)
			}
			var credits, retained int
			var successState, failureState string
			if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM loyalty_credits`).Scan(&credits); err != nil {
				t.Fatal(err)
			}
			if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_transactions`).Scan(&retained); err != nil {
				t.Fatal(err)
			}
			if err := e.DB.Pool.QueryRow(ctx, `SELECT status FROM loyalty_candidates WHERE body_hash=$1`, successful).Scan(&successState); err != nil {
				t.Fatal(err)
			}
			if err := e.DB.Pool.QueryRow(ctx, `SELECT status FROM loyalty_candidates WHERE body_hash=$1`, failed).Scan(&failureState); err != nil {
				t.Fatal(err)
			}
			if credits != 1 || retained != 0 || successState != "confirmed" || failureState != "failed" {
				t.Fatalf("credits=%d retained=%d success=%s failure=%s", credits, retained, successState, failureState)
			}
			// A malformed later ledger record rolls back accounting with the whole block.
			if err := persist(Block{Slot: 200, Hash: strings.Repeat("1", 64), Transactions: []store.Document{{"id": "invalid", "spends": "inputs"}}}); err == nil {
				t.Fatal("malformed block accepted")
			}
			var slot int64
			if err := e.DB.Pool.QueryRow(ctx, `SELECT stable_slot FROM loyalty_programs WHERE id='test'`).Scan(&slot); err != nil || slot != 150 {
				t.Fatal("partial block advanced loyalty watermark", slot, err)
			}
		})
	}
}

func TestCanceledDeferredHistoryDoesNotObserveStable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// A canceled block must return before touching the database or provider.
	if err := (&Engine{}).persistHistoryBlockDeferred(ctx, nil, Block{}, map[string]bool{}); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled history touched stable accounting", err)
	}
}

func TestDiscoveryChainFailureSuspendsLoyalty(t *testing.T) {
	for _, failure := range []string{"rollback", "regression"} {
		t.Run(failure, func(t *testing.T) {
			e := integrationEngine(t)
			admin := restrictedLoyaltyIndexer(t, e)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			e.Provider.Config.HistorySource = "ogmios"
			if _, err := admin.Pool.Exec(ctx, `INSERT INTO loyalty_programs(id,network,activation_slot,activation_hash,enabled,health,stable_slot,stable_hash) VALUES('test','mainnet',0,$1,true,'healthy',150,$1),('other','preprod',0,$1,true,'healthy',150,$1)`, strings.Repeat("a", 64)); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				socket, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer socket.CloseNow()
				next := 0
				for {
					_, raw, err := socket.Read(r.Context())
					if err != nil {
						return
					}
					var q store.Document
					if err = json.Unmarshal(raw, &q); err != nil {
						t.Error(err)
						return
					}
					answer := store.Document{"intersection": "origin"}
					if q["method"] == "nextBlock" {
						if next == 0 {
							answer = batchingBlock(0, 0)
						} else if failure == "rollback" {
							answer = store.Document{"direction": "backward", "point": "origin", "tip": store.Document{"slot": 100000}}
						} else {
							answer = batchingBlock(1, 0)
							answer["tip"] = store.Document{"slot": StabilitySlots + 1}
						}
						next++
					}
					if err = socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": answer})); err != nil {
						return
					}
				}
			}))
			defer server.Close()
			e.Provider.Config.OgmiosURL = server.URL
			want := errHistoryRollback
			if failure == "regression" {
				want = loyalty.ErrChainRegression
			}
			// Recreate the applied-009 privilege state without changing frozen SQL.
			// Before 010, the actual restricted worker cannot invoke suspension.
			if _, err := admin.Pool.Exec(ctx, `REVOKE EXECUTE ON FUNCTION suspend_loyalty_program(text) FROM aggro_indexer; DELETE FROM schema_migrations WHERE id='010_indexer_loyalty_suspension'`); err != nil {
				t.Fatal(err)
			}
			before := loyaltyIndexerPrivileges(t, admin)
			err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"}))
			var denied *pgconn.PgError
			if !errors.Is(err, want) || !errors.As(err, &denied) || denied.Code != "42501" || !strings.Contains(denied.Message, "suspend_loyalty_program") {
				t.Fatalf("pre-010 restricted suspension must fail with 42501: %v", err)
			}
			t.Logf("pre-010 restricted worker: %s (%s)", denied.Message, denied.Code)
			var unchanged string
			if err := admin.Pool.QueryRow(ctx, `SELECT health FROM loyalty_programs WHERE id='test'`).Scan(&unchanged); err != nil || unchanged != "healthy" {
				t.Fatalf("pre-010 failure unexpectedly suspended program: %s %v", unchanged, err)
			}
			applied, err := admin.Migrate(ctx)
			if err != nil || len(applied) != 1 || applied[0] != "010_indexer_loyalty_suspension" {
				t.Fatalf("additive upgrade applied=%v error=%v", applied, err)
			}
			if after := loyaltyIndexerPrivileges(t, admin); after != before {
				t.Fatalf("010 changed table grants or another role's function grants: before=%s after=%s", before, after)
			}
			if applied, err := admin.Migrate(ctx); err != nil || len(applied) != 0 {
				t.Fatalf("migration replay applied=%v error=%v", applied, err)
			}
			if err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"})); !errors.Is(err, want) || errors.As(err, &denied) {
				t.Fatalf("chain failure lost: %v", err)
			}
			var health string
			var stable int64
			var cursors int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT health,stable_slot,(SELECT count(*) FROM chain_history_cursor) FROM loyalty_programs WHERE id='test'`).Scan(&health, &stable, &cursors); err != nil {
				t.Fatal(err)
			}
			if health != "suspended" || stable != 150 || cursors != 0 {
				t.Fatalf("failed discovery changed stable prefix or kept discounts healthy: health=%s stable=%d cursors=%d", health, stable, cursors)
			}
			// The helper is one-way and network-scoped. Repeating it cannot
			// reactivate the program or alter another network's accounting.
			if err := loyalty.Suspend(ctx, e.DB, "mainnet"); err != nil {
				t.Fatal(err)
			}
			var otherHealth, activationHash string
			var activationSlot int64
			if err := admin.Pool.QueryRow(ctx, `SELECT health,activation_slot,activation_hash FROM loyalty_programs WHERE id='test'`).Scan(&health, &activationSlot, &activationHash); err != nil || health != "suspended" || activationSlot != 0 || activationHash != strings.Repeat("a", 64) {
				t.Fatalf("suspension changed program configuration: %s %d %s %v", health, activationSlot, activationHash, err)
			}
			if err := admin.Pool.QueryRow(ctx, `SELECT health FROM loyalty_programs WHERE id='other'`).Scan(&otherHealth); err != nil || otherHealth != "healthy" {
				t.Fatalf("suspension crossed networks: %s %v", otherHealth, err)
			}
		})
	}
}

// integrationEngine already verifies the loopback test database/peer and holds
// the shared destructive-fixture lock. Create the role before replaying grants.
func restrictedLoyaltyIndexer(t *testing.T, e *Engine) *store.DB {
	t.Helper()
	ctx := context.Background()
	admin := e.DB
	var exists bool
	if err := admin.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer')`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		if _, err := admin.Pool.Exec(ctx, `CREATE ROLE aggro_indexer NOSUPERUSER NOCREATEDB NOCREATEROLE`); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := admin.Pool.Exec(context.Background(), `DROP OWNED BY aggro_indexer; DROP ROLE aggro_indexer`); err != nil {
				t.Error(err)
			}
		})
	}
	if _, err := admin.Pool.Exec(ctx, `DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil || u == nil {
		t.Fatal("invalid guarded test database URL", err)
	}
	pc, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		t.Fatal(err)
	}
	pc.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `SET ROLE aggro_indexer`)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var role string
	var superuser bool
	if err := pool.QueryRow(ctx, `SELECT current_user,rolsuper FROM pg_roles WHERE rolname=current_user`).Scan(&role, &superuser); err != nil || role != "aggro_indexer" || superuser {
		t.Fatalf("worker does not use restricted PostgreSQL role: %s superuser=%v %v", role, superuser, err)
	}
	e.DB = &store.DB{Pool: pool}
	e.Queue = queue.Queue{DB: e.DB}
	return admin
}

func loyaltyIndexerPrivileges(t *testing.T, admin *store.DB) string {
	t.Helper()
	// Migration 007 already gives the trusted accounting role table UPDATE.
	// This test proves 010 adds only helper EXECUTE, not that preexisting role
	// authority cannot reactivate or reconfigure a program through direct SQL.
	var snapshot string
	err := admin.Pool.QueryRow(context.Background(), `SELECT jsonb_build_array(
	 (SELECT jsonb_agg(jsonb_build_array(c.relname,c.relacl::text) ORDER BY c.relname) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relkind IN ('r','S')),
	 (SELECT jsonb_agg(jsonb_build_array(a.grantor,a.grantee,a.privilege_type,a.is_grantable) ORDER BY a.grantee,a.privilege_type) FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace CROSS JOIN LATERAL aclexplode(p.proacl) a WHERE n.nspname='public' AND p.proname='suspend_loyalty_program' AND a.grantee<>'aggro_indexer'::regrole)
	)::text`).Scan(&snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
