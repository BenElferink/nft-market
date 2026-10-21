package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestSignedResyncAdmissionWaitsForHistoryCatalogAfterMarketFinishes(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	f := newOwnershipFixture(t, db, true)
	f.seedCollection()
	if _, err := f.server.resync(f.resyncRequest()); err != nil {
		t.Fatal(err)
	}
	e := indexer.Engine{DB: db, Queue: queue.Queue{DB: db}, Provider: f.server.Provider}
	t.Cleanup(e.Close)
	e.Provider.Config.HistorySource = "ogmios"
	keys := []string{"mainnet", "historical-references-and-body-signers-v2"}
	for _, v := range e.Watch() {
		keys = append(keys, v.Venue+":"+v.Address)
	}
	sort.Strings(keys)
	hash := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',1,1000,$1,$2,1000,0)`, strings.Repeat("d", 64), hex.EncodeToString(hash[:]))
	exec(`UPDATE collections SET body=body||'{"marketSyncStatus":"complete"}'::jsonb WHERE policy_id=$1`, f.policy)
	exec(`INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot,metadata) VALUES($1,$2,1,100,100,'{}')`, f.policy+"000de14001", f.policy)
	process := func() {
		t.Helper()
		_, err := queue.Enqueue(ctx, db.Pool, "history-api-qa", indexer.Work{Kind: "policy-window", Policy: f.policy, Epoch: 1}, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		j, err := e.Queue.Claim(ctx, "history-api-qa")
		if err != nil || j == nil {
			t.Fatal(j, err)
		}
		if err = e.Process(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	process()
	_, err := f.server.resync(f.resyncRequest())
	publicStatus(t, err, 409)
	var epoch int64
	if err = db.Pool.QueryRow(ctx, `SELECT catalog_epoch FROM collections WHERE policy_id=$1`, f.policy).Scan(&epoch); err != nil || epoch != 1 {
		t.Fatal(epoch, err)
	}
	// A completed burn in the fixture prefix repairs this missing reference.
	exec(`UPDATE chain_history_assets SET quantity=0`)
	process()
	row, err := db.Collection(ctx, f.policy)
	if err != nil || row["assetsComplete"] != true || store.String(row, "syncStatus") != "" {
		t.Fatal(row, err)
	}
	if _, err = f.server.resync(f.resyncRequest()); err != nil {
		t.Fatal(err)
	}
	if err = db.Pool.QueryRow(ctx, `SELECT catalog_epoch FROM collections WHERE policy_id=$1`, f.policy).Scan(&epoch); err != nil || epoch != 2 {
		t.Fatal(epoch, err)
	}
}
