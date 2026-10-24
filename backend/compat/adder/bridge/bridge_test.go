package bridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/blinklabs-io/adder/event"
	"github.com/blinklabs-io/adder/pipeline"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
	cardanopb "github.com/utxorpc/go-codegen/utxorpc/v1beta/cardano"
	querypb "github.com/utxorpc/go-codegen/utxorpc/v1beta/query"
	"github.com/utxorpc/go-codegen/utxorpc/v1beta/query/queryconnect"
	syncpb "github.com/utxorpc/go-codegen/utxorpc/v1beta/sync"
	"github.com/utxorpc/go-codegen/utxorpc/v1beta/sync/syncconnect"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

func fixture(t *testing.T) ([]byte, *syncpb.BlockRef) {
	t.Helper()
	raw, err := os.ReadFile("../../../internal/evidence/testdata/conway_block.hex")
	if err != nil {
		t.Fatal(err)
	}
	wire, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	b, err := ledger.NewBlockFromCbor(ledger.BlockTypeConway, wire)
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := cbor.Encode(blockfetch.WrappedBlock{Type: ledger.BlockTypeConway, RawBlock: wire})
	if err != nil {
		t.Fatal(err)
	}
	return wrapped, &syncpb.BlockRef{Slot: b.SlotNumber(), Hash: b.Hash().Bytes()}
}

func TestNativeMapperRetainsActionTipAndRejectsLossyFallback(t *testing.T) {
	wire, tip := fixture(t)
	for _, kind := range []string{"apply", "undo", "reset", "protobuf", "missing-tip", "unwrapped", "suffix"} {
		t.Run(kind, func(t *testing.T) {
			r := &syncpb.FollowTipResponse{Action: &syncpb.FollowTipResponse_Apply{Apply: &syncpb.AnyChainBlock{NativeBytes: wire}}, Tip: tip}
			switch kind {
			case "undo":
				r.Action = &syncpb.FollowTipResponse_Undo{Undo: &syncpb.AnyChainBlock{NativeBytes: wire}}
			case "reset":
				r.Action = &syncpb.FollowTipResponse_Reset_{Reset_: tip}
			case "protobuf":
				r.Action = &syncpb.FollowTipResponse_Apply{Apply: &syncpb.AnyChainBlock{Chain: &syncpb.AnyChainBlock_Cardano{Cardano: &cardanopb.Block{Header: &cardanopb.BlockHeader{Slot: tip.Slot, Hash: tip.Hash}}}}}
			case "missing-tip":
				r.Tip = nil
			case "unwrapped":
				var w blockfetch.WrappedBlock
				cbor.Decode(wire, &w)
				r.GetApply().NativeBytes = w.RawBlock
			case "suffix":
				r.GetApply().NativeBytes = append(bytes.Clone(wire), 0)
			}
			e, err := mapNative(r)
			if kind == "protobuf" || kind == "missing-tip" || kind == "unwrapped" || kind == "suffix" {
				if err == nil {
					t.Fatal("unsupported evidence admitted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			f := e.Context.(Frame)
			if kind == "undo" && e.Type != "input.rollback" {
				t.Fatal("Undo was published as a forward event")
			}
			if f.Action != kind || f.Tip.Hash != hex.EncodeToString(tip.Hash) || kind != "reset" && !bytes.Equal(f.Native, wire) {
				t.Fatal("action/tip/original bytes changed", f)
			}
		})
	}
}

func TestAdderNativeMultiEraByteIdentity(t *testing.T) {
	for _, v := range []struct {
		name string
		typ  uint
	}{{"byron", ledger.BlockTypeByronMain}, {"shelley", ledger.BlockTypeShelley}, {"allegra", ledger.BlockTypeAllegra}, {"mary", ledger.BlockTypeMary}, {"alonzo", ledger.BlockTypeAlonzo}, {"babbage", ledger.BlockTypeBabbage}, {"conway", ledger.BlockTypeConway}} {
		t.Run(v.name, func(t *testing.T) {
			path := "../../../internal/indexer/testdata/native/" + v.name + "_block.hex"
			if v.name == "conway" {
				path = "../../../internal/evidence/testdata/conway_block.hex"
			}
			hexBytes, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			wire, err := hex.DecodeString(strings.TrimSpace(string(hexBytes)))
			if err != nil {
				t.Fatal(err)
			}
			b, err := ledger.NewBlockFromCbor(v.typ, wire)
			if err != nil {
				t.Fatal(err)
			}
			native, err := cbor.Encode(blockfetch.WrappedBlock{Type: v.typ, RawBlock: wire})
			if err != nil {
				t.Fatal(err)
			}
			e, err := mapNative(&syncpb.FollowTipResponse{Action: &syncpb.FollowTipResponse_Apply{Apply: &syncpb.AnyChainBlock{NativeBytes: native}}, Tip: &syncpb.BlockRef{Slot: b.SlotNumber() + 2160, Hash: b.Hash().Bytes()}})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(e.Context.(Frame).Native, native) || !bytes.Equal(e.Payload.(event.BlockEvent).BlockCbor, wire) {
				t.Fatal("Adder changed original native bytes")
			}
		})
	}
}

type testStream struct {
	ctx      context.Context
	response *syncpb.FollowTipResponse
	reads    atomic.Int64
}

func (s *testStream) Receive() bool                  { s.reads.Add(1); return s.ctx.Err() == nil }
func (s *testStream) Msg() *syncpb.FollowTipResponse { return s.response }
func (s *testStream) Err() error                     { return s.ctx.Err() }
func (s *testStream) Close() error                   { return nil }

func TestAdderPipelineStartupSlowConsumerAndCancelAreBounded(t *testing.T) {
	wire, tip := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &testStream{ctx: ctx, response: &syncpb.FollowTipResponse{Action: &syncpb.FollowTipResponse_Apply{Apply: &syncpb.AnyChainBlock{NativeBytes: wire}}, Tip: tip}}
	input := &nativeInput{ctx: ctx, cancel: cancel, stream: s, demand: make(chan struct{})}
	output := &blockingOutput{}
	p := pipeline.New()
	p.AddInput(input)
	p.AddOutput(output)
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	// Start may schedule input before output initialization; no event is read
	// without explicit demand and no callback/observer queue is involved.
	if s.reads.Load() != 0 {
		t.Fatal("startup consumed unrequested progress")
	}
	input.demand <- struct{}{}
	deadline := time.After(time.Second)
	for s.reads.Load() == 0 {
		select {
		case <-deadline:
			t.Fatal("input stalled")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	time.Sleep(15 * time.Millisecond)
	if s.reads.Load() != 1 {
		t.Fatal("slow consumer allowed unbounded prefetch")
	}
	select {
	case e := <-output.events:
		if !bytes.Equal(e.Context.(Frame).Native, wire) {
			t.Fatal("block lost")
		}
	case <-time.After(time.Second):
		t.Fatal("blocking output lost startup event")
	}
	done := make(chan error, 1)
	go func() { done <- p.Stop() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown failed to drain/cancel")
	}
}

type loopbackNode struct {
	queryconnect.UnimplementedQueryServiceHandler
	syncconnect.UnimplementedSyncServiceHandler
	wire   []byte
	tip    *syncpb.BlockRef
	magic  uint32
	opened atomic.Int64
	closed chan struct{}
}

func (n *loopbackNode) ReadGenesis(ctx context.Context, r *connect.Request[querypb.ReadGenesisRequest]) (*connect.Response[querypb.ReadGenesisResponse], error) {
	return connect.NewResponse(&querypb.ReadGenesisResponse{Config: &querypb.ReadGenesisResponse_Cardano{Cardano: &cardanopb.Genesis{NetworkMagic: n.magic}}}), nil
}
func (n *loopbackNode) FollowTip(ctx context.Context, r *connect.Request[syncpb.FollowTipRequest], s *connect.ServerStream[syncpb.FollowTipResponse]) error {
	n.opened.Add(1)
	defer close(n.closed)
	if len(r.Msg.Intersect) != 1 {
		return connect.NewError(connect.CodeInvalidArgument, io.EOF)
	}
	if err := s.Send(&syncpb.FollowTipResponse{Action: &syncpb.FollowTipResponse_Reset_{Reset_: r.Msg.Intersect[0]}, Tip: n.tip}); err != nil {
		return err
	}
	if err := s.Send(&syncpb.FollowTipResponse{Action: &syncpb.FollowTipResponse_Apply{Apply: &syncpb.AnyChainBlock{NativeBytes: n.wire}}, Tip: n.tip}); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestBridgeSDKTransportNetworkGateAndExactIntersection(t *testing.T) {
	for _, wrong := range []bool{false, true} {
		t.Run(map[bool]string{false: "native", true: "wrong-network"}[wrong], func(t *testing.T) {
			wire, tip := fixture(t)
			node := &loopbackNode{wire: wire, tip: tip, magic: 764824073, closed: make(chan struct{})}
			if wrong {
				node.magic = 2
			}
			mux := http.NewServeMux()
			path, h := queryconnect.NewQueryServiceHandler(node)
			mux.Handle(path, h)
			path, h = syncconnect.NewSyncServiceHandler(node)
			mux.Handle(path, h)
			server := httptest.NewServer(h2c.NewHandler(mux, &http2.Server{}))
			defer server.Close()
			inputRead, inputWrite := io.Pipe()
			outputRead, outputWrite := io.Pipe()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- Serve(ctx, inputRead, outputWrite); outputWrite.Close() }()
			enc := json.NewEncoder(inputWrite)
			scan := bufio.NewScanner(outputRead)
			scan.Buffer(make([]byte, 4096), 12_000_000)
			call := func(q Request) Frame {
				t.Helper()
				if err := enc.Encode(q); err != nil {
					t.Fatal(err)
				}
				if !scan.Scan() {
					t.Fatal("missing bridge frame", scan.Err())
				}
				var f Frame
				if err := json.Unmarshal(scan.Bytes(), &f); err != nil {
					t.Fatal(err)
				}
				return f
			}
			f := call(Request{Op: "verify", URL: server.URL, KeyHeader: "dmtr-api-key", Magic: 764824073})
			if wrong {
				if f.OK || f.Error != "network-mismatch" || node.opened.Load() != 0 {
					t.Fatal(f)
				}
				inputWrite.Close()
				<-done
				return
			}
			if !f.OK {
				t.Fatal(f)
			}
			point := &Point{Slot: int64(tip.Slot), Hash: hex.EncodeToString(tip.Hash)}
			if f = call(Request{Op: "open", Point: point}); !f.OK {
				t.Fatal(f)
			}
			if f = call(Request{Op: "next"}); f.Action != "reset" || *f.Reset != *point {
				t.Fatal("intersection changed", f)
			}
			if f = call(Request{Op: "next"}); f.Action != "apply" || !bytes.Equal(f.Native, wire) {
				t.Fatal("native byte transport changed", f)
			}
			if f = call(Request{Op: "close"}); !f.OK {
				t.Fatal(f)
			}
			inputWrite.Close()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			select {
			case <-node.closed:
			case <-time.After(time.Second):
				t.Fatal("upstream remained open after close")
			}
		})
	}
}
