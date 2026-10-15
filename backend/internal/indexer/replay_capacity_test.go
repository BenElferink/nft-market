package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

func TestReplayProofClosesBeforeBlockedDatabaseVerification(t *testing.T) {
	e := integrationEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	e.Venues = []Venue{{Venue: "jpg-v3", Address: "replay-venue"}}
	e.Provider.Config.HistorySource = "ogmios"
	seedHistoryCursor(t, e, 5090)
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano','replay-venue','{"createdSlot":5100,"spentSlot":5100}')`); err != nil {
		t.Fatal(err)
	}
	closed := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/checkpoints" {
			fmt.Fprintf(w, `[{"slot_no":100,"header_hash":%q}]`, strings.Repeat("a", 64))
			return
		}
		if r.Header.Get("Upgrade") != "websocket" {
			fmt.Fprint(w, `{"result":{"networkMagic":764824073}}`)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		isReplay := false
		defer func() {
			if isReplay {
				once.Do(func() { close(closed) })
			}
		}()
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var request store.Document
			if err = json.Unmarshal(raw, &request); err != nil {
				t.Error(err)
				return
			}
			if request["method"] != "findIntersection" {
				t.Error("unexpected replay operation", request["method"])
				return
			}
			point := mapOf(mapOf(request["params"])["points"].([]any)[0])
			isReplay = store.Number(point, "slot") == 5090
			if err = conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": request["id"], "result": store.Document{"intersection": point}})); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	e.Provider = provider.New(config.Config{HistorySource: "ogmios", Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: server.URL, OgmiosURL: server.URL})
	blocker, err := e.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(context.Background())
	if _, err = blocker.Exec(ctx, `LOCK TABLE discover_addresses IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := e.ReplayCheck(ctx, 5000)
		done <- err
	}()
	for {
		var blocked bool
		if err = e.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE relation='discover_addresses'::regclass AND NOT granted)`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case err := <-done:
			t.Fatal("replay finished before paused database verification", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Error("authenticated replay socket retained through database verification")
	}
	if err = blocker.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
