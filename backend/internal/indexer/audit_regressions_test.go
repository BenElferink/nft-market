package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
)

func TestUnresolvedEntitiesDoNotStarveChainDiscovery(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 1, 100)
	for i := 0; i < 6; i++ {
		_, err := e.DB.Pool.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,policy_id,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES($1,'cardano','chain','asset',$1,$2,'persist_failed',true,1,$3,$3,'{}'::jsonb)`, strconv.Itoa(i), p, time.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-start"})); err != nil {
		t.Fatal(err)
	}
	var discover, unresolved int
	var complete bool
	err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM indexer_jobs WHERE payload->>'kind'='chain-discover' AND finished_at IS NULL),(SELECT count(*) FROM index_sync_failures WHERE retryable AND resolved_at IS NULL),COALESCE(assets_complete,false) FROM collections WHERE policy_id=$1`, p).Scan(&discover, &unresolved, &complete)
	if err != nil || discover != 1 || unresolved != 6 || complete {
		t.Fatalf("discovery=%d gaps=%d complete=%v: %v", discover, unresolved, complete, err)
	}
}

func TestDiscoveryContinuesAfterBudgetButStopsAtStableTip(t *testing.T) {
	for _, budget := range []bool{true, false} {
		t.Run(strconv.FormatBool(budget), func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			assets := store.Document{}
			if budget {
				for i := 0; i < 48; i++ {
					assets[fmt.Sprintf("%02x", i)] = "1"
				}
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				for {
					_, b, err := conn.Read(r.Context())
					if err != nil {
						return
					}
					var q store.Document
					json.Unmarshal(b, &q)
					result := store.Document{"intersection": "origin"}
					if q["method"] == "nextBlock" {
						slot := int64(10000)
						if budget {
							slot = 1
						}
						result = store.Document{"direction": "forward", "tip": store.Document{"slot": 10000}, "block": store.Document{"height": 0, "slot": slot, "id": strings.Repeat("a", 64), "transactions": []any{store.Document{"id": strings.Repeat("b", 64), "mint": store.Document{strings.Repeat("c", 56): assets}}}}}
					}
					if err = conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})); err != nil {
						return
					}
				}
			}))
			defer server.Close()
			e.Provider.Config.OgmiosURL = server.URL
			if err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"})); err != nil {
				t.Fatal(err)
			}
			var successors int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE payload->>'kind'='chain-discover' AND finished_at IS NULL`).Scan(&successors); err != nil {
				t.Fatal(err)
			}
			if (successors == 1) != budget {
				t.Fatalf("budget=%v successors=%d", budget, successors)
			}
		})
	}
}

func TestLivePolicyDoesNotBisectTransportErrors(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.KupoURL = "https://kupo.fixture"
	calls := 0
	e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
	})}
	rows, err := e.livePolicyUnits(context.Background(), strings.Repeat("a", 56), provider.Point{Slot: 200000000, Hash: strings.Repeat("e", 64)})
	if err == nil || rows != nil || calls != 1 {
		t.Fatalf("transient error fanned out or returned partial state: calls=%d rows=%v err=%v", calls, rows, err)
	}
}

func TestAdvancingLiveSnapshotCannotPruneTransferredNFT(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	unit := p + "41"
	seedCollection(t, e, p, 1, 10000-StabilitySlots)
	seedMarketAddress(t, e)
	if err := store.UpsertAsset(ctx, e.DB.Pool, store.Document{"unit": unit, "name": "Live NFT", "quantity": "1", "complete": true}); err != nil {
		t.Fatal(err)
	}
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ogmios.fixture" {
			return upstreamJSON(store.Document{"result": store.Document{"slot": 10000}}), nil
		}
		// The old output is spent, and its live successor was created at 9000,
		// outside the stale ceiling 8000. Empty current-unspent is not a burn.
		resp := upstreamJSON([]provider.Match{})
		resp.Header.Set("X-Most-Recent-Checkpoint", "10000")
		return resp, nil
	}), 8000)}
	w := Work{Kind: "policy-window", Policy: p, Epoch: 1}
	if err := e.Process(ctx, claimWork(t, e, w)); !errors.Is(err, provider.ErrCheckpointChanged) {
		t.Fatalf("mixed snapshots accepted: %v", err)
	}
	var count int
	var complete bool
	err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM assets WHERE unit=$1),COALESCE(assets_complete,false) FROM collections WHERE policy_id=$2`, unit, p).Scan(&count, &complete)
	if err != nil || count != 1 || complete {
		t.Fatalf("live NFT pruned: %d %v %v", count, complete, err)
	}
	// A fresh coherent snapshot includes the successor and can finalize safely.
	m := marketMatch(t, "41", 0, "")
	m.Spent = nil
	m.Created.Slot = 9000
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ogmios.fixture" {
			return upstreamJSON(store.Document{"result": store.Document{"slot": 10000}}), nil
		}
		if r.URL.Host == "kupo.fixture" {
			return upstreamJSON([]provider.Match{m}), nil
		}
		return upstreamJSON([]store.Document{}), nil
	}), 10000)}
	if err = e.Process(ctx, claimWork(t, e, w)); err != nil {
		t.Fatal(err)
	}
	row, err := e.DB.Asset(ctx, unit)
	if err != nil || row == nil {
		t.Fatalf("coherent successor lost: %v %v", row, err)
	}
}

func TestKupoLagBoundsWindowsAndCannotFinalizeCatalog(t *testing.T) {
	for _, kind := range []string{"policy-window", "market-window"} {
		t.Run(kind, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			p := strings.Repeat("a", 56)
			seedCollection(t, e, p, 1, 1)
			seedMarketAddress(t, e)
			var greatest atomic.Int64
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "ogmios.fixture" {
					return upstreamJSON(store.Document{"result": store.Document{"slot": 20000}}), nil
				}
				end, _ := strconv.ParseInt(r.URL.Query().Get("created_before"), 10, 64)
				if end > greatest.Load() {
					greatest.Store(end)
				}
				return upstreamJSON([]provider.Match{}), nil
			}), 5000)}
			w := Work{Kind: kind, Policy: p, Epoch: 1}
			if kind == "market-window" {
				w = Work{Kind: kind, Address: "market-fixture", Venue: "aggro", Stream: "created"}
			}
			if err := e.Process(ctx, claimWork(t, e, w)); err != nil {
				t.Fatal(err)
			}
			var cursor int64
			if kind == "policy-window" {
				row, _ := e.DB.Collection(ctx, p)
				cursor = store.Number(row, "catalogCursorSlot")
			} else {
				row, _ := e.marketState(ctx, w)
				cursor = store.Number(row, "createdSlot")
			}
			if greatest.Load() != 5000 || cursor != 5000 {
				t.Fatalf("advanced past Kupo: query=%d cursor=%d", greatest.Load(), cursor)
			}
			err := e.Process(ctx, claimWork(t, e, w))
			if kind == "policy-window" && !errors.Is(err, provider.ErrIndexBehind) {
				t.Fatalf("catalog finalized at lagging checkpoint: %v", err)
			}
			row, _ := e.DB.Collection(ctx, p)
			if row["assetsComplete"] == true {
				t.Fatal("lagged catalog marked complete")
			}
		})
	}
}

func TestLatePolicyResponseCannotReopenCompletedWindow(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 1, 1)
	e.Provider.Config.KupoURL = "https://kupo.fixture"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	first := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ogmios.fixture" {
			return upstreamJSON(store.Document{"result": store.Document{"slot": 10000}}), nil
		}
		if calls.Add(1) == 1 {
			close(first)
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return upstreamJSON([]provider.Match{}), nil
	}))}
	w := Work{Kind: "policy-window", Policy: p, Epoch: 1}
	one, two := claimWork(t, e, w), claimWork(t, e, w)
	result := make(chan error, 1)
	go func() { result <- e.Process(ctx, one) }()
	select {
	case <-first:
	case <-time.After(5 * time.Second):
		t.Fatal("first query missing")
	}
	secondErr := e.Process(ctx, two)
	close(release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if secondErr != nil {
		t.Fatal(secondErr)
	}
	var windows int
	var active bool
	var cursor int64
	err := e.DB.Pool.QueryRow(ctx, `SELECT catalog_cursor_slot,catalog_window IS NOT NULL,(SELECT count(*) FROM work_windows WHERE pipeline='chain') FROM collections WHERE policy_id=$1`, p).Scan(&cursor, &active, &windows)
	if err != nil || active || windows != 1 || cursor != 10000-StabilitySlots {
		t.Fatalf("stale snapshot reopened: %d %v %d %v", cursor, active, windows, err)
	}
}

func TestMissingProducedDatumDoesNotBlockConfirmedSpend(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	seedMarketAddress(t, e)
	hash := strings.Repeat("b", 64)
	old := marketMatch(t, "41", 0, hash)
	l, _, err := e.decoded(ctx, old, "aggro")
	if err != nil {
		t.Fatal(err)
	}
	if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error { return store.UpsertListing(ctx, tx, l, "") }); err != nil {
		t.Fatal(err)
	}
	poison := old
	poison.TxHash = hash
	poison.Index = 7
	poison.Spent = nil
	poison.Datum = nil
	poison.DatumHash = strings.Repeat("f", 64)
	poison.DatumType = "hash"
	e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/datums/") {
			return upstreamJSON(nil), nil
		}
		if strings.Contains(r.URL.Path, hash) {
			return upstreamJSON([]provider.Match{poison}), nil
		}
		return upstreamJSON([]provider.Match{old}), nil
	})}
	if err = e.Process(ctx, claimWork(t, e, Work{Kind: "spend-tx", Address: old.Address, Venue: "aggro", TxHash: hash, Match: &old})); err != nil {
		t.Fatal(err)
	}
	var book, tombstones, retries int
	err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM listings),(SELECT count(*) FROM spent_market_outputs),(SELECT count(*) FROM indexer_jobs WHERE payload->>'kind'='scan-output' AND finished_at IS NULL AND run_at>now())`).Scan(&book, &tombstones, &retries)
	if err != nil || book != 0 || tombstones != 1 || retries != 1 {
		t.Fatalf("spend blocked/repair lost: %d %d %d %v", book, tombstones, retries, err)
	}
}
