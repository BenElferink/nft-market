package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

func claimBackfillPage(t *testing.T, e *Engine) (*queue.Job, Work) {
	t.Helper()
	j, err := e.Queue.Claim(context.Background(), "chain-indexer-discover")
	if err != nil || j == nil {
		t.Fatal("no backfill page", err)
	}
	var w Work
	if err = json.Unmarshal(j.Payload, &w); err != nil || w.Kind != venueBackfillKind || w.Backfill == nil {
		t.Fatal("page payload", w, err)
	}
	return j, w
}

// A native-source outage (#338: 17:12–17:19 UTC on 27 Nov) must never spend the
// page's attempts: once they ran out the queue finished the job, the primary
// stopped yielding and walked past the backfill's target.
func TestVenueBackfillSourceOutageDefersWithoutSpendingAttempts(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "adder"
	e.Venues = []Venue{{"jpg-v2", cardano.LegacyJPGAddress}}
	e.Gated = []GatedVenue{{"spacebudz", cardano.SpaceBudzV1Address, 1}}
	ctx := context.Background()
	base := e.historyWatchHashFor(0)
	cursor := sbBlock(13, 1300)
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',$1,$2,$3,$4,$2,0)`, cursor.Height, cursor.Slot, cursor.Hash, base); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ArmVenueBackfill(ctx, VenueBackfill{Venue: "spacebudz", Stage: 1, Resume: BackfillPoint{Height: 10, Slot: 1000, Hash: sbBlock(10, 1000).Hash}, MinSales: 1, MaxSales: 2, MinLovelace: "1", MaxLovelace: "2"}); err != nil {
		t.Fatal(err)
	}
	e.ChainSource = &recordingNativeSource{err: errors.Join(provider.ErrChainSourceUnavailable, errors.New("bridge child exited"))}
	leased := store.WithWorkerLease(ctx, &store.WorkerLease{Name: "chain-source:mainnet", Owner: "owner-a", Token: 3})
	target := &Block{Height: cursor.Height, Slot: cursor.Slot, Hash: cursor.Hash}
	// More outages than the job's max_attempts (6).
	for i := 0; i < 8; i++ {
		j, w := claimBackfillPage(t, e)
		_, native, _, err := e.venueBackfillNativePull(leased, j, *w.Backfill, target)
		var outage sourceOutage
		if native != nil || !errors.As(err, &outage) || !errors.Is(err, provider.ErrChainSourceUnavailable) {
			t.Fatal("an outage must come back as a deferrable source outage", err)
		}
		delay, ok := jobRetryDelay(err)
		if !ok || delay != venueBackfillOutageDelay {
			t.Fatal("the worker would fail the page instead of deferring it", delay, ok)
		}
		if err := e.Queue.DeferProvider(ctx, j, delay); err != nil {
			t.Fatal(err)
		}
		var finished, later bool
		var attempts int
		if err := e.DB.Pool.QueryRow(ctx, `SELECT finished_at IS NOT NULL,attempts,run_at>now() FROM indexer_jobs WHERE id=$1::uuid`, j.ID).Scan(&finished, &attempts, &later); err != nil {
			t.Fatal(err)
		}
		if finished || attempts != 0 || !later {
			t.Fatal("outage spent an attempt or finished the page", i, finished, attempts, later)
		}
		// The walk stays paused: discovery yields and the cursor holds.
		if pending, err := venueBackfillPending(ctx, e.DB.Pool, ""); err != nil || !pending {
			t.Fatal("the backfill stopped pausing the walk", err)
		}
		if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET run_at=now() WHERE id=$1::uuid`, j.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := queue.Enqueue(ctx, e.DB.Pool, "qa-indexer", Work{Kind: "chain-discover"}, "", 0); err != nil {
		t.Fatal(err)
	}
	dj, err := e.Queue.Claim(ctx, "qa-indexer")
	if err != nil || dj == nil {
		t.Fatal(err)
	}
	if err := e.discover(ctx, dj); err != nil {
		t.Fatal(err)
	}
	var height int64
	if err := e.DB.Pool.QueryRow(ctx, `SELECT height FROM chain_history_cursor`).Scan(&height); err != nil || height != cursor.Height {
		t.Fatal("the walk moved during the outage", height, err)
	}
	// Other failures keep their ordinary retry budget.
	for _, err := range []error{errors.New("decode failed"), provider.ErrChainSourceUnavailable} {
		if _, ok := jobRetryDelay(err); ok {
			t.Fatal("only a backfill page's source outage is deferred", err)
		}
	}
}

// --resume re-arms a halted run from its last committed page with that page's
// counts, so the activation bounds apply to the whole run, and its target is
// the cursor the primary reached since the halt.
func TestVenueBackfillResumesFromItsLastCommittedPage(t *testing.T) {
	// The run's one sale lands before the halt, or after it in a block the
	// primary walked (and spent) with the previous stage's watch set.
	for _, scenario := range []string{"sale-before-halt", "sale-after-halt"} {
		t.Run(scenario, func(t *testing.T) { testVenueBackfillResume(t, scenario == "sale-after-halt") })
	}
}

func testVenueBackfillResume(t *testing.T, saleAfterHalt bool) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	e.Venues = []Venue{{"jpg-v2", cardano.LegacyJPGAddress}}
	e.Gated = []GatedVenue{{"spacebudz", cardano.SpaceBudzLaunchAddress, 1}, {"spacebudz", cardano.SpaceBudzV1Address, 1}}
	ctx := context.Background()
	bud := cardano.SpaceBudzUnit("1599")
	buyerKey := strings.Repeat("aa", 28)
	seller, buyer := sbWallet(t, sbSellerKey), sbWallet(t, buyerKey)
	owner1, owner2 := sbWallet(t, cardano.SpaceBudzOwner1Key), sbWallet(t, cardano.SpaceBudzOwner2Key)
	listTx, buyTx := "4ccf8824c8b4286f7c7c2218cbfea65a933a97f212ba4cd36897e14c33d9f5e7", "e603f5ba48d389aba21c92e102f6004331f24cb6ad64fc5020e29e4e2f03d201"
	list := historyRawTx(listTx, []any{historyBatchInput(strings.Repeat("21", 32))}, []any{sbOutput(cardano.SpaceBudzV1Address, "1851850", map[string]string{bud: "1"}, sbOfferHash)}, nil)
	list["metadata"] = sbLabel405(t, map[uint64]string{0: sbOfferDatum})
	buy := historyRawTx(buyTx, []any{historyBatchInput(strings.Repeat("11", 32)), store.Document{"transaction": store.Document{"id": listTx}, "index": 0}}, []any{
		sbOutput(seller, "4392000000", nil, ""), sbOutput(owner1, "90000000", nil, ""), sbOutput(buyer, "1851850", map[string]string{bud: "1"}, ""), sbOutput(owner2, "18000000", nil, ""),
	}, nil)
	buy["requiredExtraSignatories"] = []any{buyerKey}
	buy["redeemers"] = []any{historyBatchRedeemer(1, cborHex(t, cbor.Tag{Number: 102, Content: []any{uint64(0), []any{}}}))}
	start := BackfillPoint{Height: 10, Slot: 1000, Hash: sbBlock(10, 1000).Hash}
	first, later := sbBlock(14, 1400), sbBlock(16, 1600)
	base := e.historyWatchHashFor(0)
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',$1,$2,$3,$4,$2,0)`, first.Height, first.Slot, first.Hash, base); err != nil {
		t.Fatal(err)
	}
	// One sale in the whole run: the resumed part alone has none.
	bounds := VenueBackfill{Venue: "spacebudz", Stage: 1, Resume: start, MinSales: 1, MaxSales: 1, MinLovelace: "4000000000", MaxLovelace: "5000000000"}
	if _, err := e.ResumeVenueBackfill(ctx, bounds); err == nil || !strings.Contains(err.Error(), "no committed venue backfill point") {
		t.Fatal("resume without a committed point must refuse", err)
	}
	if _, err := e.ArmVenueBackfill(ctx, bounds); err != nil {
		t.Fatal(err)
	}
	j, w := claimBackfillPage(t, e)
	if err := e.commitVenueBackfill(ctx, j, *w.Backfill, []Block{sbBlock(11, 1100, list)}, false, nil, provider.Checkpoint{}); err != nil {
		t.Fatal(err)
	}
	beforeHalt, afterHalt := sbBlock(12, 1200, buy), sbBlock(15, 1500)
	if saleAfterHalt {
		beforeHalt, afterHalt = sbBlock(12, 1200), sbBlock(15, 1500, buy)
	}
	j, w = claimBackfillPage(t, e)
	if err := e.commitVenueBackfill(ctx, j, *w.Backfill, []Block{beforeHalt}, false, nil, provider.Checkpoint{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ResumeVenueBackfill(ctx, bounds); err == nil || !strings.Contains(err.Error(), "already live") {
		t.Fatal("resume must refuse while a page is live", err)
	}
	// The halt: the page ran out of attempts, then the primary walked on.
	salesBefore := int64(1)
	if saleAfterHalt {
		salesBefore = 0
	}
	j, w = claimBackfillPage(t, e)
	if w.Backfill.Resume.Height != 12 || w.Backfill.Sales != salesBefore {
		t.Fatal("committed progress", w.Backfill)
	}
	// The queue finished the page as failed and recorded it for recovery.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET finished_at=now(),locked_until=NULL,last_error='authoritative native source unavailable' WHERE id=$1::uuid`, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO queue_failures(job_id,queue,payload,idempotency_key) SELECT id,queue,payload,idempotency_key FROM indexer_jobs WHERE id=$1::uuid`, j.ID); err != nil {
		t.Fatal(err)
	}
	if saleAfterHalt {
		// The primary applied the Buy to the retained listing while it walked on.
		var spent provider.Match
		if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, listTx+"#0").Scan(&spent); err != nil {
			t.Fatal(err)
		}
		index := uint32(1)
		spent.Spent = &provider.MatchSpend{Point: provider.Point{Slot: 1500, Hash: afterHalt.Hash}, TxHash: buyTx, InputIndex: &index, Redeemer: cborHex(t, cbor.Tag{Number: 102, Content: []any{uint64(0), []any{}}})}
		if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_outputs SET spent_slot=1500,spend_tx=$2,body=$3::jsonb,spent_tx_index=0 WHERE outref=$1`, listTx+"#0", buyTx, store.JSON(spent)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_cursor SET height=$1,slot=$2,block_hash=$3,covered_slot=$2`, later.Height, later.Slot, later.Hash); err != nil {
		t.Fatal(err)
	}
	// A page armed on another watch set is never resumed.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET payload=jsonb_set(payload,'{backfill,watch}',to_jsonb($2::text)) WHERE id=$1::uuid`, j.ID, strings.Repeat("e", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ResumeVenueBackfill(ctx, bounds); err == nil || !strings.Contains(err.Error(), "another watch set") {
		t.Fatal("resume across a watch change must refuse", err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET payload=jsonb_set(payload,'{backfill,watch}',to_jsonb($2::text)) WHERE id=$1::uuid`, j.ID, base); err != nil {
		t.Fatal(err)
	}
	// A release that changed the stage's addresses since the halt never resumes.
	gated := e.Gated
	e.Gated = gated[1:]
	if _, err := e.ResumeVenueBackfill(ctx, bounds); err == nil || !strings.Contains(err.Error(), "gated addresses changed") {
		t.Fatal("resume across an address change must refuse", err)
	}
	e.Gated = gated
	// Production's halted pages predate recorded addresses: they gated both
	// SpaceBudz.io instances, which is still the stage's set.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET payload=payload #- '{backfill,addresses}' WHERE id=$1::uuid`, j.ID); err != nil {
		t.Fatal(err)
	}
	armed, err := e.ResumeVenueBackfill(ctx, bounds)
	if err != nil {
		t.Fatal(err)
	}
	lovelaceBefore := "4500000000"
	if saleAfterHalt {
		lovelaceBefore = "0"
	}
	if armed.Resume.Height != 12 || armed.Target.Height != later.Height || armed.Sales != salesBefore || armed.SalesLovelace != lovelaceBefore || armed.Outputs != 1 || armed.Watch != base || armed.ResumedFrom != j.ID || armed.ResumedError == "" {
		t.Fatal("resumed run", armed)
	}
	var open int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM queue_failures WHERE job_id=$1::uuid AND resolved_at IS NULL`, j.ID).Scan(&open); err != nil || open != 0 {
		t.Fatal("the halted page would be recovered beside the resumed run", open, err)
	}
	if pending, err := venueBackfillPending(ctx, e.DB.Pool, ""); err != nil || !pending {
		t.Fatal("the resumed run does not pause the walk", err)
	}
	j, w = claimBackfillPage(t, e)
	if err := e.commitVenueBackfill(ctx, j, *w.Backfill, []Block{sbBlock(13, 1300), first, afterHalt, later}, true, nil, provider.Checkpoint{}); err != nil {
		t.Fatal(err)
	}
	var watch string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT watch_hash FROM chain_history_cursor`).Scan(&watch); err != nil {
		t.Fatal(err)
	}
	if watch != e.historyWatchHashFor(1) || e.activeStage.Load() != 1 {
		t.Fatal("the bounds did not see the whole run's single sale", watch)
	}
	var guards int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM spent_market_outputs WHERE outref=$1 AND spend_tx=$2`, listTx+"#0", buyTx).Scan(&guards); err != nil || guards != 1 {
		t.Fatal("spent market guard row", guards, err)
	}
}
