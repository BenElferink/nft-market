// Package bridge embeds the pinned Adder pipeline behind a bounded byte-only
// protocol. It intentionally replaces the stock UTxO RPC input: that input
// drops post-action tips, normalizes absent NativeBytes and conflates Undo and
// Reset. The backend alone owns reconnect, checkpoint commit and acknowledgement.
package bridge

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/blinklabs-io/adder/event"
	"github.com/blinklabs-io/adder/pipeline"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
	querypb "github.com/utxorpc/go-codegen/utxorpc/v1beta/query"
	syncpb "github.com/utxorpc/go-codegen/utxorpc/v1beta/sync"
	sdk "github.com/utxorpc/go-sdk"
	"golang.org/x/net/http2"
)

const MaxNativeBytes = 8_000_000

type Point struct {
	Slot int64  `json:"slot_no"`
	Hash string `json:"header_hash"`
}
type Request struct {
	Op        string `json:"op"`
	URL       string `json:"url,omitempty"`
	Key       string `json:"key,omitempty"`
	KeyHeader string `json:"keyHeader,omitempty"`
	Magic     uint32 `json:"magic,omitempty"`
	Point     *Point `json:"point,omitempty"`
}
type Frame struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Action string `json:"action,omitempty"`
	Native []byte `json:"native,omitempty"`
	Tip    *Point `json:"tip,omitempty"`
	Reset  *Point `json:"reset,omitempty"`
}

type followStream interface {
	Receive() bool
	Msg() *syncpb.FollowTipResponse
	Err() error
	Close() error
}

var errUpstreamUnavailable = errors.New("upstream unavailable")
var errIntersectionUnavailable = errors.New("native intersection unavailable")
var errResourceExhausted = errors.New("upstream resource exhausted")

// An explicit history/intersection rejection is not a transient outage. Keep
// only a fixed category: provider messages may contain URLs or credentials.
func followTipFailure(err error) error {
	if connect.CodeOf(err) == connect.CodeNotFound {
		return errIntersectionUnavailable
	}
	return requestFailure(err)
}

func requestFailure(err error) error {
	if connect.CodeOf(err) == connect.CodeResourceExhausted {
		return errResourceExhausted
	}
	return errUpstreamUnavailable
}

func pipelineFailure(err error) Frame {
	switch {
	case errors.Is(err, errResourceExhausted):
		return Frame{Error: "resource-exhausted"}
	case errors.Is(err, errIntersectionUnavailable):
		return Frame{Error: "intersection-unavailable"}
	case errors.Is(err, errUpstreamUnavailable):
		return Frame{Error: "unavailable"}
	default:
		return Frame{Error: "invalid-evidence"}
	}
}

// nativeInput requests at most one upstream event per consumer demand. No
// observer, callback or event queue can report progress ahead of the backend.
type nativeInput struct {
	ctx    context.Context
	cancel context.CancelFunc
	stream followStream
	demand chan struct{}
	output chan event.Event
	errors chan error
	done   chan struct{}
}

func (n *nativeInput) Start() error {
	n.output, n.errors, n.done = make(chan event.Event), make(chan error, 1), make(chan struct{})
	go func() {
		defer close(n.done)
		for {
			select {
			case <-n.ctx.Done():
				return
			case <-n.demand:
			}
			if !n.stream.Receive() {
				n.errors <- followTipFailure(n.stream.Err())
				return
			}
			e, err := mapNative(n.stream.Msg())
			if err != nil {
				n.errors <- err
				return
			}
			select {
			case <-n.ctx.Done():
				return
			case n.output <- e:
			}
		}
	}()
	return nil
}
func (n *nativeInput) Stop() error                    { n.cancel(); err := n.stream.Close(); <-n.done; return err }
func (n *nativeInput) ErrorChan() <-chan error        { return n.errors }
func (n *nativeInput) InputChan() chan<- event.Event  { return nil }
func (n *nativeInput) OutputChan() <-chan event.Event { return n.output }

// The pipeline writes directly to this blocking, unbuffered durable output.
// The parent must request and read every frame; shutdown never ACKs a frame.
type blockingOutput struct{ events chan event.Event }

func (b *blockingOutput) Start() error                   { b.events = make(chan event.Event); return nil }
func (b *blockingOutput) Stop() error                    { return nil }
func (b *blockingOutput) ErrorChan() <-chan error        { return nil }
func (b *blockingOutput) InputChan() chan<- event.Event  { return b.events }
func (b *blockingOutput) OutputChan() <-chan event.Event { return nil }

func point(p *syncpb.BlockRef) (*Point, error) {
	if p == nil || p.GetSlot() > math.MaxInt64 || (len(p.GetHash()) != 32 && !(p.GetSlot() == 0 && len(p.GetHash()) == 0)) {
		return nil, errors.New("invalid post-action tip")
	}
	return &Point{Slot: int64(p.GetSlot()), Hash: hex.EncodeToString(p.GetHash())}, nil
}

func mapNative(r *syncpb.FollowTipResponse) (event.Event, error) {
	if r == nil {
		return event.Event{}, errors.New("missing response")
	}
	tip, err := point(r.GetTip())
	if err != nil {
		return event.Event{}, err
	}
	f := Frame{OK: true, Tip: tip}
	var native []byte
	switch {
	case r.GetApply() != nil:
		f.Action = "apply"
		native = r.GetApply().GetNativeBytes()
	case r.GetUndo() != nil:
		f.Action = "undo"
		native = r.GetUndo().GetNativeBytes()
	case r.GetReset_() != nil:
		f.Action = "reset"
		f.Reset, err = point(r.GetReset_())
		if err != nil {
			return event.Event{}, err
		}
		return event.New(event.TypeRollback, time.Now(), f, nil), nil
	default:
		return event.Event{}, errors.New("unsupported FollowTip action")
	}
	if len(native) == 0 || len(native) > MaxNativeBytes {
		return event.Event{}, errors.New("original native CBOR unavailable or oversized")
	}
	var wrapped blockfetch.WrappedBlock
	if consumed, decodeErr := cbor.Decode(native, &wrapped); decodeErr != nil || consumed != len(native) || wrapped.Type > ledger.BlockTypeConway {
		return event.Event{}, errors.New("unsupported original block")
	}
	b, err := ledger.NewBlockFromCbor(wrapped.Type, wrapped.RawBlock)
	if err != nil {
		return event.Event{}, errors.New("invalid original block")
	}
	f.Native = native
	typ := event.TypeBlock
	if f.Action == "undo" {
		typ = event.TypeRollback
	}
	return event.New(typ, time.Now(), f, event.NewBlockEvent(b, true)), nil
}

// Serve reads no credential-bearing command line or environment values. All
// credentials travel over the parent's private stdin pipe and errors are fixed
// labels. A process serves one bounded pull and never reconnects itself.
func Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if closer, ok := in.(io.ReadCloser); ok {
		stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
		defer stop()
	}
	if closer, ok := out.(io.WriteCloser); ok {
		stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
		defer stop()
	}
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 4096), 65536)
	commands := make(chan Request)
	// Watch stdin independently of a blocked FollowTip Receive. Losing the
	// parent pipe cancels the stream immediately, before the child hard bound.
	go func() {
		defer close(commands)
		defer cancel()
		for scan.Scan() {
			var q Request
			if json.Unmarshal(scan.Bytes(), &q) != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case commands <- q:
			}
		}
	}()
	enc := json.NewEncoder(out)
	var client *sdk.UtxorpcClient
	var p *pipeline.Pipeline
	var input *nativeInput
	var output *blockingOutput
	var verified bool
	defer func() {
		if p != nil {
			input.cancel()
			_ = p.Stop()
		}
	}()
	for {
		var q Request
		select {
		case <-ctx.Done():
			return ctx.Err()
		case command, ok := <-commands:
			if !ok {
				return ctx.Err()
			}
			q = command
		}
		f := Frame{OK: true}
		switch q.Op {
		case "verify":
			if client != nil {
				return errors.New("bridge already initialized")
			}
			headers := map[string]string{}
			if q.Key != "" {
				headers[q.KeyHeader] = q.Key
			}
			// TLS verification and redirects remain under the standard transport;
			// request responses and individual stream messages are bounded.
			transport := &http2.Transport{}
			if strings.HasPrefix(q.URL, "http://") {
				transport.AllowHTTP = true
				transport.DialTLSContext = func(ctx context.Context, network, address string, _ *tls.Config) (net.Conn, error) {
					return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, network, address)
				}
			}
			client = sdk.NewClient(sdk.WithBaseUrl(q.URL), sdk.WithHeaders(headers), sdk.WithHttpClient(&http.Client{Transport: noReplayTransport{base: transport}, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect denied") }}), sdk.WithConnectOptions(connect.WithReadMaxBytes(MaxNativeBytes+65536)))
			r, err := client.ReadGenesisWithContext(ctx, connect.NewRequest(&querypb.ReadGenesisRequest{}))
			if err != nil {
				f = pipelineFailure(requestFailure(err))
			} else if r.Msg.GetCardano() == nil || r.Msg.GetCardano().GetNetworkMagic() != q.Magic {
				f = Frame{Error: "network-mismatch"}
			} else {
				verified = true
			}
		case "open":
			if !verified || p != nil {
				return errors.New("bridge not verified")
			}
			intersect := []*syncpb.BlockRef{}
			if q.Point != nil {
				h, err := hex.DecodeString(q.Point.Hash)
				if err != nil || len(h) != 32 || q.Point.Slot < 0 {
					return errors.New("invalid intersection")
				}
				intersect = append(intersect, &syncpb.BlockRef{Slot: uint64(q.Point.Slot), Hash: h})
			} else {
				intersect = append(intersect, &syncpb.BlockRef{})
			}
			streamCtx, cancel := context.WithCancel(ctx)
			s, err := client.FollowTipWithContext(streamCtx, connect.NewRequest(&syncpb.FollowTipRequest{Intersect: intersect}))
			if err != nil {
				cancel()
				f = pipelineFailure(followTipFailure(err))
				break
			}
			input = &nativeInput{ctx: streamCtx, cancel: cancel, stream: s, demand: make(chan struct{})}
			output = &blockingOutput{}
			p = pipeline.New()
			p.AddInput(input)
			p.AddOutput(output)
			if err = p.Start(); err != nil {
				cancel()
				return errors.New("adder pipeline startup failed")
			}
		case "next":
			if p == nil {
				return errors.New("bridge stream not open")
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case input.demand <- struct{}{}:
			case err := <-p.ErrorChan():
				f = pipelineFailure(err)
			}
			if f.OK {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case err := <-p.ErrorChan():
					f = pipelineFailure(err)
				case e := <-output.events:
					var ok bool
					f, ok = e.Context.(Frame)
					if !ok {
						return errors.New("invalid pipeline output")
					}
				}
			}
		case "close":
			if p != nil {
				input.cancel()
				if err := p.Stop(); err != nil {
					f = Frame{Error: "close-failed"}
				}
				p = nil
			}
			if err := enc.Encode(f); err != nil {
				return err
			}
			return nil
		default:
			return errors.New("unsupported bridge command")
		}
		if err := enc.Encode(f); err != nil {
			return err
		}
	}
}
