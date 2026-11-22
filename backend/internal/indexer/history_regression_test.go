package indexer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestIndependentHistoryStaleEpochCannotReleaseCurrentPolicyLease(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 2, 500)
	seedHistoryCursor(t, e, 5000)
	until := time.Now().Add(time.Hour).UnixMilli()
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO policy_shards(chain,shard,current_policy,lease_until) VALUES('cardano',0,$1,$2)`, p, until); err != nil {
		t.Fatal(err)
	}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "sync-asset", Policy: p, Unit: p + "41", Epoch: 1})); err != nil {
		t.Fatal(err)
	}
	var gotPolicy *string
	var gotLease int64
	if err := e.DB.Pool.QueryRow(ctx, `SELECT current_policy,lease_until FROM policy_shards WHERE shard=0`).Scan(&gotPolicy, &gotLease); err != nil {
		t.Fatal(err)
	}
	if gotPolicy == nil || *gotPolicy != p || gotLease != until {
		t.Fatalf("stale epoch changed current shard: policy=%v lease=%d want=%d", gotPolicy, gotLease, until)
	}
}

func TestIndependentHistoryIncompleteCatalogRetainsSignedResyncBusyState(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 1, 0)
	seedHistoryCursor(t, e, 5000)
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE collections SET sync_status='processing',body=body||'{"syncStatus":"processing","marketSyncStatus":"complete"}'::jsonb WHERE policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot,metadata) VALUES($1,$2,1,100,100,'{}')`, p+"000de14001", p); err != nil {
		t.Fatal(err)
	}
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		return upstreamJSON(store.Document{"result": store.Document{"slot": 5000 + StabilitySlots}}), nil
	}), 5000)}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "policy-window", Policy: p, Epoch: 1})); err != nil {
		t.Fatal(err)
	}
	row, err := e.DB.Collection(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if row["assetsComplete"] != false {
		t.Fatalf("missing CIP-68 reference marked complete: %v", row)
	}
	// The window holds the global history lock, so facets are left to the job.
	var computed int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM collection_trait_facet_sets WHERE policy_id=$1`, p).Scan(&computed); err != nil || computed != 0 {
		t.Fatal("policy window aggregated facets under the history lock", computed, err)
	}
	if pendingCollectionRefreshes(t, e)[p] != 1 {
		t.Fatal("policy window did not enqueue the refresh")
	}
	if row["syncStatus"] != "processing" {
		t.Fatalf("unfinished signed catalog resync cleared busy status: %s", store.JSON(row))
	}
}

func TestIndependentHistoryExpiredNativePolicyPublishesLockFlag(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	e.Provider.Config.KoiosURL = "https://koios.fixture"
	ctx := context.Background()
	p, _ := policyFixture(t, []any{5, 4000})
	seedCollection(t, e, p, 1, 0)
	seedHistoryCursor(t, e, 5000)
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "koios.fixture" {
			return upstreamJSON([]store.Document{{"script_hash": p, "value": store.Document{"type": "before", "slot": 4000}}}), nil
		}
		return upstreamJSON(store.Document{"result": store.Document{"slot": 5000 + StabilitySlots}}), nil
	}), 5000)}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "policy-window", Policy: p, Epoch: 1})); err != nil {
		t.Fatal(err)
	}
	row, err := e.DB.Collection(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if row["policyLocked"] != true {
		t.Fatalf("expired native policy lock absent from complete catalog: %s", store.JSON(row))
	}
}

func TestHistoryCatalogBusyStateUsesEveryCompletionGate(t *testing.T) {
	for _, state := range []string{"missing-reference", "nonunique-reference", "failure", "window", "behind", "complete", "ordinary-incomplete"} {
		t.Run(state, func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource = "ogmios"
			e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
			ctx := context.Background()
			p := strings.Repeat("a", 56)
			seedCollection(t, e, p, 1, 0)
			seedHistoryCursor(t, e, 5000)
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := e.DB.Pool.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			if state != "ordinary-incomplete" {
				exec(`UPDATE collections SET sync_status='processing',body=body||'{"syncStatus":"processing","marketSyncStatus":"complete"}'::jsonb WHERE policy_id=$1`, p)
			}
			switch state {
			case "missing-reference", "nonunique-reference", "ordinary-incomplete":
				exec(`INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot,metadata) VALUES($1,$2,1,100,100,'{}')`, p+"000de14001", p)
				if state == "nonunique-reference" {
					ref := p + "000643b001"
					for _, key := range []string{"b", "c"} {
						raw := historyRawTx(strings.Repeat(key, 64), []any{}, []any{historyRawOutput(historyAddress(t, "1"), "2000000", ref, "1", "00")}, nil)
						persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{raw}})
					}
				}
			case "failure":
				exec(`INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,policy_id,retryable,reason,attempts,first_failed_at,last_failed_at,body) VALUES('qa','cardano','chain','asset',$1,$2,true,'persist_failed',1,1,1,'{}')`, p+"02", p)
			case "window":
				exec(`INSERT INTO work_windows(id,pipeline,entity_key,epoch,start_slot,end_slot,pending,body) VALUES('qa','chain',$1,1,100,200,1,'{}')`, p)
			}
			tip := int64(5000 + StabilitySlots)
			if state == "behind" {
				tip++
			}
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
				return upstreamJSON(store.Document{"result": store.Document{"slot": tip}}), nil
			}), 5000)}
			if err := e.Process(ctx, claimWork(t, e, Work{Kind: "policy-window", Policy: p, Epoch: 1})); err != nil {
				t.Fatal(err)
			}
			row, err := e.DB.Collection(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			complete := state == "complete"
			busy := !complete && state != "ordinary-incomplete"
			var status *string
			var sqlComplete bool
			if err = e.DB.Pool.QueryRow(ctx, `SELECT sync_status,assets_complete FROM collections WHERE policy_id=$1`, p).Scan(&status, &sqlComplete); err != nil {
				t.Fatal(err)
			}
			if sqlComplete != complete || row["assetsComplete"] != complete || (status != nil) != busy || (store.String(row, "syncStatus") == "processing") != busy {
				t.Fatal(state, row, status, sqlComplete)
			}
		})
	}
}

func TestHistoryAssetReceiptsRespectEpochAndQueueClaim(t *testing.T) {
	for _, state := range []string{"stale", "current", "expired", "replaced"} {
		t.Run(state, func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource = "ogmios"
			ctx := context.Background()
			p := strings.Repeat("a", 56)
			unit := p + "01"
			seedCollection(t, e, p, 2, 0)
			seedHistoryCursor(t, e, 5000)
			until := time.Now().Add(time.Hour).UnixMilli()
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := e.DB.Pool.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`INSERT INTO policy_shards(chain,shard,current_policy,lease_until) VALUES('cardano',0,$1,$2)`, p, until)
			epoch := int64(2)
			if state == "stale" {
				epoch = 1
			}
			exec(`INSERT INTO work_windows(id,pipeline,entity_key,epoch,start_slot,end_slot,pending,body) VALUES('qa','chain',$1,$2,100,100,1,$3::jsonb)`, p, epoch, store.JSON(Work{Kind: "mint", Policy: p, Epoch: epoch}))
			exec(`INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot,metadata) VALUES($1,$2,1,100,100,'{}')`, unit, p)
			j := claimWork(t, e, Work{Kind: "sync-asset", Policy: p, Unit: unit, Epoch: epoch, Window: "qa", Item: unit})
			if state == "expired" {
				exec(`UPDATE indexer_jobs SET locked_until=now()-interval '1 second' WHERE id=$1`, j.ID)
			}
			if state == "replaced" {
				exec(`UPDATE indexer_jobs SET claim_token=claim_token+1 WHERE id=$1`, j.ID)
			}
			err := e.Process(ctx, j)
			lost := state == "expired" || state == "replaced"
			if lost != errors.Is(err, queue.ErrLostClaim) || (!lost && err != nil) {
				t.Fatal(err)
			}
			var current *string
			var lease int64
			var pending, count int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT current_policy,lease_until,(SELECT pending FROM work_windows WHERE id='qa'),(SELECT count(*) FROM assets) FROM policy_shards`).Scan(&current, &lease, &pending, &count); err != nil {
				t.Fatal(err)
			}
			if state == "current" {
				if current != nil || lease != 0 || pending != 0 || count != 1 {
					t.Fatal(current, lease, pending, count)
				}
			} else {
				wantPending := 0
				if lost {
					wantPending = 1
				}
				if current == nil || *current != p || lease != until || pending != wantPending || count != 0 {
					t.Fatal(current, lease, pending, count)
				}
			}
		})
	}
}

func TestHistoryDenseSingleSlotCatalogPaginatesWithoutLosingUnits(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(fmt.Sprint(stale), func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource = "ogmios"
			e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
			ctx := context.Background()
			p := strings.Repeat("a", 56)
			seedCollection(t, e, p, 1, 0)
			seedHistoryCursor(t, e, 5000)
			mint := store.Document{}
			for i := 0; i < 260; i++ {
				mint[fmt.Sprintf("%04x", i)] = "1"
			}
			persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{historyRawTx(strings.Repeat("b", 64), []any{}, []any{}, store.Document{p: mint})}})
			if _, err := e.DB.Pool.Exec(ctx, `DELETE FROM assets`); err != nil {
				t.Fatal(err)
			}
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
				return upstreamJSON(store.Document{"result": store.Document{"slot": 5000 + StabilitySlots}}), nil
			}), 5000)}
			if err := e.Process(ctx, claimWork(t, e, Work{Kind: "policy-window", Policy: p, Epoch: 1})); err != nil {
				t.Fatal(err)
			}
			var count int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM assets`).Scan(&count); err != nil || count != 250 {
				t.Fatal(count, err)
			}
			j, err := e.Queue.Claim(ctx, "chain-indexer-policy")
			if err != nil || j == nil {
				t.Fatal(j, err)
			}
			if stale {
				if _, err = e.DB.Pool.Exec(ctx, `UPDATE collections SET catalog_epoch=2,body=body||'{"catalogEpoch":2}'::jsonb`); err != nil {
					t.Fatal(err)
				}
			}
			if err = e.Process(ctx, j); err != nil {
				t.Fatal(err)
			}
			row, err := e.DB.Collection(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			want := 260
			if stale {
				want = 250
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM assets`).Scan(&count); err != nil || count != want || (row["assetsComplete"] == true) == stale {
				t.Fatal(count, row, err)
			}
		})
	}
}

func TestHistoryUnknownNativePolicyRemainsUnclassified(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	e.Provider.Config.KoiosURL = "https://koios.fixture"
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 1, 0)
	seedHistoryCursor(t, e, 5000)
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "koios.fixture" {
			return upstreamJSON([]store.Document{{"script_hash": p, "value": store.Document{"type": "after"}}}), nil
		}
		return upstreamJSON(store.Document{"result": store.Document{"slot": 5000 + StabilitySlots}}), nil
	}), 5000)}
	if err := e.Process(context.Background(), claimWork(t, e, Work{Kind: "policy-window", Policy: p, Epoch: 1})); err != nil {
		t.Fatal(err)
	}
	var locked *bool
	if err := e.DB.Pool.QueryRow(context.Background(), `SELECT policy_locked FROM collections WHERE policy_id=$1`, p).Scan(&locked); err != nil || locked != nil {
		t.Fatal(locked, err)
	}
	row, err := e.DB.Collection(context.Background(), p)
	if err != nil || row["policyLocked"] != nil || row["assetsComplete"] != true {
		t.Fatal(row, err)
	}
}
