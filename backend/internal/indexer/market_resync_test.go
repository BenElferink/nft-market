package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func seedResyncGeneration(t *testing.T, e *Engine, policy string, generation int64) {
	t.Helper()
	seedCollection(t, e, policy, 1, 100)
	if _, err := e.DB.Pool.Exec(context.Background(), `UPDATE collections SET body=body||jsonb_build_object('marketResyncEpoch',$2::bigint,'marketSyncStatus','queued','syncStatus','processing'),sync_status='processing',assets_complete=true WHERE policy_id=$1`, policy, generation); err != nil {
		t.Fatal(err)
	}
}

func TestRepeatedMarketResyncCoversBothStreamsAndUsesOwnGeneration(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedMarketAddress(t, e)
	seedResyncGeneration(t, e, p, 1)
	target := int64(2500000)
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ogmios.fixture" {
			return upstreamJSON(store.Document{"result": store.Document{"slot": target + StabilitySlots}}), nil
		}
		return upstreamJSON([]provider.Match{}), nil
	}))}
	for generation := int64(1); generation <= 2; generation++ {
		if generation == 2 {
			seedResyncGeneration(t, e, p, generation)
		}
		init := Work{Kind: "sync-market-policy", Policy: p, Epoch: generation}
		if err := e.Process(ctx, claimWork(t, e, init)); err != nil {
			t.Fatal(err)
		}
		initial, err := e.marketState(ctx, Work{Policy: p, Address: "market-fixture"})
		if err != nil || store.Number(initial, "createdSlot") != 1 || store.Number(initial, "spentSlot") != 1 {
			t.Fatalf("resync did not restart: %s %v", store.JSON(initial), err)
		}
		if _, err = e.DB.Pool.Exec(ctx, `UPDATE collections SET catalog_epoch=99 WHERE policy_id=$1`, p); err != nil {
			t.Fatal(err)
		}
		steps := 0
		for ; steps < 20; steps++ {
			j, err := e.Queue.Claim(ctx, "market-indexer")
			if err != nil {
				t.Fatal(err)
			}
			if j == nil {
				break
			}
			if err = e.Process(ctx, j); err != nil {
				t.Fatal(err)
			}
		}
		state, err := e.marketState(ctx, Work{Policy: p, Address: "market-fixture"})
		if err != nil || steps < 4 || steps >= 20 || store.Number(state, "createdSlot") != target || store.Number(state, "spentSlot") != target {
			t.Fatalf("resync omitted coverage or looped: steps=%d state=%s err=%v", steps, store.JSON(state), err)
		}
		if err = e.Process(ctx, claimWork(t, e, init)); err != nil {
			t.Fatal(err)
		}
		row, err := e.DB.Collection(ctx, p)
		if err != nil || store.String(row, "marketSyncStatus") != "complete" || store.String(row, "syncStatus") != "" {
			t.Fatalf("duplicate initializer reopened completion %s %v", store.JSON(row), err)
		}
	}
	var generations int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(DISTINCT epoch) FROM work_windows WHERE pipeline='market'`).Scan(&generations); err != nil || generations != 2 {
		t.Fatalf("resync reused prior receipts generations=%d error=%v", generations, err)
	}
}

func TestSupersededMarketClaimsCannotWriteAfterProviderReads(t *testing.T) {
	for _, kind := range []string{"sync-market-policy", "market-window", "scan-output", "spend-tx"} {
		t.Run(kind, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			p := strings.Repeat("a", 56)
			seedMarketAddress(t, e)
			seedResyncGeneration(t, e, p, 1)
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO market_resync_windows(chain,address,policy_id,body) VALUES('cardano','market-fixture',$1,'{"epoch":1,"targetSlot":30000,"createdSlot":1,"spentSlot":1}')`, p); err != nil {
				t.Fatal(err)
			}
			m := marketMatch(t, "41", 0, strings.Repeat("b", 64))
			w := Work{Kind: kind, Policy: p, Epoch: 1, Address: m.Address, Venue: "aggro", Stream: "created", Match: &m, TxHash: m.Spent.TxHash}
			changed := false
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
				if !changed {
					changed = true
					if _, err := e.DB.Pool.Exec(ctx, `UPDATE collections SET body=body||'{"marketResyncEpoch":2}' WHERE policy_id=$1`, p); err != nil {
						t.Fatal(err)
					}
					if _, err := e.DB.Pool.Exec(ctx, `UPDATE market_resync_windows SET body='{"epoch":2,"targetSlot":30000,"createdSlot":500,"spentSlot":500}' WHERE policy_id=$1`, p); err != nil {
						t.Fatal(err)
					}
				}
				if r.URL.Host == "ogmios.fixture" {
					return upstreamJSON(store.Document{"result": store.Document{"slot": 30000 + StabilitySlots}}), nil
				}
				if strings.Contains(r.URL.Path, w.TxHash) {
					next := m
					next.TxHash = w.TxHash
					next.Spent = nil
					return upstreamJSON([]provider.Match{next}), nil
				}
				return upstreamJSON([]provider.Match{m}), nil
			}))}
			if err := e.Process(ctx, claimWork(t, e, w)); err != nil {
				t.Fatal(err)
			}
			var listings, sales, windows, failures, activity int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM listings),(SELECT count(*) FROM sales),(SELECT count(*) FROM work_windows),(SELECT count(*) FROM index_sync_failures),(SELECT count(*) FROM activity)`).Scan(&listings, &sales, &windows, &failures, &activity); err != nil || listings+sales+windows+failures+activity != 0 {
				t.Fatalf("superseded job wrote: %d %d %d %d %d %v", listings, sales, windows, failures, activity, err)
			}
			state, err := e.marketState(ctx, w)
			if err != nil || store.Number(state, "createdSlot") != 500 || store.Number(state, "spentSlot") != 500 {
				t.Fatalf("old generation rewound new state: %s %v", store.JSON(state), err)
			}
		})
	}
}

func TestDetachedDatumRetrySurvivesResyncSupersession(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedMarketAddress(t, e)
	seedResyncGeneration(t, e, p, 1)
	m := marketMatch(t, "41", 0, "")
	m.Spent = nil
	m.DatumHash = testDatumHash(t, m.Datum)
	m.Datum = nil
	parent := Work{Kind: "market-window", Policy: p, Epoch: 1, Address: m.Address, Stream: "created", Window: "resync-window", End: 100}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body,epoch) VALUES('resync-window','market',$1,1,100,1,$2::jsonb,1)`, m.Address, store.JSON(parent)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO market_resync_windows(chain,address,policy_id,body) VALUES('cardano',$1,$2,'{"epoch":1,"createdSlot":1,"spentSlot":1,"targetSlot":100,"createdWindow":"resync-window"}')`, m.Address, p); err != nil {
		t.Fatal(err)
	}
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
	}))}
	w := Work{Kind: "scan-output", Policy: p, Epoch: 1, Address: m.Address, Venue: "aggro", Stream: "created", Window: "resync-window", Item: m.UTxO().Ref.String(), Match: &m}
	if err := e.Process(ctx, claimWork(t, e, w)); err != nil {
		t.Fatal(err)
	}
	var payload []byte
	if err := e.DB.Pool.QueryRow(ctx, `SELECT payload FROM indexer_jobs WHERE queue='market-indexer-item' AND idempotency_key=$1`, "market-datum:"+m.UTxO().Ref.String()).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	var retry Work
	if err := json.Unmarshal(payload, &retry); err != nil {
		t.Fatal(err)
	}
	if retry.Policy != "" || retry.Epoch != 0 || retry.Window != "" || retry.Item != "" || retry.GapID != "" {
		t.Fatalf("detached retry retained lifecycle fields %+v", retry)
	}
	seedResyncGeneration(t, e, p, 2)
	valid := marketMatch(t, "41", 0, "")
	valid.Spent = nil
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE datum_lookup_state SET next_remote_at=now()-interval '1 second' WHERE hash=$1`, m.DatumHash); err != nil {
		t.Fatal(err)
	}
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/datums/") {
			return upstreamJSON(store.Document{"datum": valid.Datum}), nil
		}
		return upstreamJSON([]provider.Match{valid}), nil
	}))}
	if err := e.Process(ctx, claimWork(t, e, retry)); err != nil {
		t.Fatal(err)
	}
	var listings int
	if err := e.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM listings").Scan(&listings); err != nil || listings != 1 {
		t.Fatalf("supersession lost independent datum repair %d %v", listings, err)
	}
	// The previous release persisted this same retry with its policy intact.
	// A rollout must repair those records too, without touching old receipts.
	retry.Policy, retry.Epoch = p, 0
	seedResyncGeneration(t, e, p, 3)
	if _, err := e.DB.Pool.Exec(ctx, `DELETE FROM listings`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE index_sync_failures SET retryable=true,resolved_at=NULL WHERE id=$1`, "market-datum:"+m.UTxO().Ref.String()); err != nil {
		t.Fatal(err)
	}
	if err := e.Process(ctx, claimWork(t, e, retry)); err != nil {
		t.Fatal(err)
	}
	var repaired, receipts int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM listings),(SELECT count(*) FROM index_sync_failures WHERE resolved_at IS NOT NULL AND NOT retryable),(SELECT count(*) FROM window_completions)`).Scan(&listings, &repaired, &receipts); err != nil || listings != 1 || repaired != 1 || receipts != 1 {
		t.Fatalf("legacy datum repair lost or changed receipts: %d %d %d %v", listings, repaired, receipts, err)
	}
}

func TestConcurrentMarketQueriesCannotReinstallCompletedWindow(t *testing.T) {
	for _, policyScoped := range []bool{false, true} {
		for _, withItems := range []bool{false, true} {
			t.Run(fmt.Sprintf("policy=%t/items=%t", policyScoped, withItems), func(t *testing.T) {
				e := integrationEngine(t)
				ctx := context.Background()
				seedMarketAddress(t, e)
				w := Work{Kind: "market-window", Address: "market-fixture", Venue: "aggro", Stream: "created"}
				if policyScoped {
					w.Policy, w.Epoch = strings.Repeat("a", 56), 1
					seedResyncGeneration(t, e, w.Policy, w.Epoch)
					if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO market_resync_windows(chain,address,policy_id,body) VALUES('cardano',$1,$2,'{"epoch":1,"targetSlot":30000,"createdSlot":1,"spentSlot":1}')`, w.Address, w.Policy); err != nil {
						t.Fatal(err)
					}
				}
				m := marketMatch(t, "41", 0, "")
				m.Spent = nil
				rows := []provider.Match{}
				if withItems {
					rows = append(rows, m)
				}
				entered, release := make(chan struct{}), make(chan struct{})
				var queries atomic.Int32
				e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
					if r.URL.Host == "ogmios.fixture" {
						return upstreamJSON(store.Document{"result": store.Document{"slot": 30000 + StabilitySlots}}), nil
					}
					if r.URL.Query().Has("created_before") && queries.Add(1) == 1 {
						close(entered)
						select {
						case <-release:
						case <-r.Context().Done():
							return nil, r.Context().Err()
						}
					}
					return upstreamJSON(rows), nil
				}))}
				late, first := claimWork(t, e, w), claimWork(t, e, w)
				done := make(chan error, 1)
				go func() { done <- e.Process(ctx, late) }()
				<-entered
				if err := e.Process(ctx, first); err != nil {
					close(release)
					<-done
					t.Fatal(err)
				}
				if withItems {
					child, err := e.Queue.Claim(ctx, "market-indexer-item")
					if err != nil || child == nil {
						close(release)
						<-done
						t.Fatalf("missing child %v", err)
					}
					if err = e.Process(ctx, child); err != nil {
						close(release)
						<-done
						t.Fatal(err)
					}
				}
				before, err := e.marketState(ctx, w)
				if err != nil {
					close(release)
					<-done
					t.Fatal(err)
				}
				close(release)
				if err = <-done; err != nil {
					t.Fatal(err)
				}
				after, err := e.marketState(ctx, w)
				if err != nil || store.Number(after, "createdSlot") != 30000 || store.String(after, "createdWindow") != "" || string(store.JSON(before)) != string(store.JSON(after)) {
					t.Fatalf("late response rewound/reinstalled window before=%s after=%s err=%v", store.JSON(before), store.JSON(after), err)
				}
			})
		}
	}
}

func TestParkedGapCannotBeClearedByOlderSuccessfulQuery(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	seedMarketAddress(t, e)
	p := strings.Repeat("a", 56)
	seedResyncGeneration(t, e, p, 1)
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO market_resync_windows(chain,address,policy_id,body) VALUES('cardano','market-fixture',$1,'{"epoch":1,"targetSlot":30000,"createdSlot":1,"spentSlot":1,"createdSpan":1}')`, p); err != nil {
		t.Fatal(err)
	}
	w := Work{Kind: "market-window", Policy: p, Epoch: 1, Address: "market-fixture", Venue: "aggro", Stream: "created"}
	entered, release := make(chan struct{}), make(chan struct{})
	var queries atomic.Int32
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ogmios.fixture" {
			return upstreamJSON(store.Document{"result": store.Document{"slot": 30000 + StabilitySlots}}), nil
		}
		if queries.Add(1) == 1 {
			close(entered)
			<-release
			return upstreamJSON([]provider.Match{}), nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat(" ", 8000001)))}, nil
	}))}
	late, park := claimWork(t, e, w), claimWork(t, e, w)
	done := make(chan error, 1)
	go func() { done <- e.Process(ctx, late) }()
	<-entered
	if err := e.Process(ctx, park); err != nil {
		close(release)
		<-done
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	state, err := e.marketState(ctx, w)
	gap := store.String(state, "createdGap")
	if err != nil || gap == "" || store.Number(state, "createdSlot") != 1 {
		t.Fatalf("older response cleared parked gap %s %v", store.JSON(state), err)
	}
	var unresolved int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM index_sync_failures WHERE id=$1 AND retryable AND resolved_at IS NULL`, gap).Scan(&unresolved); err != nil || unresolved != 1 {
		t.Fatalf("lost gap diagnosis %d %v", unresolved, err)
	}
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ogmios.fixture" {
			return upstreamJSON(store.Document{"result": store.Document{"slot": 30000 + StabilitySlots}}), nil
		}
		return upstreamJSON([]provider.Match{}), nil
	}))}
	if err = e.Process(ctx, claimWork(t, e, w)); err != nil {
		t.Fatal(err)
	}
	state, err = e.marketState(ctx, w)
	if err != nil || store.String(state, "createdGap") != "" || store.Number(state, "createdSlot") != 2 {
		t.Fatalf("gap did not recover %s %v", store.JSON(state), err)
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM index_sync_failures WHERE id=$1 AND retryable AND resolved_at IS NULL`, gap).Scan(&unresolved); err != nil || unresolved != 0 {
		t.Fatalf("orphaned retryable gap %d %v", unresolved, err)
	}
}
