package indexer

import (
	"context"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
)

func TestProtocolRollupCycleWritesRowAndSurvivesFailures(t *testing.T) {
	db := &store.DB{Pool: testdb.Open(t)}
	ctx := context.Background()
	protocolRollupCycle(ctx, db, "mainnet", time.Now())
	row, err := db.ReadProtocolRollup(ctx)
	if err != nil || row == nil || row.Network != "mainnet" || row.Liquidity == nil || row.Tip != nil {
		t.Fatalf("cycle row: %+v %v", row, err)
	}
	first := row.Liquidity.ComputedAt
	// The next tick inside the liquidity interval keeps the aggregate.
	protocolRollupCycle(ctx, db, "mainnet", time.Now().Add(10*time.Second))
	if row, _ = db.ReadProtocolRollup(ctx); !row.Liquidity.ComputedAt.Equal(first) {
		t.Fatal("liquidity recomputed inside its interval")
	}
	// A canceled context fails quietly and leaves the row untouched.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	protocolRollupCycle(canceled, db, "mainnet", time.Now().Add(2*time.Minute))
	if row, _ = db.ReadProtocolRollup(ctx); !row.Liquidity.ComputedAt.Equal(first) {
		t.Fatal("canceled cycle wrote")
	}
	// A broken pool must be contained: the cycle recovers instead of panicking.
	protocolRollupCycle(ctx, &store.DB{}, "mainnet", time.Now())
}
