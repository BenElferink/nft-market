package bridge

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	querypb "github.com/utxorpc/go-codegen/utxorpc/v1beta/query"
	syncpb "github.com/utxorpc/go-codegen/utxorpc/v1beta/sync"
	sdk "github.com/utxorpc/go-sdk"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"
	"google.golang.org/protobuf/proto"
)

type inspectRoundTrip func(*http.Request) (*http.Response, error)

func (f inspectRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestNoReplayPreservesFirstBodyAndClosesEmptyBody(t *testing.T) {
	for _, body := range []io.ReadCloser{nil, http.NoBody, io.NopCloser(bytes.NewBufferString("first exact bytes"))} {
		r, _ := http.NewRequest(http.MethodPost, "https://example.invalid", nil)
		r.Body = body
		original := r.Body
		called := false
		_, err := (noReplayTransport{base: inspectRoundTrip(func(q *http.Request) (*http.Response, error) {
			called = true
			if q.Body == nil || q.Body == http.NoBody {
				t.Fatal("empty body remains replayable")
			}
			got, e := io.ReadAll(q.Body)
			if e != nil {
				t.Fatal(e)
			}
			if original != nil && original != http.NoBody && string(got) != "first exact bytes" {
				t.Fatal("changed first body")
			}
			if fresh, e := q.GetBody(); fresh != nil || !errors.Is(e, errReplayRefused) {
				t.Fatal("rewind allowed", e)
			}
			return nil, q.Body.Close()
		})}).RoundTrip(r)
		if err != nil || !called || r.Body != original {
			t.Fatal("request mutation/close", err)
		}
	}
}

// Real HTTP/2 peer: the unwrapped control must replay, proving these frames
// exercise the pinned transport retry path rather than a mocked error branch.
func TestSDKNoReplayAfterHTTP2Refusal(t *testing.T) {
	for _, failure := range []string{"refused-stream", "goaway"} {
		for _, method := range []string{"empty-genesis", "follow-tip"} {
			for _, blocked := range []bool{false, true} {
				name := failure + "/" + method
				if blocked {
					name += "/blocked"
				} else {
					name += "/control"
				}
				t.Run(name, func(t *testing.T) {
					var requests atomic.Int32
					captured := make(chan []byte, 4)
					ln, err := net.Listen("tcp4", "127.0.0.1:0")
					if err != nil {
						t.Fatal(err)
					}
					var mu sync.Mutex
					var conns []net.Conn
					var workers sync.WaitGroup
					workers.Add(1)
					go func() {
						defer workers.Done()
						for {
							c, e := ln.Accept()
							if e != nil {
								return
							}
							mu.Lock()
							conns = append(conns, c)
							mu.Unlock()
							workers.Add(1)
							go func() {
								defer workers.Done()
								defer c.Close()
								_ = c.SetDeadline(time.Now().Add(3 * time.Second))
								preface := make([]byte, len(http2.ClientPreface))
								if _, e := io.ReadFull(c, preface); e != nil || string(preface) != http2.ClientPreface {
									return
								}
								f := http2.NewFramer(c, c)
								if f.WriteSettings() != nil {
									return
								}
								bodies := map[uint32][]byte{}
								for {
									frame, e := f.ReadFrame()
									if e != nil {
										return
									}
									var id uint32
									var done bool
									switch v := frame.(type) {
									case *http2.SettingsFrame:
										if !v.IsAck() {
											if f.WriteSettingsAck() != nil {
												return
											}
										}
										continue
									case *http2.HeadersFrame:
										requests.Add(1)
										id = v.StreamID
										bodies[id] = nil
										done = v.StreamEnded()
									case *http2.DataFrame:
										id = v.StreamID
										bodies[id] = append(bodies[id], v.Data()...)
										done = v.StreamEnded()
									default:
										continue
									}
									if !done {
										continue
									}
									captured <- bytes.Clone(bodies[id])
									delete(bodies, id)
									if requests.Load() == 1 {
										if failure == "refused-stream" {
											e = f.WriteRSTStream(id, http2.ErrCodeRefusedStream)
										} else {
											e = f.WriteGoAway(0, http2.ErrCodeNo, nil)
										}
									} else {
										var headers bytes.Buffer
										h := hpack.NewEncoder(&headers)
										_ = h.WriteField(hpack.HeaderField{Name: ":status", Value: "200"})
										_ = h.WriteField(hpack.HeaderField{Name: "content-type", Value: "application/grpc"})
										_ = h.WriteField(hpack.HeaderField{Name: "grpc-status", Value: "8"})
										_ = h.WriteField(hpack.HeaderField{Name: "grpc-message", Value: "private-provider-key-canary"})
										e = f.WriteHeaders(http2.HeadersFrameParam{StreamID: id, BlockFragment: headers.Bytes(), EndHeaders: true, EndStream: true})
									}
									if e != nil {
										return
									}
								}
							}()
						}
					}()
					defer func() {
						_ = ln.Close()
						mu.Lock()
						for _, c := range conns {
							_ = c.Close()
						}
						mu.Unlock()
						workers.Wait()
					}()
					transport := &http2.Transport{AllowHTTP: true, DialTLSContext: func(ctx context.Context, network, address string, _ *tls.Config) (net.Conn, error) {
						return (&net.Dialer{}).DialContext(ctx, network, address)
					}}
					defer transport.CloseIdleConnections()
					var rt http.RoundTripper = transport
					if blocked {
						rt = noReplayTransport{base: transport}
					}
					client := sdk.NewClient(sdk.WithBaseUrl("http://"+ln.Addr().String()), sdk.WithHttpClient(&http.Client{Transport: rt}))
					ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
					defer cancel()
					var message proto.Message
					if method == "empty-genesis" {
						q := &querypb.ReadGenesisRequest{}
						message = q
						_, err = client.ReadGenesisWithContext(ctx, connect.NewRequest(q))
					} else {
						q := &syncpb.FollowTipRequest{Intersect: []*syncpb.BlockRef{{Slot: 1, Hash: bytes.Repeat([]byte{1}, 32)}}}
						message = q
						s, e := client.FollowTipWithContext(ctx, connect.NewRequest(q))
						err = e
						if err == nil {
							s.Receive()
							err = s.Err()
							_ = s.Close()
						}
					}
					if err == nil || ctx.Err() != nil {
						t.Fatal("expected bounded transport rejection", err)
					}
					want := int32(2)
					if blocked {
						want = 1
						if !errors.Is(err, errReplayRefused) {
							t.Fatal("wrong replay refusal", err)
						}
					}
					if requests.Load() != want {
						t.Fatal("wrong physical dispatch count", requests.Load(), want)
					}
					payload, e := proto.Marshal(message)
					if e != nil {
						t.Fatal(e)
					}
					wire := make([]byte, 5)
					binary.BigEndian.PutUint32(wire[1:], uint32(len(payload)))
					wire = append(wire, payload...)
					for i := int32(0); i < want; i++ {
						select {
						case got := <-captured:
							if !bytes.Equal(got, wire) {
								t.Fatal("first/replayed RPC bytes changed")
							}
						default:
							t.Fatal("missing captured RPC")
						}
					}
					frame := pipelineFailure(followTipFailure(err))
					if frame.Error != "unavailable" && frame.Error != "resource-exhausted" {
						t.Fatal("unbounded error category", frame)
					}
				})
			}
		}
	}
}
