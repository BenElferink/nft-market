package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive/archivetest"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

type recordingNativeStream struct {
	nativeFixtureStream
	closed   bool
	closeErr error
	acks     []provider.Checkpoint
	onAck    func(provider.Checkpoint) error
	onClose  func()
}

func (s *recordingNativeStream) Close() error {
	s.closed = true
	if s.onClose != nil {
		s.onClose()
	}
	return s.closeErr
}
func (s *recordingNativeStream) Acknowledge(ctx context.Context, cp provider.Checkpoint) error {
	if !s.closed {
		return errors.New("ACK before provider close")
	}
	if s.onAck != nil {
		if err := s.onAck(cp); err != nil {
			return err
		}
	}
	s.acks = append(s.acks, cp)
	return nil
}

type recordingNativeSource struct {
	stream *recordingNativeStream
	opened []provider.Checkpoint
	onOpen func()
	err    error
}

func (s *recordingNativeSource) Open(ctx context.Context, cp provider.Checkpoint) (provider.ChainStream, error) {
	s.opened = append(s.opened, cp)
	if s.onOpen != nil {
		s.onOpen()
	}
	return s.stream, s.err
}

func seedNativeCursor(t *testing.T, e *Engine, b Block) {
	t.Helper()
	ctx := context.Background()
	// The fixture contains a real burn projection; seed its earlier supply so
	// the existing conservation guard is exercised rather than bypassed.
	mints, err := MintUnits(b)
	if err != nil {
		t.Fatal(err)
	}
	for unit, q := range mints {
		if q.Sign() < 0 {
			if err = store.EnsureCollection(ctx, e.DB.Pool, unit[:56]); err != nil {
				t.Fatal(err)
			}
			if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot)VALUES($1,$2,2,1,1)`, unit, unit[:56]); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, err = e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at)VALUES('cardano',$1,$2,$3,$4,$2,$5)`, b.Height-1, b.Slot-1, b.Ancestor, e.historyWatchHash(), time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.DB.Pool.Exec(ctx, `INSERT INTO block_cursors(chain,height,slot,block_hash,updated_at)VALUES('cardano',$1,$2,$3,$4)`, b.Height-1, b.Slot-1, b.Ancestor, time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
}

func TestNativeDiscoveryCommitBeforeAckAndFailureRecovery(t *testing.T) {
	for _, kind := range []string{"success", "database-failure", "lost-claim", "lost-source-lease", "shutdown"} {
		t.Run(kind, func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource = "adder"
			o, b, _ := syntheticNativeFixture(t, false)
			e.Venues = []Venue{{Venue: "jpg-v3", Address: store.String(b.Transactions[0]["outputs"].([]any)[0].(store.Document), "address")}}
			seedNativeCursor(t, e, b)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			job := claimWork(t, e, Work{Kind: "chain-discover"})
			var sourceLease *store.WorkerLease
			if kind == "lost-source-lease" {
				e.Queue.SourceLeaseRequired = true
				if _, err := queue.Enqueue(ctx, e.DB.Pool, "chain-indexer-discover", Work{Kind: "chain-discover"}, "native-source-fence", 0); err != nil {
					t.Fatal(err)
				}
				var err error
				job, err = e.Queue.Claim(ctx, "chain-indexer-discover")
				if err != nil || job == nil {
					t.Fatal(job, err)
				}
				sourceLease, err = e.DB.AcquireWorkerLease(ctx, "chain-source:mainnet", "native-source-old", time.Minute)
				if err != nil {
					t.Fatal(err)
				}
				ctx = store.WithWorkerLease(ctx, sourceLease)
			}
			stream := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: []provider.ChainEvent{{Direction: provider.ChainForward, Block: &o, Tip: provider.Point{Slot: b.Slot, Hash: b.Hash}}}, terminal: provider.ErrChainSourceYield}}
			source := &recordingNativeSource{stream: stream}
			e.ChainSource = source
			installNativeStabilityPeer(t, e, o.Point, stream)
			stream.onAck = func(cp provider.Checkpoint) error {
				var height, slot int64
				var hash string
				if err := e.DB.Pool.QueryRow(ctx, `SELECT height,slot,block_hash FROM chain_history_cursor`).Scan(&height, &slot, &hash); err != nil {
					return err
				}
				if cp.Height != height || cp.Point == nil || cp.Point.Slot != slot || cp.Point.Hash != hash {
					return errors.New("ACK differs from durable cursor")
				}
				var records int
				if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM evidence_archive_records`).Scan(&records); err != nil {
					return err
				}
				if records != 3 {
					return errors.New("ACK before selective evidence outbox commit")
				}
				return nil
			}
			switch kind {
			case "database-failure":
				if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.reject_native_history()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'fixture database failure';END$$;CREATE TRIGGER reject_native_history BEFORE INSERT ON chain_history_transactions FOR EACH ROW EXECUTE FUNCTION application.reject_native_history()`); err != nil {
					t.Fatal(err)
				}
			case "lost-claim":
				source.onOpen = func() {
					if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET claim_token=claim_token+1 WHERE id=$1::uuid`, job.ID); err != nil {
						t.Fatal(err)
					}
				}
			case "lost-source-lease":
				source.onOpen = func() {
					if err := sourceLease.Release(ctx); err != nil {
						t.Fatal(err)
					}
					replacement, err := e.DB.AcquireWorkerLease(ctx, sourceLease.Name, "native-source-new", time.Minute)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { replacement.Release(context.Background()) })
				}
			case "shutdown":
				source.onOpen = cancel
			}
			err := e.Process(ctx, job)
			if kind == "lost-source-lease" && !errors.Is(err, store.ErrWorkerLeaseLost) {
				t.Fatal("stale source bypassed source fence", err)
			}
			if kind == "success" {
				if err != nil || len(stream.acks) != 1 || !stream.closed {
					t.Fatal("commit/ACK failed", err, stream.acks, stream.closed)
				}
				if len(source.opened) != 1 || source.opened[0].Height != b.Height-1 || source.opened[0].Point.Hash != b.Ancestor || source.opened[0].Fence.JobID != job.ID || source.opened[0].Fence.Token != job.Token {
					t.Fatal("start not bound to durable checkpoint/fence", source.opened)
				}
				// Restart replays the last committed block; it must neither insert a
				// duplicate transaction nor advance to a stale configured start.
				replay := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: []provider.ChainEvent{{Direction: provider.ChainForward, Block: &o, Tip: provider.Point{Slot: b.Slot, Hash: b.Hash}}}, terminal: provider.ErrChainSourceYield}}
				source.stream = replay
				err = e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"}))
				if !errors.Is(err, provider.ErrChainSourceYield) || len(replay.acks) != 0 || source.opened[1].Height != b.Height || *source.opened[1].Point != o.Point {
					t.Fatal("restart skipped/regressed durable point", source.opened, err)
				}
				var txs, outbox int
				if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM chain_history_transactions),(SELECT count(*) FROM evidence_archive_outbox)`).Scan(&txs, &outbox); err != nil || txs != 1 || outbox != 3 {
					t.Fatal("duplicate replay changed evidence", txs, outbox, err)
				}
			} else {
				if err == nil || len(stream.acks) != 0 {
					t.Fatal("uncommitted source acknowledged", err, stream.acks)
				}
				checkCtx := context.Background()
				var height int64
				var txs, evidence int
				if err = e.DB.Pool.QueryRow(checkCtx, `SELECT height,(SELECT count(*) FROM chain_history_transactions),(SELECT count(*) FROM evidence_archive_records)FROM chain_history_cursor`).Scan(&height, &txs, &evidence); err != nil || height != b.Height-1 || txs != 0 || evidence != 0 {
					t.Fatal("failed commit left partial progress", height, txs, evidence, err)
				}
			}
		})
	}
}

func TestNativeProviderClosedWhileSQLFenceWaits(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "adder"
	o, b, _ := syntheticNativeFixture(t, false)
	seedNativeCursor(t, e, b)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	blocker, err := e.DB.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Release()
	if _, err = blocker.Exec(ctx, `SELECT pg_advisory_lock(714903519)`); err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			blocker.Exec(context.Background(), `SELECT pg_advisory_unlock(714903519)`)
			released = true
		}
	}
	defer release()
	closed := make(chan struct{})
	stream := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: []provider.ChainEvent{{Direction: provider.ChainForward, Block: &o, Tip: provider.Point{Slot: b.Slot, Hash: b.Hash}}}, terminal: provider.ErrChainSourceYield}, onClose: func() { close(closed) }}
	e.ChainSource = &recordingNativeSource{stream: stream}
	installNativeStabilityPeer(t, e, o.Point, stream)
	job := claimWork(t, e, Work{Kind: "chain-discover"})
	done := make(chan error, 1)
	go func() { done <- e.Process(ctx, job) }()
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var slot int64
	if err = e.DB.Pool.QueryRow(ctx, `SELECT slot FROM chain_history_cursor`).Scan(&slot); err != nil || slot != b.Slot-1 {
		t.Fatal("uncommitted progress", slot, err)
	}
	select {
	case err := <-done:
		t.Fatal("commit passed held SQL fence", err)
	case <-time.After(20 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestNativeFailoverResumesExactCheckpointWithoutInventingOriginals(t *testing.T) {
	for _, kind := range []string{"transport-outage", "invalid-native", "wrong-network", "wrong-point"} {
		t.Run(kind, func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource = "adder"
			e.Provider.Config.Public.NetworkMagic = 764824073
			_, b, _ := syntheticNativeFixture(t, false)
			seedNativeCursor(t, e, b)
			address := store.String(b.Transactions[0]["outputs"].([]any)[0].(store.Document), "address")
			e.Venues = []Venue{{Venue: "jpg-v3", Address: address}}
			// Watch identity includes venues; install the fixture cursor after the
			// final watch set is known, exactly as a deployed immutable configuration.
			if _, err := e.DB.Pool.Exec(context.Background(), `UPDATE chain_history_cursor SET watch_hash=$1`, e.historyWatchHash()); err != nil {
				t.Fatal(err)
			}
			source := &recordingNativeSource{err: provider.ErrChainSourceUnavailable}
			if kind == "invalid-native" {
				source.err = provider.ErrChainSourceEvidence
			}
			e.ChainSource = source
			var requests, intersections atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				index := 0
				for {
					_, raw, err := conn.Read(r.Context())
					if err != nil {
						return
					}
					var q store.Document
					if json.Unmarshal(raw, &q) != nil {
						return
					}
					requests.Add(1)
					var result any
					switch q["method"] {
					case "queryNetwork/genesisConfiguration":
						magic := int64(764824073)
						if kind == "wrong-network" {
							magic = 2
						}
						result = store.Document{"networkMagic": magic}
					case "findIntersection":
						intersections.Add(1)
						point := q["params"].(map[string]any)["points"].([]any)[0]
						p := mapOf(point)
						if store.Number(p, "slot") != b.Slot-1 || store.String(p, "id") != b.Ancestor {
							t.Error("fallback changed durable checkpoint", point)
						}
						if kind == "wrong-point" {
							point = "origin"
						}
						result = store.Document{"intersection": point}
					case "nextBlock":
						txs := make([]any, 0, len(b.Transactions))
						for _, d := range b.Transactions {
							txs = append(txs, d)
						}
						block := store.Document{"height": b.Height, "slot": b.Slot, "id": b.Hash, "ancestor": b.Ancestor, "transactions": txs}
						if index > 0 {
							block = store.Document{"height": b.Height + 1, "slot": b.Slot + 1, "id": strings.Repeat("f", 64), "ancestor": b.Hash, "transactions": []any{}}
						}
						result = store.Document{"direction": "forward", "block": block, "tip": store.Document{"slot": b.Slot + StabilitySlots}}
						index++
					default:
						t.Error("unexpected fallback method", q["method"])
						return
					}
					if conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
						return
					}
				}
			}))
			defer server.Close()
			e.Provider.Config.OgmiosURL = server.URL
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"}))
			var height int64
			var originals int
			if checkErr := e.DB.Pool.QueryRow(ctx, `SELECT height,(SELECT count(*) FROM evidence_archive_records)FROM chain_history_cursor`).Scan(&height, &originals); checkErr != nil {
				t.Fatal(checkErr)
			}
			if kind == "transport-outage" {
				if err != nil || height != b.Height || originals != 0 || intersections.Load() != 2 {
					t.Fatal("unsafe fallback or invented originals", height, originals, intersections.Load(), err)
				}
			} else {
				if err == nil || height != b.Height-1 || originals != 0 {
					t.Fatal("unsafe source accepted", height, originals, err)
				}
				if kind == "invalid-native" && requests.Load() != 0 {
					t.Fatal("invalid native evidence silently fell back")
				}
			}
		})
	}
}

func TestNativeHistoryProducerRevivesColdDatumWithoutObjects(t *testing.T) {
	e, source, _, _ := archiveSettlementFixture(t, "native")
	ctx := context.Background()
	a := archiveSettlementDatums(t, e)
	key := evidence.Key{Network: "mainnet", Kind: evidence.Datum, Hash: source.DatumHash}
	payload, err := a.ReadEvidence(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	before, err := a.Lookup(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	a.Objects.(*archivetest.Memory).Remove(a.Policy.Bucket, before.Locator.Object)
	raw := historyRawTx(strings.Repeat("99", 32), []any{}, []any{}, nil)
	raw["datums"] = store.Document{source.DatumHash: hex.EncodeToString(payload.CBOR)}
	// Exercise the real history producer, including its relevance selector and
	// atomic datum wake. No archive-object call can satisfy this missing object.
	persistHistoryFixture(t, e, Block{Slot: 300, Hash: strings.Repeat("88", 32), Transactions: []store.Document{raw}})
	got, err := a.ReadEvidence(ctx, key)
	if err != nil || !bytes.Equal(got.CBOR, payload.CBOR) {
		t.Fatal("fresh witness did not revive cold evidence", err)
	}
	after, err := a.Lookup(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.Payload.Provenance, after.Payload.Provenance) || before.Payload.SHA256 != after.Payload.SHA256 || !reflect.DeepEqual(before.Locator, after.Locator) {
		t.Fatal("fresh witness rewrote immutable archive provenance")
	}
}
