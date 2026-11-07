package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	syncpb "github.com/utxorpc/go-codegen/utxorpc/v1beta/sync"
)

type failedFollowStream struct{ err error }

func (*failedFollowStream) Receive() bool                  { return false }
func (*failedFollowStream) Msg() *syncpb.FollowTipResponse { panic("failed stream has no message") }
func (s *failedFollowStream) Err() error                   { return s.err }
func (*failedFollowStream) Close() error                   { return nil }

func TestFollowTipFailureRetainsTypedRejectionWithoutProviderText(t *testing.T) {
	const canary = "private-provider-key-canary"
	for _, tc := range []struct {
		name  string
		err   error
		label string
	}{
		{"quota", connect.NewError(connect.CodeResourceExhausted, errors.New(canary+" unavailable")), "resource-exhausted"},
		{"wrapped-quota", fmt.Errorf("%s: %w", canary, connect.NewError(connect.CodeResourceExhausted, io.EOF)), "resource-exhausted"},
		{"not-found", connect.NewError(connect.CodeNotFound, errors.New(canary+" unavailable")), "intersection-unavailable"},
		{"wrapped-not-found", fmt.Errorf("%s: %w", canary, connect.NewError(connect.CodeNotFound, io.EOF)), "intersection-unavailable"},
		{"unavailable", connect.NewError(connect.CodeUnavailable, errors.New(canary+" not_found")), "unavailable"},
		{"wrapped-unavailable", fmt.Errorf("%s: %w", canary, connect.NewError(connect.CodeUnavailable, io.EOF)), "unavailable"},
		{"untyped-text-is-not-status", errors.New("not_found " + canary), "unavailable"},
		{"clean-stream-end", nil, "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Unary genesis preserves quota, while not-found is not an intersection
			// rejection for this method and retains its existing outage category.
			unaryLabel := tc.label
			if unaryLabel == "intersection-unavailable" {
				unaryLabel = "unavailable"
			}
			if got := pipelineFailure(requestFailure(tc.err)); got.OK || got.Error != unaryLabel {
				t.Fatal("unary error classification", got)
			}
			// Same classifier is used when FollowTip opening returns an error.
			if got := pipelineFailure(followTipFailure(tc.err)); got.OK || got.Error != tc.label {
				t.Fatal("opening error classification", got)
			}
			// Exercise the deferred SDK path: Receive=false must consult Err().
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			n := &nativeInput{ctx: ctx, cancel: cancel, stream: &failedFollowStream{err: tc.err}, demand: make(chan struct{})}
			if err := n.Start(); err != nil {
				t.Fatal(err)
			}
			select {
			case n.demand <- struct{}{}:
			case <-ctx.Done():
				t.Fatal("demand blocked")
			}
			var received error
			select {
			case received = <-n.errors:
			case <-ctx.Done():
				t.Fatal("deferred error blocked")
			}
			if err := n.Stop(); err != nil {
				t.Fatal(err)
			}
			for _, err := range []error{received, fmt.Errorf("pipeline wrapper: %w", received)} {
				frame := pipelineFailure(err)
				raw, _ := json.Marshal(frame)
				if frame.OK || frame.Error != tc.label || strings.Contains(string(raw), canary) || strings.Contains(err.Error(), canary) {
					t.Fatal("deferred category or redaction changed", frame)
				}
			}
		})
	}
	for _, err := range []error{nil, errors.New("upstream unavailable"), errors.New("invalid original bytes")} {
		if f := pipelineFailure(err); f.OK || f.Error != "invalid-evidence" {
			t.Fatal("untyped pipeline errors must not become outage fallback", f)
		}
	}
}
