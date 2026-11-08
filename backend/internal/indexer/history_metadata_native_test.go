package indexer

import (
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

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/coder/websocket"
)

// Synthetic successor with internally consistent original/header/body bytes;
// this is a local decoder fixture, not evidence of an actual mainnet block.
func nativeRepairSuccessor(t *testing.T, prior provider.OriginalBlock) provider.OriginalBlock {
	t.Helper()
	encode := func(v any) cbor.RawMessage {
		raw, err := cbor.Encode(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	var parts, header, body []cbor.RawMessage
	if _, err := cbor.Decode(prior.Original.CBOR, &parts); err != nil {
		t.Fatal(err)
	}
	if _, err := cbor.Decode(parts[0], &header); err != nil {
		t.Fatal(err)
	}
	if _, err := cbor.Decode(header[0], &body); err != nil {
		t.Fatal(err)
	}
	ancestor, err := hex.DecodeString(prior.Point.Hash)
	if err != nil {
		t.Fatal(err)
	}
	body[0], body[1], body[2] = encode(uint64(prior.Height+1)), encode(uint64(prior.Point.Slot+1)), encode(ancestor)
	header[0] = encode(body)
	parts[0] = encode(header)
	raw := encode(parts)
	n, err := ledger.NewBlockFromCbor(prior.BlockType, raw)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: evidence.Block, Hash: n.Hash().String()}, raw, evidence.Provenance{Source: "synthetic-native-repair", BlockHash: n.Hash().String()})
	if err != nil {
		t.Fatal(err)
	}
	result := provider.OriginalBlock{BlockType: prior.BlockType, Height: prior.Height + 1, Point: provider.Point{Slot: prior.Point.Slot + 1, Hash: n.Hash().String()}, Ancestor: prior.Point.Hash, Original: payload}
	if _, err = DecodeOriginalBlock(result, "mainnet"); err != nil {
		t.Fatal(err)
	}
	return result
}

// Preflight authenticates target then resume; the later candidate proof is
// separate and may open only after the native transport has physically closed.
func nativeRepairPeer(t *testing.T, e *Engine, source *recordingNativeSource, target, resume, endpoint provider.Point, mode string) *atomic.Int32 {
	t.Helper()
	preclosed := make(chan struct{})
	nativeClosed := make(chan struct{})
	priorClose := source.stream.onClose
	source.stream.onClose = func() {
		if priorClose != nil {
			priorClose()
		}
		close(nativeClosed)
	}
	var sockets atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		index := sockets.Add(1)
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		if index == 1 {
			defer close(preclosed)
		} else {
			select {
			case <-nativeClosed:
			default:
				t.Error("node proof before native close")
				return
			}
		}
		finds := 0
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var q store.Document
			if json.Unmarshal(raw, &q) != nil {
				t.Error("bad request")
				return
			}
			var result store.Document
			switch q["method"] {
			case "queryNetwork/genesisConfiguration":
				magic := int64(764824073)
				if mode == "wrong-network" {
					magic++
				}
				result = store.Document{"networkMagic": magic}
			case "findIntersection":
				got := mapOf(q["params"])["points"].([]any)[0]
				want := endpoint
				if index == 1 {
					want = target
					if finds > 0 {
						want = resume
					}
				}
				if store.Number(mapOf(got), "slot") != want.Slot || store.String(mapOf(got), "id") != want.Hash {
					t.Error("proof did not bind exact target/resume/endpoint")
					return
				}
				rejected := index == 1 && ((mode == "target-reject" && finds == 0) || (mode == "resume-reject" && finds == 1)) || index > 1 && mode == "stability-reject"
				var point any = store.Document{"slot": want.Slot, "id": want.Hash}
				if rejected {
					point = "origin"
				}
				result = store.Document{"intersection": point, "tip": store.Document{"slot": endpoint.Slot + StabilitySlots, "id": strings.Repeat("c", 64)}}
				finds++
			default:
				t.Error("unexpected source fallback/RPC", q["method"])
				return
			}
			if conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	e.Provider.Config.OgmiosURL = server.URL
	e.Provider.Config.Public.NetworkMagic = 764824073
	source.onOpen = func() {
		select {
		case <-preclosed:
		case <-time.After(time.Second):
			t.Error("native opened before target/resume proof closed")
		}
	}
	return &sockets
}

func nativeRepairSeed(t *testing.T, e *Engine, b Block, target provider.OriginalBlock) {
	t.Helper()
	ctx := context.Background()
	e.Provider.Config.HistorySource = "adder"
	seedNativeCursor(t, e, b)
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_cursor SET height=$1,slot=$2,covered_slot=$2`, target.Height+100, target.Point.Slot+5000); err != nil {
		t.Fatal(err)
	}
	p := strings.Repeat("ee", 28)
	unit := p + "41"
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot,metadata,metadata_positions) VALUES($1,$2,1,$3,$3,'{"name":"legacy"}',jsonb_build_object('name',jsonb_build_object('slot',$3::bigint,'ordinal',0)))`, unit, p, b.Slot); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,name,body) VALUES('cardano',$1,$2,'41','1','legacy','{"quantity":"1","sentinel":"keep"}')`, unit, p); err != nil {
		t.Fatal(err)
	}
	seedMetadataRepair(t, e, target.Height, target.Point.Slot, target.Point.Hash)
	e.mintStart = &Block{Height: b.Height - 1, Slot: b.Slot - 1, Hash: b.Ancestor}
}
func nativeRepairClaim(t *testing.T, e *Engine, ctx context.Context) *queue.Job {
	t.Helper()
	j, err := e.Queue.Claim(ctx, "chain-indexer-discover")
	if err != nil || j == nil {
		t.Fatal(j, err)
	}
	return j
}

func TestNativeMetadataRepairBoundedTargetAndParity(t *testing.T) {
	o, b, expected := syntheticNativeFixture(t, false)
	next := nativeRepairSuccessor(t, o)
	cp := provider.Checkpoint{Network: "mainnet", Height: b.Height - 1, Point: &provider.Point{Slot: b.Slot - 1, Hash: b.Ancestor}, CoveredSlot: b.Slot - 1}
	for _, mode := range []string{"exact", "reset", "wrong-target", "overshoot", "corrupt", "metric-failure", "deep-reset"} {
		t.Run(mode, func(t *testing.T) {
			target := Block{Height: b.Height, Slot: b.Slot, Hash: b.Hash}
			stream := &nativeFixtureStream{events: []provider.ChainEvent{{Direction: provider.ChainForward, Block: &o, Tip: o.Point}, {Direction: provider.ChainForward, Block: &next, Tip: next.Point}}, terminal: provider.ErrChainSourceYield}
			switch mode {
			case "reset":
				stream.events = append([]provider.ChainEvent{{Direction: provider.ChainBackward, RollbackTo: cp.Point, Tip: o.Point}}, stream.events...)
			case "wrong-target":
				target.Hash = strings.Repeat("f", 64)
			case "overshoot":
				target.Slot--
			case "corrupt":
				bad := o
				bad.Original.CBOR = append([]byte(nil), o.Original.CBOR...)
				bad.Original.CBOR[len(bad.Original.CBOR)-1] ^= 1
				stream.events[0].Block = &bad
			case "metric-failure":
				target = Block{Height: next.Height, Slot: next.Point.Slot, Hash: next.Point.Hash}
				stream.events = stream.events[:1]
				stream.terminal = provider.ErrAdmissionUnavailable
			case "deep-reset":
				stream.events = []provider.ChainEvent{{Direction: provider.ChainBackward, RollbackTo: &provider.Point{Slot: 1, Hash: strings.Repeat("f", 64)}, Tip: o.Point}}
			}
			pull, err := pullNativeHistoryBounded(context.Background(), stream, cp, nil, metadataRepairUnits, &target)
			if mode != "exact" && mode != "reset" {
				if err == nil || len(pull.blocks) != 0 {
					t.Fatal("invalid native batch retained", mode, pull, err)
				}
				return
			}
			wantCalls := 1
			if mode == "reset" {
				wantCalls = 2
			}
			if err != nil || len(pull.blocks) != 1 || pull.blocks[0].Hash != b.Hash || pull.stop != "target" || stream.calls != wantCalls {
				t.Fatal("target overshot", pull, err, stream.calls)
			}
			got, err := decodeHistoryTransaction(pull.blocks[0].Transactions[0], b, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			want, err := decodeHistoryTransaction(expected, b, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			unit := strings.Repeat("ee", 28) + "41"
			if !reflect.DeepEqual(historyMintMetadata(got, unit), historyMintMetadata(want, unit)) {
				t.Fatal("native and independently built Ogmios metadata differ")
			}
		})
	}
}

func TestNativeMetadataRepairCommitFencesAndAck(t *testing.T) {
	for _, mode := range []string{"success", "ack-error", "lost-claim", "lost-source", "database-failure", "changed-repair", "target-reject", "resume-reject", "stability-reject", "wrong-network", "open-failure", "missing-source", "close-failure", "metric-failure", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			e := integrationEngine(t)
			o, b, _ := syntheticNativeFixture(t, false)
			next := nativeRepairSuccessor(t, o)
			nativeRepairSeed(t, e, b, next)
			user := ""
			if mode == "success" {
				p := strings.Repeat("cc", 28)
				ref := p + "000643b001"
				user = p + "000de14001"
				datum, err := cardano.Encode(map[string]any{"name": "current-reference", "type": "CIP68"})
				if err != nil {
					t.Fatal(err)
				}
				raw := historyRawTx(strings.Repeat("9", 64), []any{}, []any{historyRawOutput(historyAddress(t, "1"), "2000000", ref, "1", hex.EncodeToString(datum))}, store.Document{p: store.Document{ref[56:]: "1", user[56:]: "1"}})
				persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{raw}})
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			lease, err := e.DB.AcquireWorkerLease(ctx, "chain-source:mainnet", "native-repair", time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Release(context.Background())
			ctx = store.WithWorkerLease(provider.WithAdmissionClass(ctx, provider.AdmissionIngestion), lease)
			e.Queue.SourceLeaseRequired = true
			if _, err = queue.Enqueue(ctx, e.DB.Pool, "chain-indexer-discover", Work{Kind: "chain-metadata-repair"}, "native-repair", 0); err != nil {
				t.Fatal(err)
			}
			job := nativeRepairClaim(t, e, ctx)
			stream := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: []provider.ChainEvent{{Direction: provider.ChainForward, Block: &o, Tip: o.Point}, {Direction: provider.ChainForward, Block: &next, Tip: next.Point}}, terminal: provider.ErrChainSourceYield}}
			source := &recordingNativeSource{stream: stream}
			e.ChainSource = source
			nativeRepairPeer(t, e, source, next.Point, provider.Point{Slot: b.Slot - 1, Hash: b.Ancestor}, next.Point, mode)
			before := metadataProtectedSnapshot(t, e)
			priorOpen := source.onOpen
			source.onOpen = func() {
				priorOpen()
				switch mode {
				case "lost-claim":
					if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET claim_token=claim_token+1 WHERE id=$1::uuid`, job.ID); err != nil {
						t.Error(err)
					}
				case "lost-source":
					if err := lease.Release(ctx); err != nil {
						t.Error(err)
					}
					replacement, err := e.DB.AcquireWorkerLease(ctx, lease.Name, "native-repair-new", time.Minute)
					if err != nil {
						t.Error(err)
					} else {
						t.Cleanup(func() { replacement.Release(context.Background()) })
					}
				case "changed-repair":
					if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_metadata_repair SET target_hash=$1`, strings.Repeat("9", 64)); err != nil {
						t.Error(err)
					}
				case "shutdown":
					cancel()
				}
			}
			switch mode {
			case "database-failure":
				if _, err = e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.fail_native_repair()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RAISE EXCEPTION 'injected native repair failure';END$$;CREATE TRIGGER fail_native_repair BEFORE UPDATE ON chain_metadata_repair FOR EACH ROW EXECUTE FUNCTION application.fail_native_repair()`); err != nil {
					t.Fatal(err)
				}
			case "open-failure":
				source.err = provider.ErrChainSourceUnavailable
			case "missing-source":
				e.ChainSource = nil
			case "close-failure":
				stream.closeErr = errors.New("injected close failure")
			case "metric-failure":
				stream.events = stream.events[:1]
				stream.terminal = provider.ErrAdmissionUnavailable
			}
			var ackAttempts int
			stream.onAck = func(cp provider.Checkpoint) error {
				ackAttempts++
				saved, err := readMetadataRepair(context.Background(), e.DB.Pool, false)
				if err != nil {
					return err
				}
				if cp.Height != saved.Height || cp.Point == nil || cp.Point.Slot != saved.Slot || cp.Point.Hash != saved.Hash || cp.CoveredSlot != saved.Slot || cp.Fence.JobID != job.ID || cp.Fence.Token != job.Token {
					return errors.New("ACK differs from actual committed repair point/fence")
				}
				if mode == "ack-error" {
					return errors.New("injected ACK error")
				}
				return nil
			}
			err = e.Process(ctx, job)
			saved, readErr := readMetadataRepair(context.Background(), e.DB.Pool, false)
			if readErr != nil {
				t.Fatal(readErr)
			}
			committed := mode == "success" || mode == "ack-error"
			if committed {
				if saved.Height != next.Height || saved.Hash != next.Point.Hash || saved.State != "projecting" || ackAttempts != 1 || !stream.closed || stream.calls != 2 {
					t.Fatal(saved, ackAttempts, stream.closed)
				}
				if mode == "success" && err != nil || mode == "ack-error" && err == nil {
					t.Fatal(mode, err)
				}
				if len(source.opened) != 1 || source.opened[0].Height != b.Height-1 || source.opened[0].CoveredSlot != b.Slot-1 || source.opened[0].Point.Hash != b.Ancestor || source.opened[0].Fence.JobID != job.ID || source.opened[0].Fence.Token != job.Token {
					t.Fatal("repair inherited primary coverage or wrong fence", source.opened)
				}
				var canonical store.Document
				if readErr = e.DB.Pool.QueryRow(ctx, `SELECT metadata FROM chain_history_assets WHERE unit=$1`, strings.Repeat("ee", 28)+"41").Scan(store.ScanDocument(&canonical)); readErr != nil || canonical["name"] != "native-evidence" || mapOf(canonical["metadata"])["name"] != "native-evidence" {
					t.Fatal(canonical, readErr)
				}
				if mode == "ack-error" {
					if failErr := e.Queue.Fail(ctx, job, err); !errors.Is(failErr, queue.ErrLostClaim) {
						t.Fatal("postcommit failure recreated job effects", failErr)
					}
				}
				// A new real continuation performs projection with target proof only.
				nativeRepairPeer(t, e, source, next.Point, next.Point, next.Point, "")
				if err = e.Process(ctx, nativeRepairClaim(t, e, ctx)); err != nil || len(source.opened) != 1 {
					t.Fatal("projection opened unused native source", err, len(source.opened))
				}
				saved, _ = readMetadataRepair(ctx, e.DB.Pool, false)
				if saved.State != "complete" {
					t.Fatal(saved)
				}
				if user != "" {
					a, err := e.DB.Asset(ctx, user)
					if err != nil || a["name"] != "current-reference" || mapOf(a["metadata"])["type"] != "CIP68" || a["quantity"] != "1" {
						t.Fatal("current CIP68 projection lost", a, err)
					}
				}
			} else if err == nil || saved.Height != -1 || saved.State != "scanning" || ackAttempts != 0 {
				t.Fatal("failed repair committed/ACKed", mode, err, saved, ackAttempts)
			}
			if mode == "lost-claim" && !errors.Is(err, queue.ErrLostClaim) {
				t.Fatal(err)
			}
			if mode == "lost-source" && !errors.Is(err, store.ErrWorkerLeaseLost) {
				t.Fatal(err)
			}
			if after := metadataProtectedSnapshot(t, e); after != before {
				t.Fatal("metadata-only native repair changed protected quantities/cursor/evidence/CMS", mode)
			}
			var archive, jobs int
			if readErr = e.DB.Pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM evidence_archive_records),(SELECT count(*) FROM queue_failures)`).Scan(&archive, &jobs); readErr != nil || archive != 0 || jobs != 0 {
				t.Fatal(archive, jobs, readErr)
			}
		})
	}
}

func TestNativeMetadataRepairResumesItsOwnCommittedPoint(t *testing.T) {
	e := integrationEngine(t)
	o, b, _ := syntheticNativeFixture(t, false)
	target := nativeRepairSuccessor(t, o)
	nativeRepairSeed(t, e, b, target)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ctx = provider.WithAdmissionClass(ctx, provider.AdmissionIngestion)
	first := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: []provider.ChainEvent{{Direction: provider.ChainForward, Block: &o, Tip: o.Point}}, terminal: provider.ErrChainSourceYield}}
	source := &recordingNativeSource{stream: first}
	e.ChainSource = source
	nativeRepairPeer(t, e, source, target.Point, provider.Point{Slot: b.Slot - 1, Hash: b.Ancestor}, o.Point, "")
	before := metadataProtectedSnapshot(t, e)
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-metadata-repair"})); err != nil {
		t.Fatal(err)
	}
	saved, err := readMetadataRepair(ctx, e.DB.Pool, false)
	if err != nil || saved.Height != b.Height || saved.State != "scanning" || len(first.acks) != 1 || first.acks[0].Point == nil || *first.acks[0].Point != o.Point {
		t.Fatal(saved, first.acks, err)
	}
	// A process restart may reset/duplicate the committed endpoint; it must not
	// rewind it, inherit primary coverage, or repeat quantity effects.
	second := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: []provider.ChainEvent{{Direction: provider.ChainBackward, RollbackTo: &o.Point, Tip: o.Point}, {Direction: provider.ChainForward, Block: &o, Tip: o.Point}, {Direction: provider.ChainForward, Block: &target, Tip: target.Point}}, terminal: provider.ErrChainSourceYield}}
	source.stream = second
	nativeRepairPeer(t, e, source, target.Point, o.Point, target.Point, "")
	if err = e.Process(ctx, nativeRepairClaim(t, e, ctx)); err != nil {
		t.Fatal(err)
	}
	if len(source.opened) != 2 || source.opened[1].Height != b.Height || source.opened[1].CoveredSlot != b.Slot || *source.opened[1].Point != o.Point || len(second.acks) != 1 || *second.acks[0].Point != target.Point || second.calls != 3 {
		t.Fatal(source.opened, second.acks, second.calls)
	}
	if metadataProtectedSnapshot(t, e) != before {
		t.Fatal("restart changed protected history/quantity")
	}
}
