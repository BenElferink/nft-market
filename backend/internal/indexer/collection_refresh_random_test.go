package indexer

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Randomized differential: the same seeded history, committed as two pulls,
// must end in identical collections whether aggregation ran inline or through
// the deferred job body.
func TestHistoryCollectionRefreshDeferredMatchesSynchronousRandomized(t *testing.T) {
	ctx := context.Background()
	for seed := int64(1); seed <= 40; seed++ {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) {
			policies := []string{strings.Repeat("a", 56), strings.Repeat("c", 56)}
			var snapshots [2]string
			queued := 0
			for i, synchronous := range []bool{true, false} {
				t.Run(map[bool]string{true: "synchronous", false: "deferred"}[synchronous], func(t *testing.T) {
					e := integrationEngine(t)
					e.syncCollectionRefresh = synchronous
					rng := rand.New(rand.NewSource(seed))
					g := &mediaGenerator{t: t, rng: rng, policies: policies, supply: map[string]int{}, cip: map[string]*mediaCIPState{}, last: map[string]string{}, address: historyAddress(t, "1")}
					if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return seedMediaFixture(ctx, tx, rng, policies) }); err != nil {
						t.Fatal(err)
					}
					blocks := make([]Block, 0, 8)
					for b, n := 0, 3+rng.Intn(5); b < n; b++ {
						blocks = append(blocks, g.block(int64(100*(b+1))))
					}
					split := 1 + rng.Intn(len(blocks)-1)
					commitHistoryPull(t, e, blocks[:split])
					commitHistoryPull(t, e, blocks[split:])
					if !synchronous {
						for _, n := range pendingCollectionRefreshes(t, e) {
							queued += n
						}
						// Run the job body once per queued policy.
						if got := drainCollectionRefresh(t, e); got != queued {
							t.Fatal("jobs ran", got, "queued", queued)
						}
					}
					snapshots[i] = collectionSnapshot(t, e.DB.Pool)
				})
			}
			if snapshots[0] != snapshots[1] {
				t.Fatalf("deferred collections differ from synchronous (queued %d)\nsync     %s\ndeferred %s", queued, snapshots[0], snapshots[1])
			}
		})
	}
}
