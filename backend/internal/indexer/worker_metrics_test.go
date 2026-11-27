package indexer

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestWorkerMetricsRequireBothPipelinesAndCurrentSourceLease(t *testing.T) {
	e := integrationEngine(t)
	e.ProcessID = "metric-owner"
	ctx := context.Background()
	state := &WorkerStatus{}
	cpu := &cpuSample{}
	m, err := collectWorkerMetrics(ctx, e, state, cpu)
	if err != nil || m.Ready || m.CPUPercent != nil || m.SourceLease.Live || len(m.Queues) != 5 {
		t.Fatalf("uninitialized metrics %+v %v", m, err)
	}
	state.setReady("chain", true)
	state.setReady("market", true)
	m, err = collectWorkerMetrics(ctx, e, state, cpu)
	if err != nil || m.Ready || m.CPUPercent == nil {
		t.Fatalf("missing source declared ready %+v %v", m, err)
	}
	lease, err := e.DB.AcquireWorkerLease(ctx, "chain-source:mainnet", e.ProcessID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	m, err = collectWorkerMetrics(ctx, e, state, cpu)
	if err != nil || !m.Ready || !m.SourceLease.ThisOwner || m.SourceLease.Fence != lease.Token || m.GoMemoryBytes == 0 {
		t.Fatalf("live metrics %+v %v", m, err)
	}
	if err = lease.Release(ctx); err != nil {
		t.Fatal(err)
	}
	m, err = collectWorkerMetrics(ctx, e, state, cpu)
	if err != nil || m.Ready || m.SourceLease.Live {
		t.Fatalf("expired source remained ready %+v %v", m, err)
	}
}

func TestContinuousWorkerRejectsSharedEngineState(t *testing.T) {
	e := &Engine{}
	if err := RunContinuous(context.Background(), e, e); err == nil {
		t.Fatal("shared engine admitted")
	}
}

func TestWorkerRejectsMisroutedOrUnfencedSourceWork(t *testing.T) {
	e := &Engine{Queue: queue.Queue{SourceLeaseRequired: true}}
	for _, kind := range []string{"chain-start", "chain-discover", "chain-metadata-repair"} {
		for _, name := range []string{"market-indexer", "chain-indexer-discover"} {
			job := &queue.Job{Queue: name, Payload: store.JSON(Work{Kind: kind})}
			if err := e.Process(context.Background(), job); !errors.Is(err, store.ErrWorkerLeaseLost) {
				t.Fatalf("admitted source work kind=%s queue=%s error=%v", kind, name, err)
			}
		}
	}
}

// A snapshot that times out must be logged and retried, never returned as a
// worker error that stops the broker (#279).
func TestWorkerMetricsTimeoutDoesNotStopPublisher(t *testing.T) {
	e := integrationEngine(t)
	e.ProcessID = "metrics-timeout-fixture"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	// A 1ns attempt budget makes every snapshot fail with context deadline exceeded.
	go func() {
		done <- publishWorkerMetricsEvery(ctx, e, &WorkerStatus{}, 10*time.Millisecond, time.Nanosecond)
	}()
	select {
	case err := <-done:
		t.Fatalf("publisher stopped on a timed-out snapshot: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
