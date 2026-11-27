package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
)

// legacyWatchHash is the fingerprint main computed before gated venues existed.
func legacyWatchHash(network string, venues []Venue) string {
	keys := []string{network, "historical-references-and-body-signers-v2"}
	for _, v := range venues {
		keys = append(keys, v.Venue+":"+v.Address)
	}
	sort.Strings(keys)
	sum := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:])
}

func registryEngine(t *testing.T, e *Engine) *Engine {
	t.Helper()
	if err := json.Unmarshal(registry.Venues, &e.Venues); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(registry.GatedVenues, &e.Gated); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestGatedVenuesLeaveTheInstalledWatchFingerprintUnchanged(t *testing.T) {
	e := registryEngine(t, legacyJPGEngine())
	if len(e.Gated) != 2 {
		t.Fatal("gated SpaceBudz venues", e.Gated)
	}
	base := legacyWatchHash("mainnet", e.Venues)
	if e.historyWatchHash() != base || e.historyWatchHashFor(0) != base {
		t.Fatal("merged code must compute the pre-#338 fingerprint")
	}
	for _, v := range e.Watch() {
		if v.Venue == "spacebudz" {
			t.Fatal("gated venue watched before activation")
		}
	}
	extended := e.historyWatchHashFor(1)
	if extended == base || !e.syncWatchActivation(extended) || e.historyWatchHash() != extended || len(e.Watch()) != len(e.Venues)+2 {
		t.Fatal("activated fingerprint")
	}
	if !e.syncWatchActivation(base) || len(e.Watch()) != len(e.Venues) || e.syncWatchActivation(strings.Repeat("ab", 32)) {
		t.Fatal("base fingerprint must deactivate; unknown stays fatal")
	}
}

func TestMergedBrokerKeepsPullingWithTheBaseWatchSet(t *testing.T) {
	e := registryEngine(t, integrationEngine(t))
	e.Provider.Config.HistorySource = "ogmios"
	ctx := context.Background()
	// The installed production cursor carries the fingerprint main computed.
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',7,700,$1,$2,700,0)`, strings.Repeat("e", 64), legacyWatchHash("mainnet", e.Venues)); err != nil {
		t.Fatal(err)
	}
	height, slot, hash, err := e.historyCursor(ctx)
	if err != nil || height != 7 || slot != 700 || hash != strings.Repeat("e", 64) {
		t.Fatal("primary cursor refused with the merged gated registry", height, slot, err)
	}
	if err := e.refreshWatchActivation(ctx, e.DB.Pool); err != nil || e.activeStage.Load() > 0 {
		t.Fatal("gated venues activated without the backfill", err)
	}
}

func sbBlock(height, slot int64, txs ...store.Document) Block {
	return Block{Height: height, Slot: slot, Hash: strings.Repeat(string("0123456789abcdef"[height%16]), 64), Transactions: txs}
}

func TestVenueBackfillReReadsResumesAndActivates(t *testing.T) {
	for _, scenario := range []string{"activate", "hold", "primary-spent"} {
		t.Run(scenario, func(t *testing.T) {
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
			other := historyRawTx(strings.Repeat("3c", 32), []any{historyBatchInput(strings.Repeat("22", 32))}, []any{sbOutput(sbWallet(t, strings.Repeat("dd", 28)), "5000000", nil, "")}, nil)
			buy := historyRawTx(buyTx, []any{historyBatchInput(strings.Repeat("11", 32)), store.Document{"transaction": store.Document{"id": listTx}, "index": 0}}, []any{
				sbOutput(seller, "4392000000", nil, ""), sbOutput(owner1, "90000000", nil, ""), sbOutput(buyer, "1851850", map[string]string{bud: "1"}, ""), sbOutput(owner2, "18000000", nil, ""),
			}, nil)
			buy["requiredExtraSignatories"] = []any{buyerKey}
			buy["redeemers"] = []any{historyBatchRedeemer(1, cborHex(t, cbor.Tag{Number: 102, Content: []any{uint64(0), []any{}}}))}
			start := BackfillPoint{Height: 10, Slot: 1000, Hash: sbBlock(10, 1000).Hash}
			pages := [][]Block{{sbBlock(11, 1100, list, other)}, {sbBlock(12, 1200), sbBlock(13, 1300, buy)}}
			target := pages[1][1]
			base := e.historyWatchHashFor(0)
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',$1,$2,$3,$4,$2,0)`, target.Height, target.Slot, target.Hash, base); err != nil {
				t.Fatal(err)
			}
			bounds := VenueBackfill{Venue: "spacebudz", Stage: 1, Resume: start, MinSales: 1, MaxSales: 2, MinLovelace: "4000000000", MaxLovelace: "5000000000"}
			if scenario == "hold" {
				bounds.MinSales, bounds.MaxSales = 900, 1100
			}
			armed, err := e.ArmVenueBackfill(ctx, bounds)
			if err != nil || armed.Target.Height != target.Height || armed.Watch != base {
				t.Fatal("arm", armed, err)
			}
			if _, err := e.ArmVenueBackfill(ctx, bounds); err == nil {
				t.Fatal("a second live backfill was armed")
			}
			// The primary yields while the backfill is live.
			if pending, err := venueBackfillPending(ctx, e.DB.Pool, ""); err != nil || !pending {
				t.Fatal("backfill not live", err)
			}
			claim := func() (*queue.Job, Work) {
				t.Helper()
				j, err := e.Queue.Claim(ctx, "chain-indexer-discover")
				if err != nil || j == nil {
					t.Fatal("no backfill page", err)
				}
				var w Work
				if err = json.Unmarshal(j.Payload, &w); err != nil || w.Kind != venueBackfillKind || w.Backfill == nil {
					t.Fatal("page payload", w, err)
				}
				return j, w
			}
			j, w := claim()
			if err := e.commitVenueBackfill(ctx, j, *w.Backfill, pages[0], false, nil, provider.Checkpoint{}); err != nil {
				t.Fatal(err)
			}
			// Resuming from a committed page never duplicates rows or fails.
			if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				s := *w.Backfill
				plan := decodedHistoryBlock{block: pages[0][0]}
				for _, raw := range pages[0][0].Transactions {
					decoded, err := decodeHistoryTransaction(raw, pages[0][0], "mainnet")
					if err != nil {
						return err
					}
					plan.transactions = append(plan.transactions, decoded)
				}
				return e.reduceVenueBackfillBlock(ctx, tx, plan, e.gatedAddresses("spacebudz", 1), &s)
			}); err != nil {
				t.Fatal("re-applied page", err)
			}
			j, w = claim()
			if w.Backfill.Resume.Height != 11 || w.Backfill.Outputs != 1 || w.Backfill.Transactions != 1 || w.Backfill.Datums != 1 {
				t.Fatal("first page progress", w.Backfill)
			}
			if scenario == "primary-spent" {
				// The primary applied the Buy after an earlier held run retained the
				// listing: the re-read still counts it and adds the market guard row.
				spent := provider.Match{}
				if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, listTx+"#0").Scan(&spent); err != nil {
					t.Fatal(err)
				}
				index := uint32(1)
				spent.Spent = &provider.MatchSpend{Point: provider.Point{Slot: 1300, Hash: target.Hash}, TxHash: buyTx, InputIndex: &index, Redeemer: cborHex(t, cbor.Tag{Number: 102, Content: []any{uint64(0), []any{}}})}
				if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_outputs SET spent_slot=1300,spend_tx=$2,body=$3::jsonb,spent_tx_index=0 WHERE outref=$1`, listTx+"#0", buyTx, store.JSON(spent)); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.commitVenueBackfill(ctx, j, *w.Backfill, pages[1], true, nil, provider.Checkpoint{}); err != nil {
				t.Fatal(err)
			}
			var guards int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM spent_market_outputs WHERE outref=$1 AND spend_tx=$2`, listTx+"#0", buyTx).Scan(&guards); err != nil || guards != 1 {
				t.Fatal("spent market guard row", guards, err)
			}
			var watch string
			var outputs, unrelated int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT watch_hash,(SELECT count(*) FROM chain_history_outputs WHERE address=$1),(SELECT count(*) FROM chain_history_transactions WHERE transaction_id=$2) FROM chain_history_cursor`, cardano.SpaceBudzV1Address, strings.Repeat("3c", 32)).Scan(&watch, &outputs, &unrelated); err != nil {
				t.Fatal(err)
			}
			if outputs != 1 || unrelated != 0 {
				t.Fatal("backfill must keep only gated-address history", outputs, unrelated)
			}
			if pending, _ := venueBackfillPending(ctx, e.DB.Pool, ""); pending {
				t.Fatal("finished backfill still live")
			}
			if scenario == "hold" {
				if watch != base || e.activeStage.Load() > 0 {
					t.Fatal("out-of-bounds counts must not activate")
				}
				return
			}
			if watch != e.historyWatchHashFor(1) || e.activeStage.Load() != 1 {
				t.Fatal("activation did not move the watch fingerprint")
			}
			if scenario == "primary-spent" {
				return
			}
			// After activation the market reads the backfilled rows and proves the sale.
			var m provider.Match
			if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, listTx+"#0").Scan(&m); err != nil || m.Spent == nil || m.Spent.TxHash != buyTx {
				t.Fatal("backfilled spend", err)
			}
			rows, err := e.historyMatches(ctx, cardano.SpaceBudzV1Address, nil)
			if err != nil || len(rows) != 1 {
				t.Fatal("market cannot read the activated venue", rows, err)
			}
			produced, err := e.historyMatches(ctx, "*@"+buyTx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if proof, err := e.spendEvidence(ctx, m, "spacebudz", produced); err != nil || proof.Action != "buy" || proof.PriceLovelace != "4500000000" {
				t.Fatal("backfilled Buy is not a proven sale", proof, err)
			}
		})
	}
}

// A parked native prefetch (#320) is the primary's successor segment. It must
// never be consumed across an armed backfill, a backfill page or activation.
func TestVenueBackfillNeverConsumesAParkedPrefetch(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	e.Venues = []Venue{{"jpg-v2", cardano.LegacyJPGAddress}}
	e.Gated = []GatedVenue{{"spacebudz", cardano.SpaceBudzV1Address, 1}}
	ctx := context.Background()
	base, extended := e.historyWatchHashFor(0), e.historyWatchHashFor(1)
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',13,1300,$1,$2,1300,0)`, strings.Repeat("d", 64), base); err != nil {
		t.Fatal(err)
	}
	start := provider.Point{Slot: 1300, Hash: strings.Repeat("d", 64)}
	lease := &store.WorkerLease{Name: "chain-source:mainnet", Owner: "owner-a", Token: 3}
	leased := store.WithWorkerLease(ctx, lease)
	park := func() *bool {
		canceled := false
		pf := &nativePrefetch{cp: provider.Checkpoint{Network: "mainnet", WatchHash: base, Height: 13, Point: &start, CoveredSlot: 1300}, leaseName: lease.Name, leaseOwner: lease.Owner, leaseToken: lease.Token, deadline: time.Now().Add(time.Second), done: make(chan struct{})}
		pf.cancel = func() {
			if !canceled {
				canceled = true
				close(pf.done)
			}
		}
		e.prefetch.mu.Lock()
		e.prefetch.slot = pf
		e.prefetch.mu.Unlock()
		return &canceled
	}
	if _, err := e.ArmVenueBackfill(ctx, VenueBackfill{Venue: "spacebudz", Stage: 1, Resume: BackfillPoint{Height: 10, Slot: 1000, Hash: strings.Repeat("a", 64)}, MinSales: 1, MaxSales: 2, MinLovelace: "1", MaxLovelace: "2"}); err != nil {
		t.Fatal(err)
	}
	// Discovery yields to the armed backfill and drops the parked successor.
	canceled := park()
	if _, err := queue.Enqueue(ctx, e.DB.Pool, "qa-indexer", Work{Kind: "chain-discover"}, "", 0); err != nil {
		t.Fatal(err)
	}
	j, err := e.Queue.Claim(ctx, "qa-indexer")
	if err != nil || j == nil {
		t.Fatal(err)
	}
	if err := e.discover(ctx, j); err != nil {
		t.Fatal(err)
	}
	if !*canceled || e.takeNativePrefetch() != nil {
		t.Fatal("discovery kept a parked prefetch across an armed backfill")
	}
	// A backfill page pull (fixed target, venue unit bound) discards one.
	canceled = park()
	pf := e.takeNativePrefetch()
	target := &Block{Height: 13, Slot: 1300, Hash: start.Hash}
	_, s, reason := e.consumeNativePrefetch(leased, pf, pf.cp, nil, venueBackfillUnits, target, provider.CheckpointProof{Point: start, Height: 13}, true, &historyPullTrace{})
	if s != nil || reason != "discarded:other_pull" || !*canceled {
		t.Fatal("a backfill page consumed the primary's prefetch", reason)
	}
	// After activation the next ordinary pull's fingerprint no longer matches.
	canceled = park()
	pf = e.takeNativePrefetch()
	cp := pf.cp
	cp.WatchHash = extended
	if _, s, reason = e.consumeNativePrefetch(leased, pf, cp, nil, nativeDiscoveryUnits, nil, provider.CheckpointProof{Point: start, Height: 13}, true, &historyPullTrace{}); s != nil || reason != "discarded:checkpoint" || !*canceled {
		t.Fatal("a prefetch survived activation", reason)
	}
}

func TestGatedStagesKeepTheStageOneFingerprint(t *testing.T) {
	e := registryEngine(t, legacyJPGEngine())
	spacebudz := []Venue{}
	for _, v := range e.Gated {
		if v.Stage != 1 {
			t.Fatal("2021 SpaceBudz addresses must stay stage 1", v)
		}
		spacebudz = append(spacebudz, Venue{v.Venue, v.Address})
	}
	// #352 activated base + every gated venue: stage 1 must stay that fingerprint.
	stageOne := legacyWatchHash("mainnet", append(append([]Venue{}, e.Venues...), spacebudz...))
	// Pinned for the registry without a release; any edit to stage 1 fails here.
	if stageOne != "1bcd302b4ae58d21f634434678f7d659258623c8e5927c6fe1c894b795202f1d" {
		t.Fatal("stage-1 registry changed", stageOne)
	}
	if e.historyWatchHashFor(1) != stageOne || ValidateGated(e.Gated) != nil || ValidateGated([]GatedVenue{{"spacebudz", cardano.SpaceBudzV1Address, 0}}) == nil {
		t.Fatal("stage 1 changed the 2021 activation fingerprint")
	}
	e.Gated = append(e.Gated, GatedVenue{"spacebudz", "addr1zx4d0x8ssw4f2pkh5mmwg6wq6zdx7zvz8mzy8mhqmm5rp9qpz8gh3k", 2})
	if e.historyWatchHashFor(0) != legacyWatchHash("mainnet", e.Venues) || e.historyWatchHashFor(1) != stageOne || e.historyWatchHashFor(2) == stageOne {
		t.Fatal("a later stage must not change earlier fingerprints")
	}
	for stage, watched := range []int{len(e.Venues), len(e.Venues) + 2, len(e.Venues) + 3} {
		if !e.syncWatchActivation(e.historyWatchHashFor(stage)) || int(e.activeStage.Load()) != stage || len(e.Watch()) != watched {
			t.Fatal("stage sync", stage, len(e.Watch()))
		}
	}
	if e.syncWatchActivation(strings.Repeat("ab", 32)) {
		t.Fatal("unknown fingerprint must stay fatal")
	}
}

func TestGatedStagesActivateInOrderAndAPostCursorStageNeedsNoReRead(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	e.Venues = []Venue{{"jpg-v2", cardano.LegacyJPGAddress}}
	nebula := "addr1wx4d0x8ssw4f2pkh5mmwg6wq6zdx7zvz8mzy8mhqmm5rp9qhmtg0e"
	e.Gated = []GatedVenue{{"spacebudz", cardano.SpaceBudzV1Address, 1}, {"spacebudz", nebula, 2}}
	ctx := context.Background()
	cursor := BackfillPoint{Height: 13, Slot: 1300, Hash: strings.Repeat("d", 64)}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',$1,$2,$3,$4,$2,0)`, cursor.Height, cursor.Slot, cursor.Hash, e.historyWatchHashFor(0)); err != nil {
		t.Fatal(err)
	}
	empty := VenueBackfill{Venue: "spacebudz", Stage: 2, Resume: cursor, MinSales: 0, MaxSales: 0, MinLovelace: "0", MaxLovelace: "0"}
	if _, err := e.ArmVenueBackfill(ctx, empty); err == nil {
		t.Fatal("stage 2 armed before stage 1")
	}
	// Stage 1 activated (as the 2021 backfill does in its final commit).
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_cursor SET watch_hash=$1`, e.historyWatchHashFor(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ArmVenueBackfill(ctx, VenueBackfill{Venue: "spacebudz", Stage: 1, Resume: BackfillPoint{Height: 10, Slot: 1000, Hash: strings.Repeat("a", 64)}, MinSales: 1, MaxSales: 2, MinLovelace: "1", MaxLovelace: "2"}); err == nil {
		t.Fatal("an activated stage was armed again")
	}
	// A contract whose first transaction is after the covered slot: the range
	// to re-read is empty (resume = target), so the first page activates it.
	armed, err := e.ArmVenueBackfill(ctx, empty)
	if err != nil || armed.Target != cursor || armed.Watch != e.historyWatchHashFor(1) {
		t.Fatal("arm stage 2", armed, err)
	}
	j, err := e.Queue.Claim(ctx, "chain-indexer-discover")
	if err != nil || j == nil {
		t.Fatal("no stage-2 page", err)
	}
	var w Work
	if err = json.Unmarshal(j.Payload, &w); err != nil {
		t.Fatal(err)
	}
	if err = e.venueBackfill(ctx, j, w); err != nil {
		t.Fatal("empty re-read must activate without a chain read", err)
	}
	var watch string
	if err = e.DB.Pool.QueryRow(ctx, `SELECT watch_hash FROM chain_history_cursor`).Scan(&watch); err != nil || watch != e.historyWatchHashFor(2) || e.activeStage.Load() != 2 || len(e.Watch()) != 3 {
		t.Fatal("stage 2 activation", watch, e.activeStage.Load(), err)
	}
}
