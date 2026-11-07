// This explicitly test-only executable serves a single synthetic original block
// on loopback. It is built separately from the backend and is never in an image.
package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"connectrpc.com/connect"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	cardanopb "github.com/utxorpc/go-codegen/utxorpc/v1beta/cardano"
	querypb "github.com/utxorpc/go-codegen/utxorpc/v1beta/query"
	"github.com/utxorpc/go-codegen/utxorpc/v1beta/query/queryconnect"
	syncpb "github.com/utxorpc/go-codegen/utxorpc/v1beta/sync"
	"github.com/utxorpc/go-codegen/utxorpc/v1beta/sync/syncconnect"
	"golang.org/x/crypto/blake2b"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"
)

type input struct {
	Native       []byte `json:"native"`
	Mode         string `json:"mode"`
	PreviousSlot uint64 `json:"previousSlot,omitempty"`
}
type point struct {
	Slot uint64 `json:"slot"`
	Hash string `json:"hash"`
}
type stats struct {
	Genesis int     `json:"genesis"`
	Opened  int     `json:"opened"`
	Closed  int     `json:"closed"`
	Points  []point `json:"points"`
}
type peer struct {
	queryconnect.UnimplementedQueryServiceHandler
	syncconnect.UnimplementedSyncServiceHandler
	mu                      sync.Mutex
	stats                   stats
	wire                    []byte
	nextWire                []byte
	afterNextWire           []byte
	afterNext               *syncpb.BlockRef
	mode                    string
	previous, current, next *syncpb.BlockRef
}

func (p *peer) ReadGenesis(context.Context, *connect.Request[querypb.ReadGenesisRequest]) (*connect.Response[querypb.ReadGenesisResponse], error) {
	p.mu.Lock()
	p.stats.Genesis++
	n := p.stats.Genesis
	p.mu.Unlock()
	if p.mode == "quota-genesis" {
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("private-provider-key-canary"))
	}
	if n > 4 {
		return nil, connect.NewError(connect.CodeResourceExhausted, errors.New("fixture bound"))
	}
	magic := uint32(764824073)
	if p.mode == "wrong-network" {
		magic = 2
	}
	return connect.NewResponse(&querypb.ReadGenesisResponse{Config: &querypb.ReadGenesisResponse_Cardano{Cardano: &cardanopb.Genesis{NetworkMagic: magic}}}), nil
}
func same(a, b *syncpb.BlockRef) bool {
	return a != nil && b != nil && a.Slot == b.Slot && bytes.Equal(a.Hash, b.Hash)
}
func (p *peer) FollowTip(ctx context.Context, r *connect.Request[syncpb.FollowTipRequest], s *connect.ServerStream[syncpb.FollowTipResponse]) error {
	if len(r.Msg.Intersect) != 1 || (!same(r.Msg.Intersect[0], p.previous) && !same(r.Msg.Intersect[0], p.current)) {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("unrecognized synthetic point"))
	}
	p.mu.Lock()
	p.stats.Opened++
	n := p.stats.Opened
	p.stats.Points = append(p.stats.Points, point{r.Msg.Intersect[0].Slot, hex.EncodeToString(r.Msg.Intersect[0].Hash)})
	p.mu.Unlock()
	defer func() { p.mu.Lock(); p.stats.Closed++; p.mu.Unlock() }()
	if n > 3 {
		return connect.NewError(connect.CodeResourceExhausted, errors.New("fixture bound"))
	}
	if p.mode == "quota-open" {
		return connect.NewError(connect.CodeResourceExhausted, errors.New("private-provider-key-canary"))
	}
	if p.mode == "not-found" {
		return connect.NewError(connect.CodeNotFound, errors.New("fixture rejected intersection; private-provider-key-canary"))
	}
	if p.mode == "unavailable" {
		return connect.NewError(connect.CodeUnavailable, errors.New("fixture transport outage; private-provider-key-canary"))
	}
	if err := s.Send(&syncpb.FollowTipResponse{Action: &syncpb.FollowTipResponse_Reset_{Reset_: r.Msg.Intersect[0]}, Tip: r.Msg.Intersect[0]}); err != nil {
		return err
	}
	if p.mode == "quota-after-reset" {
		return connect.NewError(connect.CodeResourceExhausted, errors.New("private-provider-key-canary"))
	}
	if p.mode == "not-found-after-reset" {
		return connect.NewError(connect.CodeNotFound, errors.New("fixture deferred history rejection; private-provider-key-canary"))
	}
	if p.mode == "finite-progress" {
		first, last, firstPoint, lastPoint := p.wire, p.nextWire, p.current, p.next
		if same(r.Msg.Intersect[0], p.current) {
			first, last, firstPoint, lastPoint = p.nextWire, p.afterNextWire, p.next, p.afterNext
		}
		if err := s.Send(&syncpb.FollowTipResponse{Action: &syncpb.FollowTipResponse_Apply{Apply: &syncpb.AnyChainBlock{NativeBytes: first}}, Tip: firstPoint}); err != nil {
			return err
		}
		// The test-only diagnostic source stops after two delivered originals.
		if err := s.Send(&syncpb.FollowTipResponse{Action: &syncpb.FollowTipResponse_Apply{Apply: &syncpb.AnyChainBlock{NativeBytes: last}}, Tip: lastPoint}); err != nil {
			return err
		}
		<-ctx.Done()
		return ctx.Err()
	}
	wire := p.wire
	if p.mode == "malformed-native" {
		wire = []byte{0xff}
	}
	if err := s.Send(&syncpb.FollowTipResponse{Action: &syncpb.FollowTipResponse_Apply{Apply: &syncpb.AnyChainBlock{NativeBytes: wire}}, Tip: p.current}); err != nil {
		return err
	}
	if p.mode == "quota-after-apply" {
		return connect.NewError(connect.CodeResourceExhausted, errors.New("private-provider-key-canary"))
	}
	if p.mode == "not-found-after-apply" {
		return connect.NewError(connect.CodeNotFound, errors.New("fixture rejected retained history after a valid block; private-provider-key-canary"))
	}
	// The next internally valid synthetic block lies beyond the stable frontier.
	// Both initial ingestion and duplicate restart stop before projecting it.
	return s.Send(&syncpb.FollowTipResponse{Action: &syncpb.FollowTipResponse_Apply{Apply: &syncpb.AnyChainBlock{NativeBytes: p.nextWire}}, Tip: p.next})
}
func run() error {
	hardStop := time.AfterFunc(65*time.Second, func() { os.Exit(124) })
	defer hardStop.Stop()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	// Read at most one bounded stdin object. EOF is required by the caller.
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 12_000_001))
	if err != nil || len(data) > 12_000_000 {
		return errors.New("fixture input")
	}
	var in input
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&in) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("fixture input")
	}
	switch in.Mode {
	case "quota-genesis", "quota-open", "quota-after-reset", "quota-after-apply", "valid", "wrong-network", "malformed-native", "not-found", "not-found-after-reset", "not-found-after-apply", "unavailable", "finite-progress":
	default:
		return errors.New("fixture mode")
	}
	var envelope []cbor.RawMessage
	if _, err = cbor.Decode(in.Native, &envelope); err != nil || len(envelope) != 2 {
		return errors.New("fixture envelope")
	}
	var typ uint
	if _, err = cbor.Decode(envelope[0], &typ); err != nil {
		return errors.New("fixture type")
	}
	b, err := ledger.NewBlockFromCbor(typ, envelope[1])
	if err != nil || b.SlotNumber() < 1 {
		return errors.New("fixture block")
	}
	// Change only header position for an explicitly synthetic unstable successor.
	var parts, header, body []cbor.RawMessage
	if _, err = cbor.Decode(envelope[1], &parts); err != nil || len(parts) < 4 {
		return errors.New("fixture parts")
	}
	if _, err = cbor.Decode(parts[0], &header); err != nil || len(header) != 2 {
		return errors.New("fixture header")
	}
	if _, err = cbor.Decode(header[0], &body); err != nil || len(body) < 3 {
		return errors.New("fixture header body")
	}
	encode := func(v any) cbor.RawMessage {
		raw, e := cbor.Encode(v)
		if e != nil {
			panic("test fixture encoding")
		}
		return raw
	}
	currentHash := b.Hash()
	body[0], body[1], body[2] = encode(b.BlockNumber()+1), encode(b.SlotNumber()+1), encode(currentHash.Bytes())
	if in.Mode == "finite-progress" {
		parts[1] = encode([]any{})
		parts[2] = encode([]any{})
		parts[3] = encode(map[uint]any{})
		if len(parts) > 4 {
			parts[4] = encode([]any{})
		}
		if len(body) < 9 {
			return errors.New("fixture body fields")
		}
		var hashes []byte
		size := 0
		for _, part := range parts[1:] {
			h := blake2b.Sum256(part)
			hashes = append(hashes, h[:]...)
			size += len(part)
		}
		hash := blake2b.Sum256(hashes)
		body[7], body[8] = encode(uint64(size)), encode(hash[:])
	}
	header[0] = encode(body)
	parts[0] = encode(header)
	nextWire := encode([]any{typ, encode(parts)})
	nextBlock, err := ledger.NewBlockFromCbor(typ, encode(parts))
	if err != nil {
		return errors.New("fixture successor")
	}
	var afterNextWire []byte
	var afterNext *syncpb.BlockRef
	if in.Mode == "finite-progress" {
		body[0], body[1], body[2] = encode(nextBlock.BlockNumber()+1), encode(nextBlock.SlotNumber()+1), encode(nextBlock.Hash().Bytes())
		header[0] = encode(body)
		parts[0] = encode(header)
		afterNextWire = encode([]any{typ, encode(parts)})
		after, err := ledger.NewBlockFromCbor(typ, encode(parts))
		if err != nil {
			return errors.New("fixture second successor")
		}
		afterNext = &syncpb.BlockRef{Slot: after.SlotNumber(), Hash: after.Hash().Bytes()}
	}
	previous := b.PrevHash()
	current := b.Hash()
	p := &peer{wire: in.Native, nextWire: nextWire, mode: in.Mode, previous: &syncpb.BlockRef{Slot: b.SlotNumber() - 1, Hash: previous.Bytes()}, current: &syncpb.BlockRef{Slot: b.SlotNumber(), Hash: current.Bytes()}, next: &syncpb.BlockRef{Slot: nextBlock.SlotNumber(), Hash: nextBlock.Hash().Bytes()}}
	if in.Mode == "finite-progress" {
		if in.PreviousSlot >= b.SlotNumber() {
			return errors.New("fixture prior slot")
		}
		p.previous.Slot = in.PreviousSlot
		p.afterNextWire = afterNextWire
		p.afterNext = afterNext
	}
	mux := http.NewServeMux()
	path, handler := queryconnect.NewQueryServiceHandler(p)
	mux.Handle(path, handler)
	path, handler = syncconnect.NewSyncServiceHandler(p)
	mux.Handle(path, handler)
	mux.HandleFunc("GET /fixture-state", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		_ = json.NewEncoder(w).Encode(struct {
			stats
			Next      point  `json:"next"`
			AfterNext *point `json:"afterNext,omitempty"`
		}{p.stats, point{p.next.Slot, hex.EncodeToString(p.next.Hash)}, func() *point {
			if p.afterNext == nil {
				return nil
			}
			return &point{p.afterNext.Slot, hex.EncodeToString(p.afterNext.Hash)}
		}()})
	})
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	srv := &http.Server{Handler: h2c.NewHandler(mux, &http2.Server{}), ReadHeaderTimeout: time.Second, IdleTimeout: 5 * time.Second}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	if err = json.NewEncoder(os.Stdout).Encode(map[string]string{"url": "http://" + ln.Addr().String()}); err != nil {
		_ = srv.Close()
		return err
	}
	select {
	case <-ctx.Done():
		_ = srv.Close()
		<-done
		return nil
	case err := <-done:
		return err
	}
}
func main() {
	if run() != nil {
		os.Exit(1)
	}
}
