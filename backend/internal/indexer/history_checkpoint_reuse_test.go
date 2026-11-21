package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

// proofTrackingSource is a native source that implements the optional
// ProvenChainSource capability and records which open path each pull used.
type proofTrackingSource struct {
	streams  []*recordingNativeStream
	opens    []string // "proved" for Open, "reused" for OpenProven
	proofs   []provider.CheckpointProof
	openErrs map[int]error // keyed by open index
}

func (s *proofTrackingSource) next(kind string) (provider.ChainStream, error) {
	i := len(s.opens)
	s.opens = append(s.opens, kind)
	if err := s.openErrs[i]; err != nil {
		return nil, err
	}
	if len(s.streams) == 0 {
		return nil, errors.New("fixture has no stream for this open")
	}
	st := s.streams[0]
	s.streams = s.streams[1:]
	return st, nil
}
func (s *proofTrackingSource) Open(_ context.Context, _ provider.Checkpoint) (provider.ChainStream, error) {
	return s.next("proved")
}
func (s *proofTrackingSource) OpenProven(_ context.Context, _ provider.Checkpoint, proof provider.CheckpointProof) (provider.ChainStream, error) {
	s.proofs = append(s.proofs, proof)
	return s.next("reused")
}

type checkpointRig struct {
	t         *testing.T
	e         *Engine
	ctx       context.Context
	lease     *store.WorkerLease
	originals []provider.OriginalBlock
	decoded   []Block
	src       *proofTrackingSource
	depth     atomic.Int64 // independent head is the proved endpoint plus depth
	sessions  atomic.Int32 // independent Ogmios proof sessions, by genesis query
	mode      func(session int32) string
}

// newCheckpointRig seeds a durable cursor just before block 0 of a contiguous
// synthetic chain and installs a synthetic independent node whose head sits
// ImmutableSlots beyond whatever endpoint it is asked to prove.
func newCheckpointRig(t *testing.T, blocks int) *checkpointRig {
	t.Helper()
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "adder"
	originals, decoded, _ := denseNativeChain(t, blocks, 1)
	seedNativeCursor(t, e, decoded[0])
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	lease, err := e.DB.AcquireWorkerLease(ctx, "chain-source:mainnet", "owner-a", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lease.Release(context.Background()) })
	r := &checkpointRig{t: t, e: e, ctx: store.WithWorkerLease(ctx, lease), lease: lease, originals: originals, decoded: decoded, src: &proofTrackingSource{openErrs: map[int]error{}}}
	r.depth.Store(provider.ImmutableSlots)
	e.ChainSource = r.src
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		conn, err := websocket.Accept(w, req, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		session := r.sessions.Load()
		for {
			_, raw, err := conn.Read(req.Context())
			if err != nil {
				return
			}
			var q store.Document
			if json.Unmarshal(raw, &q) != nil {
				return
			}
			var result any
			switch q["method"] {
			case "queryNetwork/genesisConfiguration":
				session = r.sessions.Add(1)
				result = store.Document{"networkMagic": 764824073}
			case "findIntersection":
				mode := "valid"
				if r.mode != nil {
					mode = r.mode(session)
				}
				if mode == "unavailable" {
					return
				}
				p := q["params"].(map[string]any)["points"].([]any)[0].(map[string]any)
				slot := store.Number(p, "slot")
				intersection := any(store.Document{"slot": slot, "id": store.String(p, "id")})
				if mode == "rejected" {
					intersection = "origin"
				}
				result = store.Document{"intersection": intersection, "tip": store.Document{"slot": slot + r.depth.Load(), "id": strings.Repeat("c", 64)}}
			default:
				return
			}
			if conn.Write(req.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	e.Provider.Config.OgmiosURL = server.URL
	e.Provider.Config.Public.NetworkMagic = 764824073
	return r
}

// startPoint is the durable point a pull starts from: before block 0, or the
// first `done` blocks of the chain.
func (r *checkpointRig) startPoint(done int) provider.Point {
	if done == 0 {
		return provider.Point{Slot: r.decoded[0].Slot - 1, Hash: r.decoded[0].Ancestor}
	}
	return r.originals[done-1].Point
}

type streamStep struct {
	block  int // forward event for originals[block]; ignored when undo is set
	undo   *provider.Point
	isUndo bool
}

func fwd(i int) streamStep               { return streamStep{block: i} }
func undoTo(p provider.Point) streamStep { return streamStep{undo: &p, isUndo: true} }

// stream builds a native stream. With reset, it starts with the normal Reset to
// the intersection point that every real native stream begins with.
func (r *checkpointRig) stream(start provider.Point, reset bool, steps ...streamStep) *recordingNativeStream {
	var events []provider.ChainEvent
	tip := r.originals[len(r.originals)-1].Point
	if reset {
		p := start
		events = append(events, provider.ChainEvent{Direction: provider.ChainBackward, RollbackTo: &p, Tip: tip})
	}
	for _, step := range steps {
		if step.isUndo {
			events = append(events, provider.ChainEvent{Direction: provider.ChainBackward, RollbackTo: step.undo, Tip: tip})
			continue
		}
		o := r.originals[step.block]
		events = append(events, provider.ChainEvent{Direction: provider.ChainForward, Block: &o, Tip: tip})
	}
	return &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: events, terminal: provider.ErrChainSourceYield}}
}

// pull runs one discovery job against the next queued stream.
func (r *checkpointRig) pull(s *recordingNativeStream) error {
	return r.pullWith(r.ctx, s)
}

func (r *checkpointRig) pullWith(ctx context.Context, s *recordingNativeStream) error {
	r.t.Helper()
	r.src.streams = append(r.src.streams, s)
	return r.e.Process(ctx, claimWork(r.t, r.e, Work{Kind: "chain-discover"}))
}

func (r *checkpointRig) cursorHeight() int64 {
	r.t.Helper()
	var h int64
	if err := r.e.DB.Pool.QueryRow(context.Background(), `SELECT height FROM chain_history_cursor`).Scan(&h); err != nil {
		r.t.Fatal(err)
	}
	return h
}

func (r *checkpointRig) seedLoyalty() {
	r.t.Helper()
	h := strings.Repeat("a", 64)
	if _, err := r.e.DB.Pool.Exec(context.Background(), `INSERT INTO loyalty_programs(id,network,activation_slot,activation_hash,enabled,health,stable_slot,stable_hash) VALUES('test','mainnet',0,$1,true,'healthy',150,$1)`, h); err != nil {
		r.t.Fatal(err)
	}
}

func (r *checkpointRig) loyaltyHealth() string {
	r.t.Helper()
	var h string
	if err := r.e.DB.Pool.QueryRow(context.Background(), `SELECT health FROM loyalty_programs WHERE id='test'`).Scan(&h); err != nil {
		r.t.Fatal(err)
	}
	return h
}

func (r *checkpointRig) wantOpens(want ...string) {
	r.t.Helper()
	if !reflect.DeepEqual(r.src.opens, want) {
		r.t.Fatalf("open paths %v, want %v", r.src.opens, want)
	}
}

// commitSnapshot summarizes everything a committed pull leaves behind, minus
// per-job identifiers and wall-clock stamps.
func (r *checkpointRig) commitSnapshot(acks []provider.Checkpoint) string {
	r.t.Helper()
	var height, slot, covered int64
	var hash, watch string
	var txs, outbox, assets, history int
	if err := r.e.DB.Pool.QueryRow(context.Background(), `SELECT c.height,c.slot,c.block_hash,c.watch_hash,c.covered_slot,(SELECT count(*) FROM chain_history_transactions),(SELECT count(*) FROM evidence_archive_outbox),(SELECT count(*) FROM assets),(SELECT count(*) FROM chain_history_assets) FROM chain_history_cursor c`).Scan(&height, &slot, &hash, &watch, &covered, &txs, &outbox, &assets, &history); err != nil {
		r.t.Fatal(err)
	}
	s := fmt.Sprint(height, slot, hash, watch, covered, txs, outbox, assets, history)
	for _, a := range acks {
		s += fmt.Sprintf("|ack h=%d p=%v cov=%d w=%s", a.Height, *a.Point, a.CoveredSlot, a.WatchHash)
	}
	return s
}

// capturedTraces redirects structured logs and returns the parsed
// "history pull" lines.
type capturedTraces struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *capturedTraces) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Write(p)
}

func captureTraces(t *testing.T) *capturedTraces {
	t.Helper()
	c := &capturedTraces{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(c, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return c
}

func (c *capturedTraces) lines(t *testing.T) []map[string]any {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []map[string]any
	for _, raw := range bytes.Split(c.buf.Bytes(), []byte("\n")) {
		if len(raw) == 0 {
			continue
		}
		var line map[string]any
		if err := json.Unmarshal(raw, &line); err != nil {
			t.Fatal(err, string(raw))
		}
		if line["msg"] == "history pull" {
			out = append(out, line)
		}
	}
	return out
}

func TestNativeConsecutivePullsReuseImmutableCheckpointProof(t *testing.T) {
	snapshots := map[bool]string{}
	for _, reuse := range []bool{true, false} {
		reuse := reuse
		t.Run(fmt.Sprint("reuse=", reuse), func(t *testing.T) {
			traces := captureTraces(t)
			r := newCheckpointRig(t, 3)
			if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
				t.Fatal(err)
			}
			ctx := r.ctx
			if !reuse {
				// Same pull, but without a reusable proof: a different process
				// view of the lease makes the retained record ineligible.
				ctx = context.Background()
			}
			second := r.stream(r.startPoint(1), true, fwd(1))
			if err := r.pullWith(ctx, second); err != nil {
				t.Fatal(err)
			}
			if reuse {
				r.wantOpens("proved", "reused")
				want := provider.CheckpointProof{Point: r.originals[0].Point, Height: r.originals[0].Height, Tip: provider.Point{Slot: r.originals[0].Point.Slot + provider.ImmutableSlots, Hash: strings.Repeat("c", 64)}}
				if len(r.src.proofs) != 1 || r.src.proofs[0] != want {
					t.Fatalf("proof %+v, want %+v", r.src.proofs, want)
				}
			} else {
				r.wantOpens("proved", "proved")
			}
			lines := traces.lines(t)
			if len(lines) != 2 || lines[0]["checkpoint_proof"] != "proved" || lines[1]["checkpoint_proof"] != map[bool]string{true: "reused", false: "proved"}[reuse] {
				t.Fatalf("traces %v", lines)
			}
			if r.cursorHeight() != r.decoded[1].Height || len(second.acks) != 1 {
				t.Fatal("second pull did not commit and acknowledge", r.cursorHeight(), second.acks)
			}
			snapshots[reuse] = r.commitSnapshot(second.acks)
		})
	}
	if snapshots[true] == "" || snapshots[true] != snapshots[false] {
		t.Fatalf("reused pull changed SQL or ack:\n reused: %s\n proved: %s", snapshots[true], snapshots[false])
	}
}

func TestNativeCheckpointReuseRequiresSameSourceLease(t *testing.T) {
	for _, kind := range []string{"new-token", "nil-lease", "changed-watch-hash", "other-owner"} {
		t.Run(kind, func(t *testing.T) {
			r := newCheckpointRig(t, 3)
			if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
				t.Fatal(err)
			}
			ctx := r.ctx
			switch kind {
			case "new-token", "other-owner":
				owner := "owner-a"
				if kind == "other-owner" {
					owner = "owner-b"
				}
				if err := r.lease.Release(context.Background()); err != nil {
					t.Fatal(err)
				}
				replacement, err := r.e.DB.AcquireWorkerLease(context.Background(), "chain-source:mainnet", owner, time.Minute)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { replacement.Release(context.Background()) })
				if kind == "new-token" && replacement.Token == r.lease.Token {
					t.Fatal("replacement lease kept its fence")
				}
				ctx = store.WithWorkerLease(r.ctx, replacement)
			case "nil-lease":
				ctx = context.Background()
			case "changed-watch-hash":
				r.e.Venues = []Venue{{Venue: "other", Address: "addr_test_other"}}
				if _, err := r.e.DB.Pool.Exec(context.Background(), `UPDATE chain_history_cursor SET watch_hash=$1`, r.e.historyWatchHash()); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.pullWith(ctx, r.stream(r.startPoint(1), true, fwd(1))); err != nil {
				t.Fatal(err)
			}
			r.wantOpens("proved", "proved")
		})
	}
}

func TestNativeCheckpointReuseNeverSurvivesRestart(t *testing.T) {
	r := newCheckpointRig(t, 3)
	if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
		t.Fatal(err)
	}
	restarted := &Engine{DB: r.e.DB, Queue: r.e.Queue, Provider: r.e.Provider, ChainSource: r.src}
	t.Cleanup(restarted.Close)
	r.src.streams = append(r.src.streams, r.stream(r.startPoint(1), true, fwd(1)))
	if err := restarted.Process(r.ctx, claimWork(t, restarted, Work{Kind: "chain-discover"})); err != nil {
		t.Fatal(err)
	}
	r.wantOpens("proved", "proved")
	// Close also clears a retained proof on the original engine.
	if err := r.pull(r.stream(r.startPoint(2), true, fwd(2))); err != nil {
		t.Fatal(err)
	}
	if r.e.historyProof.nativeCheckpoint == nil {
		t.Fatal("fixture did not retain a proof")
	}
	r.e.Close()
	if r.e.historyProof.nativeCheckpoint != nil {
		t.Fatal("Close kept the checkpoint proof")
	}
}

func TestNativeCheckpointReuseClearedByError(t *testing.T) {
	for _, kind := range []string{"stability", "commit", "ack", "stream"} {
		t.Run(kind, func(t *testing.T) {
			r := newCheckpointRig(t, 3)
			if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
				t.Fatal(err)
			}
			second := r.stream(r.startPoint(1), true, fwd(1))
			switch kind {
			case "stability":
				r.mode = func(session int32) string {
					if session == 2 {
						return "unavailable"
					}
					return "valid"
				}
			case "commit":
				if _, err := r.e.DB.Pool.Exec(context.Background(), `CREATE FUNCTION application.reject_reuse_history()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'fixture database failure';END$$;CREATE TRIGGER reject_reuse_history BEFORE INSERT ON chain_history_assets FOR EACH ROW EXECUTE FUNCTION application.reject_reuse_history()`); err != nil {
					t.Fatal(err)
				}
			case "ack":
				second.onAck = func(provider.Checkpoint) error { return errors.New("fixture ack failure") }
			case "stream":
				second.terminal = provider.ErrChainSourceEvidence
				second.events = nil
			}
			if err := r.pull(second); err == nil {
				t.Fatal("failure expected")
			}
			r.wantOpens("proved", "reused")
			if r.e.historyProof.nativeCheckpoint != nil {
				t.Fatal("failed pull left a retained proof")
			}
			// The durable point is unchanged for stability/commit/stream failures:
			// without the clear, the next open would wrongly reuse the old proof.
			_ = r.pull(r.stream(r.startPoint(1), true))
			r.wantOpens("proved", "reused", "proved")
		})
	}
}

func TestNativeCheckpointReuseClearedByFallback(t *testing.T) {
	r := newCheckpointRig(t, 3)
	if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
		t.Fatal(err)
	}
	// The reused native open is unavailable; discovery proves Ogmios afresh and
	// falls back. The fallback never writes a proof and consumed the record.
	r.src.openErrs[1] = provider.ErrChainSourceUnavailable
	_ = r.pull(r.stream(r.startPoint(1), true, fwd(1)))
	r.wantOpens("proved", "reused")
	if r.e.historyProof.nativeCheckpoint != nil {
		t.Fatal("fallback left a retained proof")
	}
	_ = r.pull(r.stream(r.startPoint(1), true))
	r.wantOpens("proved", "reused", "proved")
}

func TestNativeRollbackBetweenPullsCannotCommitWithReusedProof(t *testing.T) {
	t.Run("undo-across-checkpoint", func(t *testing.T) {
		for _, kind := range []string{"undo", "covered-fork"} {
			t.Run(kind, func(t *testing.T) {
				r := newCheckpointRig(t, 3)
				if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
					t.Fatal(err)
				}
				r.seedLoyalty()
				second := r.stream(r.startPoint(1), false)
				want := errHistoryRollback
				if kind == "undo" {
					second.events = []provider.ChainEvent{{Direction: provider.ChainBackward, RollbackTo: &provider.Point{Slot: 1, Hash: strings.Repeat("f", 64)}, Tip: r.originals[2].Point}}
				} else {
					// A competing block at or below the already covered slot.
					fork := nativeRehead(t, r.originals[2], r.decoded[0].Height+1, r.decoded[0].Slot, r.originals[0].Point.Hash)
					second.events = []provider.ChainEvent{{Direction: provider.ChainForward, Block: &fork, Tip: fork.Point}}
					want = provider.ErrChainCheckpointContradiction
				}
				err := r.pull(second)
				if !errors.Is(err, want) {
					t.Fatalf("want %v, got %v", want, err)
				}
				r.wantOpens("proved", "reused")
				if len(second.acks) != 0 || r.cursorHeight() != r.decoded[0].Height || r.loyaltyHealth() != "suspended" {
					t.Fatal("rollback committed, acknowledged or left loyalty healthy", second.acks, r.cursorHeight(), r.loyaltyHealth())
				}
			})
		}
	})
	t.Run("stale-fork", func(t *testing.T) {
		r := newCheckpointRig(t, 3)
		if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
			t.Fatal(err)
		}
		r.seedLoyalty()
		// The independent node no longer knows the candidate's fork.
		r.mode = func(session int32) string {
			if session == 2 {
				return "rejected"
			}
			return "valid"
		}
		second := r.stream(r.startPoint(1), true, fwd(1))
		err := r.pull(second)
		if !errors.Is(err, provider.ErrChainCandidateChanged) {
			t.Fatal("stale fork was not rejected", err)
		}
		if len(second.acks) != 0 || r.cursorHeight() != r.decoded[0].Height || r.loyaltyHealth() != "healthy" {
			t.Fatal("stale fork committed, acknowledged or suspended early", second.acks, r.cursorHeight(), r.loyaltyHealth())
		}
		// The next pull must prove the checkpoint, and that proof now fails.
		r.src.openErrs[2] = provider.ErrChainCheckpointContradiction
		err = r.pull(r.stream(r.startPoint(1), true, fwd(1)))
		if !errors.Is(err, provider.ErrChainCheckpointContradiction) {
			t.Fatal(err)
		}
		r.wantOpens("proved", "reused", "proved")
		if r.loyaltyHealth() != "suspended" {
			t.Fatal("contradiction did not suspend loyalty")
		}
	})
	t.Run("not-found-open", func(t *testing.T) {
		r := newCheckpointRig(t, 3)
		if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
			t.Fatal(err)
		}
		sessions := r.sessions.Load()
		r.src.openErrs[1] = fmt.Errorf("source point not found: %w", provider.ErrChainSourceEvidence)
		err := r.pull(r.stream(r.startPoint(1), true, fwd(1)))
		if !errors.Is(err, provider.ErrChainSourceEvidence) || errors.Is(err, provider.ErrChainSourceUnavailable) {
			t.Fatal("NOT_FOUND was not an evidence error", err)
		}
		if r.sessions.Load() != sessions || r.cursorHeight() != r.decoded[0].Height {
			t.Fatal("NOT_FOUND fell back to Ogmios or advanced", r.sessions.Load(), sessions)
		}
		r.wantOpens("proved", "reused")
	})
}

func TestNativeCheckpointReuseSkippedAfterInPullRollback(t *testing.T) {
	start := func(r *checkpointRig) provider.Point { return r.startPoint(0) }
	for _, tc := range []struct {
		name  string
		steps func(r *checkpointRig) (reset bool, steps []streamStep)
		reuse bool
	}{
		{"initial-reset-only", func(r *checkpointRig) (bool, []streamStep) { return true, []streamStep{fwd(0)} }, true},
		{"no-reset", func(r *checkpointRig) (bool, []streamStep) { return false, []streamStep{fwd(0)} }, true},
		{"reset-after-buffering", func(r *checkpointRig) (bool, []streamStep) {
			return true, []streamStep{fwd(0), undoTo(start(r)), fwd(0)}
		}, false},
		{"undo-to-buffered-block", func(r *checkpointRig) (bool, []streamStep) {
			return true, []streamStep{fwd(0), fwd(1), undoTo(r.originals[0].Point), fwd(1)}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCheckpointRig(t, 4)
			reset, steps := tc.steps(r)
			if err := r.pull(r.stream(start(r), reset, steps...)); err != nil {
				t.Fatal(err)
			}
			done := int(r.cursorHeight()-r.decoded[0].Height) + 1
			if err := r.pull(r.stream(r.startPoint(done), true, fwd(done))); err != nil {
				t.Fatal(err)
			}
			want := "proved"
			if tc.reuse {
				want = "reused"
			}
			r.wantOpens("proved", want)
		})
	}
}

func TestNativeCheckpointReuseRequiresImmutableDepth(t *testing.T) {
	for _, tc := range []struct {
		depth int64
		want  string
	}{
		{provider.ImmutableSlots - 1, "proved"},
		{provider.ImmutableSlots, "reused"},
		{provider.ImmutableSlots + 1, "reused"},
		{StabilitySlots, "proved"},
	} {
		t.Run(fmt.Sprint(tc.depth), func(t *testing.T) {
			r := newCheckpointRig(t, 3)
			r.depth.Store(tc.depth)
			if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
				t.Fatal(err)
			}
			if err := r.pull(r.stream(r.startPoint(1), true, fwd(1))); err != nil {
				t.Fatal(err)
			}
			r.wantOpens("proved", tc.want)
		})
	}
}

func TestNativeCheckpointReuseExpires(t *testing.T) {
	for _, tc := range []struct {
		age  time.Duration
		want string
	}{
		{59 * time.Second, "reused"},
		{60 * time.Second, "reused"},
		{60*time.Second + time.Millisecond, "proved"},
	} {
		t.Run(tc.age.String(), func(t *testing.T) {
			r := newCheckpointRig(t, 3)
			base := time.Now()
			var offset atomic.Int64
			r.e.checkpointClock = func() time.Time { return base.Add(time.Duration(offset.Load())) }
			if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
				t.Fatal(err)
			}
			offset.Store(int64(tc.age))
			if err := r.pull(r.stream(r.startPoint(1), true, fwd(1))); err != nil {
				t.Fatal(err)
			}
			r.wantOpens("proved", tc.want)
		})
	}
}

func TestNativeMetadataRepairAlwaysProvesCheckpoint(t *testing.T) {
	r := newCheckpointRig(t, 3)
	if err := r.pull(r.stream(r.startPoint(0), true, fwd(0))); err != nil {
		t.Fatal(err)
	}
	h, s, hash, err := r.e.historyCursor(r.ctx)
	if err != nil {
		t.Fatal(err)
	}
	j := claimWork(t, r.e, Work{Kind: "chain-discover"})
	cp, err := r.e.sourceCheckpoint(r.ctx, j, h, s, hash)
	if err != nil {
		t.Fatal(err)
	}
	// Metadata repair reads the same durable point but never reuses the proof,
	// and it consumes the record.
	r.src.streams = append(r.src.streams, r.stream(r.startPoint(1), true))
	if _, _, err = r.e.pullChainSourceBounded(r.ctx, cp, nil, metadataRepairUnits, &Block{Height: h + 1}); err == nil {
		t.Fatal("empty repair stream cannot reach its target")
	}
	r.wantOpens("proved", "proved")
	if err := r.pull(r.stream(r.startPoint(1), true, fwd(1))); err != nil {
		t.Fatal(err)
	}
	r.wantOpens("proved", "proved", "proved")
}

func TestHistoryPullTraceReportsCheckpointProof(t *testing.T) {
	traces := captureTraces(t)
	r := newCheckpointRig(t, 3)
	for i := 0; i < 2; i++ {
		if err := r.pull(r.stream(r.startPoint(i), true, fwd(i))); err != nil {
			t.Fatal(err)
		}
	}
	lines := traces.lines(t)
	if len(lines) != 2 || lines[0]["source"] != "native" || lines[0]["checkpoint_proof"] != "proved" || lines[1]["checkpoint_proof"] != "reused" {
		t.Fatalf("native traces %v", lines)
	}
	// Only native pulls report it.
	traces2 := captureTraces(t)
	e := &Engine{WorkerStatus: &WorkerStatus{}}
	e.recordHistoryPull(newHistoryPullTrace("ogmios"), 0, 1, historyPull{}, nil)
	if got := traces2.lines(t); len(got) != 1 {
		t.Fatal(got)
	} else if _, ok := got[0]["checkpoint_proof"]; ok {
		t.Fatal("ogmios pull reported a checkpoint proof", got[0])
	}
}
