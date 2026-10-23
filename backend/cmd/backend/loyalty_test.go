package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

func loyaltyOperatorFixture(t *testing.T) *store.DB {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL absent; loyalty operator PostgreSQL integration not run")
	}
	u, err := url.Parse(raw)
	if err != nil || !config.Loopback(u.Hostname()) || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("requires isolated loopback aggro_go_ci")
	}
	ctx := context.Background()
	db, err := store.Open(ctx, config.Config{DatabaseURL: raw})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	for {
		var locked bool
		if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(714903518)`).Scan(&locked); err != nil {
			conn.Release()
			db.Close()
			t.Fatal(err)
		}
		if locked {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Cleanup(func() {
		conn.Exec(ctx, `SELECT pg_advisory_unlock(714903518)`)
		conn.Release()
		db.Close()
	})
	if _, err := db.Pool.Exec(ctx, `DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestLoyaltyOperatorActivationAndRecoveryGuards(t *testing.T) {
	db := loyaltyOperatorFixture(t)
	ctx := context.Background()
	hash := strings.Repeat("a", 64)
	watchHash := sha256.Sum256([]byte("historical-references-and-body-signers-v2\nmainnet"))
	if _, err := db.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',1,100,$1,$2,100,0)`, hash, hex.EncodeToString(watchHash[:])); err != nil {
		t.Fatal(err)
	}
	var advanceCursor atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var request struct {
				ID     int    `json:"id"`
				Method string `json:"method"`
				Params struct {
					Points []store.Document `json:"points"`
				} `json:"params"`
			}
			if err := json.Unmarshal(raw, &request); err != nil || request.Method != "findIntersection" || len(request.Params.Points) != 1 {
				t.Error("unexpected operator proof request", string(raw), err)
				return
			}
			if advanceCursor.Swap(false) {
				if _, err := db.Pool.Exec(r.Context(), `UPDATE chain_history_cursor SET slot=101`); err != nil {
					t.Error(err)
					return
				}
			}
			response := store.Document{"id": request.ID, "result": store.Document{"intersection": request.Params.Points[0]}}
			if err := conn.Write(r.Context(), websocket.MessageText, store.JSON(response)); err != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	e := &indexer.Engine{DB: db, Provider: provider.New(config.Config{Public: config.Public{Network: "mainnet"}, HistorySource: "ogmios", OgmiosURL: server.URL})}
	t.Cleanup(e.Close)
	call := func(args []string, rewind bool, want string) store.Document {
		t.Helper()
		out, err := activateLoyalty(ctx, db, e, args, rewind)
		if want == "" {
			if err != nil {
				t.Fatal(err)
			}
		} else if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("wanted %q, got %v", want, err)
		}
		return out
	}
	args := []string{"launch1", "100", hash}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "requires PROGRAM_ID"},
		{[]string{"launch1", "0", hash}, "invalid loyalty activation slot"},
		{[]string{"launch1", "100", "invalid"}, "requires PROGRAM_ID"},
		{[]string{"launch1", "101", hash}, "must equal"},
		{[]string{"launch1", "100", strings.Repeat("b", 64)}, "must equal"},
	} {
		call(tc.args, false, tc.want)
	}
	advanceCursor.Store(true)
	call(args, false, "history cursor advanced")
	if _, err := db.Pool.Exec(ctx, `UPDATE chain_history_cursor SET slot=100`); err != nil {
		t.Fatal(err)
	}
	out := call(args, false, "")
	if out["programId"] != "launch1" || out["network"] != "mainnet" || out["rewound"] != false {
		t.Fatal("incorrect activation response", out)
	}
	call(args, false, "duplicate key")
	call([]string{"launch2", "100", hash}, false, "duplicate key")
	call(args, true, "requires the enabled suspended program")
	if _, err := db.Pool.Exec(ctx, `UPDATE loyalty_programs SET health='suspended' WHERE id='launch1'`); err != nil {
		t.Fatal(err)
	}
	call([]string{"missing", "100", hash}, true, "requires the enabled suspended program")
	if _, err := db.Pool.Exec(ctx, `UPDATE chain_history_cursor SET slot=99`); err != nil {
		t.Fatal(err)
	}
	call([]string{"launch1", "99", hash}, true, "precedes immutable program activation")
	forkHash := strings.Repeat("b", 64)
	if _, err := db.Pool.Exec(ctx, `UPDATE chain_history_cursor SET slot=100,block_hash=$1`, forkHash); err != nil {
		t.Fatal(err)
	}
	call([]string{"launch1", "100", forkHash}, true, "activation block was rolled back")
	var health, activationHash string
	var activationSlot int64
	if err := db.Pool.QueryRow(ctx, `SELECT health,activation_slot,activation_hash FROM loyalty_programs WHERE id='launch1'`).Scan(&health, &activationSlot, &activationHash); err != nil || health != "suspended" || activationSlot != 100 || activationHash != hash {
		t.Fatal("rejected recovery changed immutable activation", health, activationSlot, activationHash, err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE chain_history_cursor SET block_hash=$1`, hash); err != nil {
		t.Fatal(err)
	}
	out = call(args, true, "")
	if out["rewound"] != true {
		t.Fatal("rewind result missing", out)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT health FROM loyalty_programs WHERE id='launch1'`).Scan(&health); err != nil || health != "healthy" {
		t.Fatal("canonical rewind did not reactivate", health, err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE loyalty_programs SET enabled=false,health='suspended' WHERE id='launch1'`); err != nil {
		t.Fatal(err)
	}
	call(args, true, "requires the enabled suspended program")
	var count int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM loyalty_programs`).Scan(&count); err != nil || count != 1 {
		t.Fatal("failed commands created a program", count, err)
	}
}
