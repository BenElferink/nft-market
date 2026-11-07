package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

type frameAccounting struct {
	AdmissionStore
	allowed                            bool
	err                                error
	frames, released, separate, checks int
}

func (f *frameAccounting) RecordProviderStreamFrame(ctx context.Context, r store.ProviderSessionRequest) (bool, error) {
	f.frames++
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return f.allowed, f.err
}
func (f *frameAccounting) ProviderSession(_ context.Context, action string, _ store.ProviderSessionRequest) (store.ProviderSessionDecision, error) {
	if action == "check" {
		f.checks++
		return store.ProviderSessionDecision{AdmissionDecision: store.AdmissionDecision{Allowed: true}}, nil
	}
	f.released++
	return store.ProviderSessionDecision{}, nil
}
func (f *frameAccounting) RecordProviderMetric(context.Context, store.AdmissionPort, string, int) error {
	f.separate++
	return errors.New("separate counter write forbidden")
}
func TestStreamFrameAccountingUsesAtomicCapabilityAndFailsClosed(t *testing.T) {
	for _, kind := range []string{"valid", "stale", "sql-error", "canceled", "expired", "unsupported"} {
		t.Run(kind, func(t *testing.T) {
			f := &frameAccounting{allowed: true}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			leaseCtx, leaseCancel := context.WithCancel(context.Background())
			defer leaseCancel()
			c := &Client{Admission: f}
			deadline := time.Now().Add(time.Second)
			if kind == "stale" {
				f.allowed = false
			}
			if kind == "sql-error" {
				f.err = errors.New("private SQL failure")
			}
			if kind == "canceled" {
				cancel()
			}
			if kind == "expired" {
				deadline = time.Now().Add(-time.Second)
			}
			if kind == "unsupported" {
				c.Admission = &struct{ AdmissionStore }{f}
			}
			lease := &AdmissionLease{client: c, ctx: leaseCtx, cancel: leaseCancel, deadline: deadline,
				request: store.ProviderSessionRequest{Port: store.AdmissionPort{Provider: "utxorpc"}}}
			err := lease.RecordStreamFrame(ctx)
			if (err == nil) != (kind == "valid") {
				t.Fatalf("unexpected result: %v", err)
			}
			if f.separate != 0 {
				t.Fatal("fell back to partial metric writes")
			}
			if kind == "valid" && (f.frames != 1 || f.released != 0) {
				t.Fatal("valid frame not atomic")
			}
			if kind == "expired" && f.frames != 0 {
				t.Fatal("expired local turn wrote metrics")
			}
			if kind != "valid" && f.released != 1 {
				t.Fatal("failed frame did not close ownership")
			}
			if kind == "sql-error" && !errors.Is(err, ErrAdmissionUnavailable) {
				t.Fatal("SQL failure masked")
			}
			if kind == "stale" && !errors.Is(err, ErrAdmissionLeaseLost) {
				t.Fatal("stale owner accepted")
			}
		})
	}
}

func TestNativeFrameAccountingFailureCannotBecomeSourceYieldOrFallback(t *testing.T) {
	f := &frameAccounting{allowed: true, err: errors.New("SQL metric failure")}
	c := &Client{Admission: f}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deadline := time.Now().Add(time.Second)
	lease := &AdmissionLease{client: c, ctx: ctx, cancel: cancel, deadline: deadline, request: store.ProviderSessionRequest{Port: store.AdmissionPort{Provider: "utxorpc"}}}
	point := &Point{Slot: 1, Hash: strings.Repeat("a", 64)}
	raw, _ := json.Marshal(bridgeFrame{OK: true, Action: "reset", Tip: point, Reset: point})
	stream := &adderStream{client: c, lease: lease, deadline: deadline, encoder: json.NewEncoder(&bytes.Buffer{}), scanner: bufio.NewScanner(bytes.NewReader(raw))}
	_, err := stream.Next(context.Background())
	if !errors.Is(err, ErrAdmissionUnavailable) || errors.Is(err, ErrChainSourceYield) || errors.Is(err, ErrChainSourceUnavailable) {
		t.Fatal("accounting failure masked as stream yield/outage", err)
	}
	if f.checks != 1 || f.frames != 1 || f.separate != 0 {
		t.Fatal("pre-read check or atomic accounting changed", f.checks, f.frames, f.separate)
	}
}
