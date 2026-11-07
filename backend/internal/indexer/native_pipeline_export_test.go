package indexer

// This file belongs only to the Go test package. The external integration test
// can therefore reuse the established original-byte fixture without adding an
// exported fixture or bypass to either production module.
import (
	"context"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func NativePipelineFixture(t *testing.T) (provider.OriginalBlock, Block, store.Document) {
	t.Helper()
	return syntheticNativeFixture(t, false)
}

func NativePipelineEngine(t *testing.T, db *store.DB, c config.Config, b Block, seed bool) *Engine {
	t.Helper()
	e := &Engine{DB: db, Queue: queue.Queue{DB: db}, Provider: provider.New(c)}
	e.Venues = []Venue{{Venue: "jpg-v3", Address: store.String(b.Transactions[0]["outputs"].([]any)[0].(store.Document), "address")}}
	var err error
	e.ChainSource, err = provider.NewConfiguredChainSource(e.Provider)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	if seed {
		seedNativeCursor(t, e, b)
	}
	return e
}

func NativePipelineDiscover(t *testing.T, ctx context.Context, e *Engine) error {
	t.Helper()
	return e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"}))
}
