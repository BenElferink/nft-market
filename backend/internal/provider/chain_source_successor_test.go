package provider

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func successorFixture() (*AdderSource, *adderStream, Checkpoint, Point) {
	c := New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}})
	a := &AdderSource{Client: c}
	start := Point{Slot: 100, Hash: strings.Repeat("a", 64)}
	end := Point{Slot: 140, Hash: strings.Repeat("b", 64)}
	initial := Checkpoint{Network: "mainnet", WatchHash: strings.Repeat("c", 64), SchemaVersion: evidence.SchemaVersion, Height: 10, Point: &start, CoveredSlot: 100, Fence: Fence{JobID: "job-a", Token: 1}}
	prev := &adderStream{client: c, initial: initial, delivered: map[Point]int64{end: 14}, lastDelivered: &end}
	succ := Checkpoint{Network: "mainnet", WatchHash: initial.WatchHash, SchemaVersion: evidence.SchemaVersion, Height: 14, Point: &end, CoveredSlot: end.Slot, Fence: initial.Fence}
	return a, prev, succ, end
}

type nativeFixtureForSuccessor struct{}

func (nativeFixtureForSuccessor) Next(context.Context) (ChainEvent, error) {
	return ChainEvent{}, ErrChainSourceYield
}
func (nativeFixtureForSuccessor) Acknowledge(context.Context, Checkpoint) error { return nil }
func (nativeFixtureForSuccessor) Close() error                                  { return nil }

// OpenSuccessor may skip the opening proof only at the exact newest block the
// predecessor stream delivered; every other start is rejected before any
// provider or SQL work.
func TestOpenSuccessorRejectsAnyOtherStart(t *testing.T) {
	cases := map[string]func(a *AdderSource, prev *adderStream, cp *Checkpoint) ChainStream{
		"foreign stream": func(_ *AdderSource, _ *adderStream, _ *Checkpoint) ChainStream { return nativeFixtureForSuccessor{} },
		"other client": func(_ *AdderSource, prev *adderStream, _ *Checkpoint) ChainStream {
			prev.client = New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}})
			return prev
		},
		"older delivered point": func(_ *AdderSource, prev *adderStream, cp *Checkpoint) ChainStream {
			older := Point{Slot: 120, Hash: strings.Repeat("d", 64)}
			prev.delivered[older] = 12
			cp.Point, cp.Height = &older, 12
			return prev
		},
		"wrong height": func(_ *AdderSource, prev *adderStream, cp *Checkpoint) ChainStream { cp.Height = 15; return prev },
		"after rollback": func(_ *AdderSource, prev *adderStream, _ *Checkpoint) ChainStream {
			prev.lastDelivered = nil
			return prev
		},
		"other watch set": func(_ *AdderSource, prev *adderStream, cp *Checkpoint) ChainStream {
			cp.WatchHash = strings.Repeat("e", 64)
			return prev
		},
		"other network": func(_ *AdderSource, prev *adderStream, cp *Checkpoint) ChainStream {
			cp.Network = "preprod"
			return prev
		},
		"no point": func(_ *AdderSource, prev *adderStream, cp *Checkpoint) ChainStream { cp.Point = nil; return prev },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			a, prev, cp, _ := successorFixture()
			stream := mutate(a, prev, &cp)
			if s, err := a.OpenSuccessor(context.Background(), cp, stream); !errors.Is(err, ErrChainSourceEvidence) || s != nil {
				t.Fatal("successor opened from an unproven start", err)
			}
		})
	}
}

// The newest block is tracked across forward and backward events.
func TestAdderStreamTracksLastDeliveredBlock(t *testing.T) {
	s := &adderStream{delivered: map[Point]int64{}}
	p := Point{Slot: 5, Hash: strings.Repeat("f", 64)}
	s.recordDelivery(ChainEvent{Direction: ChainForward, Block: &OriginalBlock{Point: p, Height: 3}})
	if s.lastDelivered == nil || *s.lastDelivered != p || s.delivered[p] != 3 {
		t.Fatal("forward block not recorded", s.lastDelivered)
	}
	s.recordDelivery(ChainEvent{Direction: ChainBackward, RollbackTo: &p})
	if s.lastDelivered != nil {
		t.Fatal("a rollback point stayed a successor start")
	}
}

// A successor stream acknowledges nothing until its consumer adopts it, and
// adoption changes only the fence, exactly once.
func TestSuccessorStreamAdoptsConsumerFenceOnce(t *testing.T) {
	_, _, succ, end := successorFixture()
	next := Point{Slot: 150, Hash: strings.Repeat("9", 64)}
	s := &adderStream{initial: succ, successor: true, delivered: map[Point]int64{next: 15}}
	consumer := succ
	consumer.Fence = Fence{JobID: "job-b", Token: 7}
	committed := consumer
	committed.Height, committed.Point, committed.CoveredSlot = 15, &next, next.Slot
	if err := s.Acknowledge(context.Background(), committed); !errors.Is(err, ErrChainSourceEvidence) {
		t.Fatal("unadopted successor acknowledged", err)
	}
	for name, bad := range map[string]func(*Checkpoint){
		"height":  func(c *Checkpoint) { c.Height++ },
		"point":   func(c *Checkpoint) { p := Point{Slot: end.Slot, Hash: strings.Repeat("0", 64)}; c.Point = &p },
		"covered": func(c *Checkpoint) { c.CoveredSlot-- },
		"watch":   func(c *Checkpoint) { c.WatchHash = strings.Repeat("1", 64) },
		"fence":   func(c *Checkpoint) { c.Fence = Fence{} },
	} {
		cp := consumer
		bad(&cp)
		if err := s.AdoptFence(cp); err == nil {
			t.Fatal("adopted a different checkpoint:", name)
		}
	}
	if err := s.AdoptFence(consumer); err != nil {
		t.Fatal(err)
	}
	if err := s.AdoptFence(consumer); !errors.Is(err, ErrChainSourceEvidence) {
		t.Fatal("adopted twice", err)
	}
	stale := committed
	stale.Fence = succ.Fence
	if err := s.Acknowledge(context.Background(), stale); !errors.Is(err, ErrChainSourceEvidence) {
		t.Fatal("producer fence acknowledged an adopted stream", err)
	}
	if err := s.Acknowledge(context.Background(), committed); err != nil {
		t.Fatal(err)
	}
	ordinary := &adderStream{initial: succ}
	if err := ordinary.AdoptFence(consumer); !errors.Is(err, ErrChainSourceEvidence) {
		t.Fatal("an ordinary stream changed its fence", err)
	}
}

type waitRecordingAdmission struct {
	*store.DB
	mu    sync.Mutex
	waits []time.Duration
}

func (a *waitRecordingAdmission) ProviderSession(ctx context.Context, action string, r store.ProviderSessionRequest) (store.ProviderSessionDecision, error) {
	if action == "take" {
		a.mu.Lock()
		a.waits = append(a.waits, r.Wait)
		a.mu.Unlock()
	}
	return a.DB.ProviderSession(ctx, action, r)
}

// WithSessionWait shortens both the local wait and the SQL waiter's own
// expiry, and can never lengthen the configured wait.
func TestSessionWaitCapShortensQueueing(t *testing.T) {
	db := providerSQLFixture(t)
	holder := admittedClient(db, "ws://127.0.0.1:1", 5*time.Second)
	lease, err := holder.AcquireProviderSession(context.Background(), "ogmios")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	client := admittedClient(db, "ws://127.0.0.1:1", 5*time.Second)
	recorder := &waitRecordingAdmission{DB: db}
	client.Admission = recorder
	started := time.Now()
	_, err = client.AcquireProviderSession(WithSessionWait(context.Background(), 300*time.Millisecond), "ogmios")
	var capacity AdmissionError
	if !errors.As(err, &capacity) {
		t.Fatal("busy slot was not typed backpressure", err)
	}
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Fatal("capped wait queued for the configured wait", elapsed)
	}
	if _, err = client.AcquireProviderSession(WithSessionWait(context.Background(), time.Minute), "ogmios"); !errors.As(err, &capacity) {
		t.Fatal(err)
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if len(recorder.waits) < 2 || recorder.waits[0] != 300*time.Millisecond || recorder.waits[len(recorder.waits)-1] != 3*time.Second {
		t.Fatal("SQL waiter expiry", recorder.waits)
	}
}
