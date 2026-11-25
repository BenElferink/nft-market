package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/archive/archivetest"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
	"golang.org/x/crypto/blake2b"
)

// NFT-461: a discovery commit revealed retained datums in ledger order while
// the archive's datum selection bound them in hash order. Each held one datum
// row and waited for the other's; PostgreSQL broke the cycle with 40P01, and
// an archive victim stopped the broker. This replays that interleaving with the
// real chain-discover job and the real archive selection.
func TestHistoryCommitAndArchiveDatumSelectionShareDatumRowOrder(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	watched := historyAddress(t, "1")
	e.Venues = []Venue{{Venue: "jpg-v3", Address: watched}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	seedHistoryCursor(t, e, 100)
	a := &store.EvidenceArchive{DB: e.DB, Objects: &archivetest.Memory{}, Policy: archive.Policy{Bucket: "private-evidence-test", Prefix: "evidence/", Network: "mainnet"}}

	// Two preimages already retained for earlier outputs, not yet archived.
	type retained struct{ hash, cbor string }
	datums := []retained{}
	for i, raw := range [][]byte{{0x01}, {0x02}} {
		h := blake2b.Sum256(raw)
		d := retained{hash: hex.EncodeToString(h[:]), cbor: hex.EncodeToString(raw)}
		creator := strings.Repeat(string(rune('a'+i)), 64)
		if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body,created_tx_index) VALUES($1,$2,0,'watched-fixture',50,'{}',$3,0)`, creator+"#0", creator, store.JSON(store.Document{"transaction_id": creator, "output_index": 0, "datum_hash": d.hash})); err != nil {
			t.Fatal(err)
		}
		if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,$2)`, d.hash, d.cbor); err != nil {
			t.Fatal(err)
		}
		datums = append(datums, d)
	}
	sort.Slice(datums, func(i, j int) bool { return datums[i].hash < datums[j].hash })
	low, high := datums[0], datums[1]

	// The next two blocks reveal them again: the higher hash first, then a
	// watched output and the lower hash.
	first := historyRawTx(strings.Repeat("1", 64), []any{}, []any{}, nil)
	first["datums"] = store.Document{high.hash: high.cbor}
	secondID := strings.Repeat("2", 64)
	second := historyRawTx(secondID, []any{}, []any{historyRawOutput(watched, "2000000", "", "", "")}, nil)
	second["datums"] = store.Document{low.hash: low.cbor}
	stable := int64(400) + StabilitySlots
	blocks := []store.Document{
		{"height": int64(2), "slot": int64(200), "id": fmt.Sprintf("%064x", 2), "ancestor": strings.Repeat("e", 64), "transactions": []any{first}},
		{"height": int64(3), "slot": int64(300), "id": fmt.Sprintf("%064x", 3), "ancestor": fmt.Sprintf("%064x", 2), "transactions": []any{second}},
		{"height": int64(4), "slot": int64(500), "id": fmt.Sprintf("%064x", 4), "ancestor": fmt.Sprintf("%064x", 3), "transactions": []any{}},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		next := 0
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var q store.Document
			if json.Unmarshal(raw, &q) != nil {
				return
			}
			var result store.Document
			if q["method"] == "findIntersection" {
				result = store.Document{"intersection": mapOf(q["params"])["points"].([]any)[0]}
			} else if next < len(blocks) {
				result = store.Document{"direction": "forward", "tip": store.Document{"slot": stable}, "block": blocks[next]}
				next++
			} else {
				return
			}
			if conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
				return
			}
		}
	}))
	defer server.Close()
	e.Provider.Config.OgmiosURL = server.URL

	// Pause discovery between its two datum writes: an uncommitted insert of
	// the second block's output makes its own insert of that outref wait.
	pause, err := e.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer pause.Rollback(context.Background())
	if _, err = pause.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body,created_tx_index) VALUES($1,$2,0,'pause-fixture',300,'{}','{}',0)`, secondID+"#0", secondID); err != nil {
		t.Fatal(err)
	}
	var pausePID int
	if err = pause.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pausePID); err != nil {
		t.Fatal(err)
	}
	waitForLockWait := func(what, condition string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			var waiting bool
			if err := e.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND cardinality(pg_blocking_pids(pid))>0 AND `+condition+`)`, pausePID).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting {
				return
			}
		}
		t.Fatal(what + " never reached its lock wait")
	}

	discovered := make(chan error, 1)
	job := claimWork(t, e, Work{Kind: "chain-discover"})
	go func() { discovered <- e.Process(ctx, job) }()
	waitForLockWait("discovery", `$1=ANY(pg_blocking_pids(pid))`)

	type selection struct {
		count int
		err   error
	}
	selected := make(chan selection, 1)
	go func() {
		_, count, err := a.EnqueueHistoricalDatums(ctx, "", archive.MaxRecords)
		selected <- selection{count, err}
	}()
	// The archive now waits on discovery, which holds the higher hash.
	waitForLockWait("archive selection", `NOT $1=ANY(pg_blocking_pids(pid))`)
	if err = pause.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	// Discovery reaches the lower hash. With mismatched orders the archive holds
	// it, and one side fails with 40P01 after deadlock_timeout.
	if err = <-discovered; err != nil {
		t.Fatal("discovery commit failed", err)
	}
	if r := <-selected; r.err != nil || r.count != 2 {
		t.Fatal("archive datum selection failed", r.count, r.err)
	}
	var slot int64
	if err = e.DB.Pool.QueryRow(ctx, `SELECT slot FROM chain_history_cursor WHERE chain='cardano'`).Scan(&slot); err != nil || slot != 300 {
		t.Fatal("discovery did not commit both blocks", slot, err)
	}
	var bound int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_datums WHERE hash=ANY($1) AND archive_record_id IS NOT NULL`, []string{low.hash, high.hash}).Scan(&bound); err != nil || bound != 2 {
		t.Fatal("archive did not bind both datums", bound, err)
	}
}
