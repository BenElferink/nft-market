package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

type fixtureHistoryStream struct {
	responses   []store.Document
	size, calls int
	err         error
}

func (s *fixtureHistoryStream) CallSized(ctx context.Context, _ string, _ any) (store.Document, int, error) {
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	if s.err != nil {
		return nil, 0, s.err
	}
	if s.calls >= len(s.responses) {
		return nil, 0, errors.New("fixture exhausted")
	}
	r := s.responses[s.calls]
	s.calls++
	return r, s.size, nil
}
func batchingBlock(height, units int) store.Document {
	assets := store.Document{}
	for i := 0; i < units; i++ {
		assets[fmt.Sprintf("%08x", height*1000+i)] = "1"
	}
	txs := []any{}
	if units > 0 {
		txs = append(txs, historyRawTx(fmt.Sprintf("%064x", height+10000), []any{}, []any{}, store.Document{strings.Repeat("a", 56): assets}))
	}
	return store.Document{"direction": "forward", "tip": store.Document{"slot": int64(100000)}, "block": store.Document{"height": int64(height), "slot": int64(height + 1), "id": fmt.Sprintf("%064x", height+1), "ancestor": fmt.Sprintf("%064x", height), "transactions": txs}}
}
func TestHistoryPullMintWindowsPreserveWholeBlocks(t *testing.T) {
	for _, limit := range []int{48, 96} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			s := &fixtureHistoryStream{size: 100, responses: []store.Document{batchingBlock(1, 47), batchingBlock(2, 60), batchingBlock(3, 1)}}
			got, err := pullHistoryBlocks(context.Background(), s, 0, 1, fmt.Sprintf("%064x", 1), nil, limit)
			if err != nil || len(got.blocks) != 2 || s.calls != 2 || got.stop != "mint-units" {
				t.Fatal(got, s.calls, err)
			}
			if u, err := MintUnits(got.blocks[1]); err != nil || len(u) != 60 {
				t.Fatal(len(u), err)
			}
		})
	}
	if discoveryUnits != 48 || nativeDiscoveryUnits != 250 {
		t.Fatal("production pull window changed without acceptance evidence (archived NFT-375 pull timings, archived NFT-404 native commit-under-renewal measurement)")
	}
}
func TestHistoryPullByteBoundaryAndFailures(t *testing.T) {
	s := &fixtureHistoryStream{size: HistoryPullBytes/2 + 1, responses: []store.Document{batchingBlock(1, 1), batchingBlock(2, 1)}}
	got, err := pullHistoryBlocks(context.Background(), s, 0, 1, fmt.Sprintf("%064x", 1), nil, 96)
	if err != nil || len(got.blocks) != 1 || got.stop != "bytes" || got.blocks[0].Height != 1 || s.calls != 2 {
		t.Fatal(got, s.calls, err)
	}
	for _, kind := range []string{"rollback", "gap", "ancestor", "cancel", "transport"} {
		t.Run(kind, func(t *testing.T) {
			r := batchingBlock(2, 1)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := &fixtureHistoryStream{size: 100, responses: []store.Document{batchingBlock(1, 1), r}}
			switch kind {
			case "rollback":
				r["direction"] = "backward"
				r["point"] = "origin"
			case "gap":
				mapOf(r["block"])["height"] = 4
			case "ancestor":
				mapOf(r["block"])["ancestor"] = strings.Repeat("f", 64)
			case "cancel":
				cancel()
			case "transport":
				s.err = errors.New("transport failed")
			}
			got, err := pullHistoryBlocks(ctx, s, 0, 1, fmt.Sprintf("%064x", 1), nil, 96)
			if err == nil || len(got.blocks) != 0 {
				t.Fatal("partial failed pull escaped", got, err)
			}
			if kind == "rollback" && !errors.Is(err, errHistoryRollback) {
				t.Fatal("rollback classification lost", err)
			}
		})
	}
}

type timedHistoryStream struct {
	s        *provider.Session
	calls    int
	duration time.Duration
}

func (s *timedHistoryStream) CallSized(ctx context.Context, m string, p any) (store.Document, int, error) {
	start := time.Now()
	r, n, e := s.s.CallSized(ctx, m, p)
	s.duration += time.Since(start)
	s.calls++
	return r, n, e
}

// These synthetic loopback fixtures isolate transport/buffering costs. They do
// not estimate managed-provider RTT or database throughput. Both windows replay
// identical JSON blocks through the production provider decoder and pull loop.
// RPC time includes websocket waiting and JSON decoding; validation time covers
// the remaining pull loop. Heap growth samples include the loopback server.
func BenchmarkHistoryPullWindows(b *testing.B) {
	for _, delays := range []struct{ handshake, response time.Duration }{{0, 0}, {2 * time.Millisecond, 0}, {0, 2 * time.Millisecond}} {
		b.Run("handshake="+delays.handshake.String()+"/response="+delays.response.String(), func(b *testing.B) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				time.Sleep(delays.handshake)
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer c.CloseNow()
				height := 0
				for {
					_, raw, err := c.Read(r.Context())
					if err != nil {
						return
					}
					var q store.Document
					if json.Unmarshal(raw, &q) != nil {
						return
					}
					var result store.Document
					if q["method"] == "findIntersection" {
						p := mapOf(mapOf(q["params"])["points"].([]any)[0])
						height = int(store.Number(p, "slot")) - 1
						result = store.Document{"intersection": p}
					} else {
						height++
						time.Sleep(delays.response)
						result = batchingBlock(height, 1)
					}
					if c.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": q["id"], "result": result})) != nil {
						return
					}
				}
			}))
			defer server.Close()
			for _, limit := range []int{48, 96} {
				b.Run(fmt.Sprintf("units=%d", limit), func(b *testing.B) {
					e := &Engine{Provider: provider.New(config.Config{HistorySource: "ogmios", OgmiosURL: server.URL})}
					defer e.Close()
					var dialTime, intersectionTime, pullTime, rpcTime, proofWait time.Duration
					var connections, calls, maxBytes int
					var maxProofWait, maxStreamHold time.Duration
					var maxHeapGrowth uint64
					b.ReportAllocs()
					b.ResetTimer()
					for n := 0; n < b.N; n++ {
						height := int64(0)
						slot := int64(1)
						hash := fmt.Sprintf("%064x", 1)
						for height < 192 {
							start := time.Now()
							streamStart := start
							s, closeStream, err := e.connectHistoryStream(context.Background())
							dialTime += time.Since(start)
							if err != nil {
								b.Fatal(err)
							}
							connections++
							start = time.Now()
							_, err = s.Call(context.Background(), "findIntersection", store.Document{"points": []any{store.Document{"slot": slot, "id": hash}}})
							intersectionTime += time.Since(start)
							if err != nil {
								b.Fatal(err)
							}
							// A real proof-gate waiter is released with the stream. Record its wait
							// without retaining a provider socket or adding production telemetry.
							waitDone := make(chan time.Duration, 1)
							started := make(chan struct{})
							go func() {
								start := time.Now()
								close(started)
								unlock, err := e.lockHistoryProof(context.Background())
								if err == nil {
									unlock()
								}
								waitDone <- time.Since(start)
							}()
							<-started
							var before, after runtime.MemStats
							runtime.ReadMemStats(&before)
							timed := &timedHistoryStream{s: s}
							start = time.Now()
							pull, err := pullHistoryBlocks(context.Background(), timed, height, slot, hash, nil, limit)
							pullTime += time.Since(start)
							closeStream()
							maxStreamHold = max(maxStreamHold, time.Since(streamStart))
							wait := <-waitDone
							proofWait += wait
							maxProofWait = max(maxProofWait, wait)
							runtime.ReadMemStats(&after)
							if after.HeapAlloc > before.HeapAlloc {
								maxHeapGrowth = max(maxHeapGrowth, after.HeapAlloc-before.HeapAlloc)
							}
							if err != nil {
								b.Fatal(err)
							}
							if pull.stop != "mint-units" {
								b.Fatal(pull.stop)
							}
							last := pull.blocks[len(pull.blocks)-1]
							height, slot, hash = last.Height, last.Slot, last.Hash
							calls += timed.calls
							rpcTime += timed.duration
							maxBytes = max(maxBytes, pull.bytes)
						}
					}
					b.StopTimer()
					den := float64(b.N)
					b.ReportMetric(float64(connections)/den, "connections/op")
					b.ReportMetric(float64(calls)/den, "nextBlock/op")
					b.ReportMetric(float64(dialTime)/den/1e6, "connect-ms/op")
					b.ReportMetric(float64(intersectionTime)/den/1e6, "intersection-ms/op")
					b.ReportMetric(float64(pullTime)/den/1e6, "pull-ms/op")
					b.ReportMetric(float64(rpcTime)/den/1e6, "rpc-ms/op")
					b.ReportMetric(float64(pullTime-rpcTime)/den/1e6, "validate-ms/op")
					b.ReportMetric(float64(proofWait)/den/1e6, "proof-wait-ms/op")
					b.ReportMetric(float64(maxBytes), "max-buffered-bytes")
					b.ReportMetric(float64(maxHeapGrowth), "max-pull-heap-growth-bytes")
					b.ReportMetric(float64(maxProofWait)/1e6, "max-proof-wait-ms")
					b.ReportMetric(float64(maxStreamHold)/1e6, "max-stream-hold-ms")
					b.ReportMetric(float64(connections)/den, "mint-stops/op")
				})
			}
		})
	}
}

func TestHistoryPullProductionWindowCommitsExactlyAndFencesFailures(t *testing.T) {
	for _, failure := range []string{"none", "cursor", "claim", "aggregate"} {
		t.Run(failure, func(t *testing.T) {
			e := integrationEngine(t)
			// The injected failure is an inline aggregation; every other case drains the deferred job.
			e.syncCollectionRefresh = failure == "aggregate"
			ctx := context.Background()
			e.Provider.Config.HistorySource = "ogmios"
			seedHistoryCursor(t, e, 2)
			job := claimWork(t, e, Work{Kind: "chain-discover"})
			if failure == "aggregate" {
				if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.reject_final_history_aggregate() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected final aggregate failure'; END $$; CREATE TRIGGER reject_final_history_aggregate BEFORE UPDATE OF asset_count ON collections FOR EACH ROW EXECUTE FUNCTION application.reject_final_history_aggregate()`); err != nil {
					t.Fatal(err)
				}
			}

			var intersections, nextCalls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer c.CloseNow()
				height := 1
				hash := strings.Repeat("e", 64)
				for {
					_, raw, err := c.Read(r.Context())
					if err != nil {
						return
					}
					var q store.Document
					if json.Unmarshal(raw, &q) != nil {
						return
					}
					var result store.Document
					if q["method"] == "findIntersection" {
						intersections.Add(1)
						point := mapOf(mapOf(q["params"])["points"].([]any)[0])
						height = int(store.Number(point, "slot")) - 1
						hash = store.String(point, "id")
						result = store.Document{"intersection": point}
					} else {
						height++
						nextCalls.Add(1)
						result = batchingBlock(height, 1)
						mapOf(result["block"])["ancestor"] = hash
						hash = store.String(mapOf(result["block"]), "id")
						if nextCalls.Load() == discoveryUnits {
							switch failure {
							case "cursor":
								_, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_cursor SET height=999`)
							case "claim":
								_, err = e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET locked_until=now()-interval '1 second' WHERE id=$1::uuid`, job.ID)
							}
							if err != nil {
								t.Error(err)
								return
							}
						}
					}
					if c.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": q["id"], "result": result})) != nil {
						return
					}
				}
			}))
			defer server.Close()
			e.Provider.Config.OgmiosURL = server.URL
			err := e.Process(ctx, job)
			if failure != "none" {
				if err == nil {
					t.Fatal("invalid or failed pull was committed")
				}
				if failure == "aggregate" && !strings.Contains(err.Error(), "injected final aggregate failure") {
					t.Fatal(err)
				}
				var history, assets, collections, transactions, outputs, cursors, mirrors, successors int
				var finished bool
				if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM chain_history_assets),(SELECT count(*) FROM assets),(SELECT count(*) FROM collections),(SELECT count(*) FROM chain_history_transactions),(SELECT count(*) FROM chain_history_outputs),(SELECT count(*) FROM block_cursors),(SELECT count(*) FROM pipeline_runs),(SELECT count(*) FROM indexer_jobs WHERE queue='chain-indexer-discover'),(SELECT finished_at IS NOT NULL FROM indexer_jobs WHERE id=$1::uuid)`, job.ID).Scan(&history, &assets, &collections, &transactions, &outputs, &cursors, &mirrors, &successors, &finished); err != nil || history+assets+collections+transactions+outputs+cursors+mirrors+successors != 0 || finished {
					t.Fatal("partial effects escaped failed pull", history, assets, collections, transactions, outputs, cursors, mirrors, successors, finished, err)
				}
				var height, slot, covered int64
				var hash string
				wantHeight := int64(1)
				if failure == "cursor" {
					wantHeight = 999
				}
				if err = e.DB.Pool.QueryRow(ctx, `SELECT height,slot,covered_slot,block_hash FROM chain_history_cursor`).Scan(&height, &slot, &covered, &hash); err != nil || height != wantHeight || slot != 2 || covered != 2 || hash != strings.Repeat("e", 64) {
					t.Fatal("failed pull changed seed cursor", height, slot, covered, hash, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertCollection := func(want int) {
				t.Helper()
				drainCollectionRefresh(t, e)
				first := time.Unix(1506203091+3*20, 0).UTC().Format("2006-01-02T15:04:05.000Z")
				last := time.Unix(1506203091+int64(want+2)*20, 0).UTC().Format("2006-01-02T15:04:05.000Z")
				expected := store.Document{"assetCount": want, "nftCount": want, "onChainAssetCount": want, "assetsComplete": false, "metadataStandard": "cip-25", "firstMintAt": first, "lastMintAt": last, "latestMintImage": "", "volumeLovelace": "0"}
				var correct bool
				if err := e.DB.Pool.QueryRow(ctx, `SELECT asset_count=$2 AND nft_count=$2 AND on_chain_asset_count=$2 AND assets_complete=false AND first_mint_at=$3 AND last_mint_at=$4 AND metadata_standard='cip-25' AND body @> $5::jsonb FROM collections WHERE policy_id=$1`, strings.Repeat("a", 56), want, first, last, store.JSON(expected)).Scan(&correct); err != nil || !correct {
					t.Fatal("collection projection differs from committed ledger", want, err)
				}
			}
			assertCollection(48)
			if err = e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"})); err != nil {
				t.Fatal(err)
			}
			assertCollection(96)
			var height, slot int64
			var hash string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT height,slot,block_hash FROM chain_history_cursor`).Scan(&height, &slot, &hash); err != nil || height != 97 || slot != 98 || hash != fmt.Sprintf("%064x", 98) {
				t.Fatal(height, slot, hash, err)
			}
			var count int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_assets WHERE quantity=1`).Scan(&count); err != nil || count != 96 {
				t.Fatal(count, err)
			}
			for h := 2; h <= 97; h++ {
				unit := strings.Repeat("a", 56) + fmt.Sprintf("%08x", h*1000)
				asset, err := e.DB.Asset(ctx, unit)
				if err != nil || store.String(asset, "quantity") != "1" {
					t.Fatal(unit, asset, err)
				}
			}
			if intersections.Load() != 2 || nextCalls.Load() != 96 {
				t.Fatal(intersections.Load(), nextCalls.Load())
			}
		})
	}
}

func TestHistoryPullBlockAndResponseCaps(t *testing.T) {
	for _, kind := range []string{"blocks", "responses"} {
		t.Run(kind, func(t *testing.T) {
			s := &fixtureHistoryStream{size: 1}
			count := 5000
			if kind == "responses" {
				count = 10000
			}
			for i := 0; i < count; i++ {
				r := batchingBlock(i+1, 0)
				if kind == "responses" {
					r = store.Document{"direction": "backward", "point": store.Document{"slot": int64(1), "id": fmt.Sprintf("%064x", 1)}, "tip": store.Document{"slot": int64(100000)}}
				}
				s.responses = append(s.responses, r)
			}
			got, err := pullHistoryBlocks(context.Background(), s, 0, 1, fmt.Sprintf("%064x", 1), nil, 48)
			if err != nil || got.stop != kind || s.calls != count {
				t.Fatal(got.stop, s.calls, err)
			}
			if kind == "blocks" && len(got.blocks) != 5000 {
				t.Fatal(len(got.blocks))
			}
			if kind == "responses" && len(got.blocks) != 0 {
				t.Fatal(len(got.blocks))
			}
		})
	}
}
