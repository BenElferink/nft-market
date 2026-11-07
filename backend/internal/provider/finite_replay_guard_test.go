package provider

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/evidence"
)

func finiteTestPermit() FiniteReplayPermitForTest {
	return FiniteReplayPermitForTest{Scope: FiniteReplayScopeForTest, ExpiresAt: time.Now().Add(time.Minute), UTxOResource: FiniteUTxOResourceForTest, OgmiosResource: FiniteOgmiosResourceForTest}
}
func TestFiniteReplayPermitFailsClosed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, change := range []func(*FiniteReplayPermitForTest){func(p *FiniteReplayPermitForTest) { p.Scope = "" }, func(p *FiniteReplayPermitForTest) { p.ExpiresAt = time.Now().Add(-time.Second) }, func(p *FiniteReplayPermitForTest) { p.ExpiresAt = time.Now().Add(time.Hour) }, func(p *FiniteReplayPermitForTest) { p.UTxOResource = "other" }, func(p *FiniteReplayPermitForTest) { p.OgmiosResource = "other" }} {
		p := finiteTestPermit()
		change(&p)
		if _, err := NewFiniteReplayGuardForTest(ctx, p); err == nil {
			t.Fatal("bad permit admitted")
		}
	}
	if _, err := NewFiniteReplayGuardForTest(context.Background(), finiteTestPermit()); err == nil {
		t.Fatal("unbounded context admitted")
	}
}

type finiteCountTransport struct{ calls atomic.Int32 }

func (t *finiteCountTransport) RoundTrip(*http.Request) (*http.Response, error) {
	t.calls.Add(1)
	return nil, errors.New("must not dispatch")
}
func TestFiniteReplayProductionGateNeverUsesDiagnosticAdmission(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bridge")
	if os.WriteFile(path, []byte("#!/bin/sh\nexit 1\n"), 0700) != nil {
		t.Fatal("fixture file")
	}
	c := New(config.Config{HistorySource: "adder", Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, UTxORPCURL: "https://cardano-mainnet.utxorpc-m1.demeter.run", UTxORPCKeyHeader: "dmtr-api-key", AdderBridgePath: path})
	transport := &finiteCountTransport{}
	c.HTTP = &http.Client{Transport: transport}
	if config.ValidateChainSourceEndpoint(&c.Config) != nil {
		t.Fatal("valid shape refused")
	}
	if _, err := NewConfiguredChainSource(c); err == nil {
		t.Fatal("false capabilities admitted by constructor")
	}
	cp := Checkpoint{Network: "mainnet", SchemaVersion: evidence.SchemaVersion, WatchHash: strings.Repeat("a", 64), Height: 1, Point: &Point{Slot: 1, Hash: strings.Repeat("b", 64)}, Fence: Fence{JobID: "test", Token: 1}}
	if _, err := (&AdderSource{Client: c}).Open(context.Background(), cp); err == nil {
		t.Fatal("direct production Open admitted false flags")
	}
	if transport.calls.Load() != 0 || c.Config.UTxORPCOriginalCBOR || c.Config.UTxORPCMeteringVerified {
		t.Fatal("gate dispatched or mutated flags")
	}
}
func TestFiniteReplayCounterBounds(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		limit int
	}{{"turn", 2}, {"utxorpc", 4}, {"ogmios", 8}, {"upgrade", 4}, {"block", 4}, {"bytes", 16000000}} {
		g := &FiniteReplayGuardForTest{deadline: time.Now().Add(time.Minute)}
		if g.take(tc.kind, tc.limit) != nil || g.take(tc.kind, 1) == nil {
			t.Fatal(tc.kind)
		}
	}
	g := &FiniteReplayGuardForTest{deadline: time.Now().Add(time.Minute)}
	results := make(chan bool, 20)
	for i := 0; i < 20; i++ {
		go func() { results <- g.take("utxorpc", 1) == nil }()
	}
	ok := 0
	for i := 0; i < 20; i++ {
		if <-results {
			ok++
		}
	}
	if ok != 4 || g.Stats().UTxOCalls != 4 || g.take("ogmios", 8) != nil || g.take("ogmios", 1) == nil {
		t.Fatal("global/concurrent cap")
	}
}

type finiteErrorStream struct {
	step     int
	terminal error
}

func (s *finiteErrorStream) Next(context.Context) (ChainEvent, error) {
	s.step++
	if s.step == 1 {
		return ChainEvent{Direction: ChainForward, Block: &OriginalBlock{}}, nil
	}
	return ChainEvent{}, s.terminal
}
func (*finiteErrorStream) Acknowledge(context.Context, Checkpoint) error { return nil }
func (*finiteErrorStream) Close() error                                  { return nil }
func TestFiniteReplayAmbiguousFailureAfterPrefixCannotYieldOrFallback(t *testing.T) {
	for _, terminal := range []error{ErrChainSourceUnavailable, errors.Join(ErrChainSourceYield, ErrAdmissionLeaseLost), context.DeadlineExceeded} {
		g := &FiniteReplayGuardForTest{deadline: time.Now().Add(time.Minute)}
		s := &finiteReplayStream{ChainStream: &finiteErrorStream{terminal: terminal}, guard: g}
		if _, err := s.Next(context.Background()); err != nil {
			t.Fatal("valid prefix failed")
		}
		event, err := s.Next(context.Background())
		if err == nil || err == ErrChainSourceYield || errors.Is(err, ErrChainSourceUnavailable) || event.Block != nil {
			t.Fatal("ambiguous failure became usable prefix/fallback")
		}
	}
}
func TestFiniteReplayByteCapRefusesBeforeDelivery(t *testing.T) {
	g := &FiniteReplayGuardForTest{deadline: time.Now().Add(time.Minute), stats: FiniteReplayStatsForTest{OriginalBytes: 16000000, Blocks: 4}}
	s := &finiteReplayStream{ChainStream: &finiteErrorStream{}, guard: g}
	event, err := s.Next(context.Background())
	if err == nil || event.Block != nil || len(g.Originals()) != 0 {
		t.Fatal("overbound block delivered")
	}
}
func TestFiniteReplayUpgradeRefusesBeforeTransport(t *testing.T) {
	g := &FiniteReplayGuardForTest{deadline: time.Now().Add(time.Minute)}
	base := &finiteCountTransport{}
	tr := finiteReplayUpgrade{base: base, expected: "http://127.0.0.1:9999", guard: g}
	r, _ := http.NewRequest("GET", tr.expected, nil)
	for i := 0; i < 4; i++ {
		_, _ = tr.RoundTrip(r)
	}
	_, _ = tr.RoundTrip(r)
	wrong, _ := http.NewRequest("GET", "https://foreign.example", nil)
	_, _ = tr.RoundTrip(wrong)
	if base.calls.Load() != 4 {
		t.Fatal("excess/foreign upgrade dispatched")
	}
}

func TestFiniteReplayDeclaredStopDoesNotReadThirdOriginal(t *testing.T) {
	g := &FiniteReplayGuardForTest{deadline: time.Now().Add(time.Minute)}
	base := &finiteAlwaysBlockStream{}
	s := &finiteReplayStream{ChainStream: base, guard: g}
	for i := 0; i < 2; i++ {
		if _, err := s.Next(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if event, err := s.Next(context.Background()); err != ErrChainSourceYield || event.Block != nil || base.calls != 2 || g.Stats().Blocks != 2 {
		t.Fatal("finite boundary dispatched or failed to yield")
	}
}

type finiteAlwaysBlockStream struct{ calls int }

func (s *finiteAlwaysBlockStream) Next(context.Context) (ChainEvent, error) {
	s.calls++
	return ChainEvent{Direction: ChainForward, Block: &OriginalBlock{}}, nil
}
func (*finiteAlwaysBlockStream) Acknowledge(context.Context, Checkpoint) error { return nil }
func (*finiteAlwaysBlockStream) Close() error                                  { return nil }
