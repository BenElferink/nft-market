package indexer

import (
	"context"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger"
)

func TestNativeRetainImmutableCheckpointRequiresMatchingCommittedPoint(t *testing.T) {
	lease := &store.WorkerLease{Name: "chain-source:mainnet", Owner: "owner-a", Token: 3}
	ctx := store.WithWorkerLease(context.Background(), lease)
	point := provider.Point{Slot: 500000, Hash: strings.Repeat("b", 64)}
	committed := []Block{{Height: 90, Slot: point.Slot, Hash: point.Hash}}
	saved := func() provider.Checkpoint {
		return provider.Checkpoint{Network: "mainnet", WatchHash: strings.Repeat("a", 64), Height: 90, Point: &provider.Point{Slot: point.Slot, Hash: point.Hash}}
	}
	pull := historyPull{proofTip: provider.Point{Slot: point.Slot + provider.ImmutableSlots, Hash: strings.Repeat("c", 64)}}
	for _, tc := range []struct {
		name   string
		mutate func(*provider.Checkpoint)
		retain bool
	}{
		{"match", func(*provider.Checkpoint) {}, true},
		{"height", func(c *provider.Checkpoint) { c.Height++ }, false},
		{"slot", func(c *provider.Checkpoint) { c.Point.Slot-- }, false},
		{"hash", func(c *provider.Checkpoint) { c.Point.Hash = strings.Repeat("d", 64) }, false},
		{"nil-point", func(c *provider.Checkpoint) { c.Point = nil }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &Engine{}
			cp := saved()
			tc.mutate(&cp)
			e.retainImmutableCheckpoint(ctx, cp, committed, pull)
			if got := e.historyProof.nativeCheckpoint != nil; got != tc.retain {
				t.Fatalf("retained=%v, want %v", got, tc.retain)
			}
		})
	}
	t.Run("no-committed-blocks", func(t *testing.T) {
		e := &Engine{}
		e.retainImmutableCheckpoint(ctx, saved(), nil, pull)
		if e.historyProof.nativeCheckpoint != nil {
			t.Fatal("retained without a committed block")
		}
	})
}

// A Reset to the start point is the normal stream start only when nothing is
// buffered. With a bootstrap block already buffered it is an in-pull rollback.
func TestNativeBootstrapResetCountsAsInPullRollback(t *testing.T) {
	o, b := nativeFixture(t, "conway", ledger.BlockTypeConway)
	start := provider.Point{Slot: b.Slot - 1, Hash: b.Ancestor}
	cp := provider.Checkpoint{Network: "mainnet", Height: b.Height - 1, Point: &start, CoveredSlot: start.Slot}
	reset := provider.ChainEvent{Direction: provider.ChainBackward, RollbackTo: &start, Tip: o.Point}
	for _, tc := range []struct {
		name      string
		bootstrap []Block
		want      bool
	}{
		{"nothing-buffered", nil, false},
		{"bootstrap-buffered", []Block{{Height: cp.Height, Slot: start.Slot, Hash: start.Hash}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &nativeFixtureStream{events: []provider.ChainEvent{reset, {Direction: provider.ChainForward, Block: &o, Tip: o.Point}}, terminal: provider.ErrChainSourceYield}
			pull, err := pullNativeHistory(context.Background(), s, cp, tc.bootstrap, 48)
			if err != nil || pull.rolledBack != tc.want {
				t.Fatalf("rolledBack=%v err=%v, want %v", pull.rolledBack, err, tc.want)
			}
		})
	}
}
