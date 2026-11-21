package indexer

import (
	"context"
	"encoding/hex"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// runMediaPull commits blocks like one pull: batched with shared policy state,
// or one block at a time through the single-block path.
func runMediaPull(ctx context.Context, e *Engine, tx pgx.Tx, blocks []Block, batched bool) (map[string]*policyMediaState, error) {
	if !batched || len(blocks) == 1 {
		for _, block := range blocks {
			if err := e.persistHistoryBlock(ctx, tx, block); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	states := map[string]*policyMediaState{}
	for _, block := range blocks {
		if err := e.persistHistoryBlockDeferred(ctx, tx, block, states); err != nil {
			return nil, err
		}
	}
	return states, e.refreshHistoryCollections(ctx, tx, states)
}

func mediaSnapshot(ctx context.Context, tx pgx.Tx) (string, error) {
	var snapshot string
	err := tx.QueryRow(ctx, `SELECT jsonb_build_object('collections',COALESCE((SELECT jsonb_agg(to_jsonb(c)-'updated_at' ORDER BY policy_id) FROM collections c),'[]'),'assets',COALESCE((SELECT jsonb_agg((to_jsonb(a)-'fetched_at'-'body')||jsonb_build_object('body',body-'fetchedAt') ORDER BY unit) FROM assets a),'[]'))::text`).Scan(&snapshot)
	return snapshot, err
}

type mediaCIPState struct {
	live bool
	tx   string
}

type mediaGenerator struct {
	t        *testing.T
	rng      *rand.Rand
	policies []string
	supply   map[string]int
	cip      map[string]*mediaCIPState
	txs      int
	last     map[string]string // newest minted CIP-25 name per policy
	address  string
	images   int
}

func (g *mediaGenerator) txID() string {
	g.txs++
	return fmt.Sprintf("%064x", 0xabc0000+g.txs)
}

func (g *mediaGenerator) image() string {
	g.images++
	switch g.rng.Intn(6) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("https://example.com/media/m%d", g.images)
	}
	return fmt.Sprintf("https://example.com/i%d", g.images)
}

func (g *mediaGenerator) datum(image string) string {
	doc := map[string]any{"name": "cip68"}
	if image != "" {
		doc["image"] = image
	}
	raw, err := cardano.Encode(doc)
	if err != nil {
		g.t.Fatal(err)
	}
	return hex.EncodeToString(raw)
}

// block builds one random block. Burns only target units with supply, so the
// ledger never sees a burn before a mint.
func (g *mediaGenerator) block(slot int64) Block {
	transactions := []store.Document{}
	if g.rng.Intn(4) == 0 {
		// Burn every CIP-25 asset of one policy, removing all imaged candidates.
		p := g.policies[g.rng.Intn(len(g.policies))]
		for i := 1; i <= 3; i++ {
			name := fmt.Sprintf("0%d", i)
			for ; g.supply[p+name] > 0; g.supply[p+name]-- {
				transactions = append(transactions, metadataTx(p, name, "-1", nil))
			}
		}
	}
	if len(transactions) == 0 && g.rng.Intn(6) == 0 {
		// Burn the newest history row, which can expose an older legacy /media/ row.
		p := g.policies[g.rng.Intn(len(g.policies))]
		if name := g.last[p]; name != "" && g.supply[p+name] > 0 {
			g.supply[p+name]--
			transactions = append(transactions, metadataTx(p, name, "-1", nil))
		}
	}
	if len(transactions) > 0 {
		return Block{Slot: slot, Transactions: transactions}
	}
	for n := 1 + g.rng.Intn(3); n > 0; n-- {
		p := g.policies[g.rng.Intn(len(g.policies))]
		if g.rng.Intn(4) == 0 {
			suffix := fmt.Sprintf("c%d", g.rng.Intn(2))
			ref, user := p+"000643b0"+suffix, p+"000de140"+suffix
			state := g.cip[ref]
			if state == nil {
				state = &mediaCIPState{}
				g.cip[ref] = state
			}
			id := g.txID()
			names := store.Document{ref[56:]: "1", user[56:]: "1"}
			switch {
			case !state.live:
				transactions = append(transactions, historyRawTx(id, []any{}, []any{historyRawOutput(g.address, "2000000", ref, "1", g.datum(g.image()))}, store.Document{p: names}))
				state.live, state.tx = true, id
			case g.rng.Intn(2) == 0:
				transactions = append(transactions, historyRawTx(id, []any{historyBatchInput(state.tx)}, []any{historyRawOutput(g.address, "2000000", ref, "1", g.datum(g.image()))}, nil))
				state.tx = id
			default:
				transactions = append(transactions, historyRawTx(id, []any{historyBatchInput(state.tx)}, []any{}, store.Document{p: store.Document{ref[56:]: "-1", user[56:]: "-1"}}))
				state.live = false
			}
			continue
		}
		name := fmt.Sprintf("0%d", 1+g.rng.Intn(3))
		unit := p + name
		if g.supply[unit] > 0 && g.rng.Intn(2) == 0 {
			g.supply[unit]--
			transactions = append(transactions, metadataTx(p, name, "-1", nil))
			continue
		}
		g.supply[unit]++
		g.last[p] = name
		var metadata store.Document
		if g.rng.Intn(5) != 0 {
			metadata = store.Document{"name": "Series " + name}
			if image := g.image(); image != "" {
				metadata["image"] = image
			}
		}
		transactions = append(transactions, metadataTx(p, name, "1", metadata))
	}
	return Block{Slot: slot, Transactions: transactions}
}

func seedMediaFixture(ctx context.Context, tx pgx.Tx, rng *rand.Rand, policies []string) error {
	for _, p := range policies {
		if err := store.EnsureCollection(ctx, tx, p); err != nil {
			return err
		}
		logo, owner := "", false
		switch rng.Intn(4) {
		case 1:
			logo, owner = "https://example.com/owner", true
		case 2:
			logo = "https://example.com/media/upload"
		}
		if _, err := tx.Exec(ctx, `UPDATE collections SET media_owner_set=$1,logo=$2,banner=$2,body=body||jsonb_build_object('logo',$2::text,'banner',$2::text) WHERE policy_id=$3`, owner, logo, p); err != nil {
			return err
		}
		// An old legacy /media/ row that burns of newer rows can expose.
		if rng.Intn(2) == 0 {
			if _, err := tx.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,complete,created_at_slot,fetched_at,image,body) VALUES('cardano',$1,$2,'ee','1',true,50,1,'https://example.com/media/old','{}')`, p+"ee", p); err != nil {
				return err
			}
		}
		// Legacy provider rows: some collide with later history units, some stay.
		for _, name := range []string{"01", "02", "03", "ff"} {
			if rng.Intn(3) != 0 {
				continue
			}
			var slot any
			if s := []int64{100, 200, 300, -1}[rng.Intn(4)]; s >= 0 {
				slot = s
			}
			image := []string{"", "https://example.com/legacy" + name, "https://example.com/media/legacy" + name}[rng.Intn(3)]
			fetched := []int64{1, 9000000000000000}[rng.Intn(2)]
			if _, err := tx.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,complete,created_at_slot,fetched_at,image,body) VALUES('cardano',$1,$2,$3,'1',true,$4,$5,$6,'{}')`, p+name, p, name, slot, fetched, image); err != nil {
				return err
			}
		}
	}
	return nil
}

func TestHistoryCollectionMediaSkipMatchesPerBlockRandomized(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	skipped, perBlock := 0, 0
	for seed := int64(1); seed <= 120; seed++ {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) {
			policies := []string{strings.Repeat("a", 56), strings.Repeat("c", 56)}
			var baseline string
			for _, batched := range []bool{false, true} {
				// Both modes replay the identical sequence from the same seed.
				rng := rand.New(rand.NewSource(seed))
				g := &mediaGenerator{t: t, rng: rng, policies: policies, supply: map[string]int{}, cip: map[string]*mediaCIPState{}, last: map[string]string{}, address: historyAddress(t, "1")}
				tx, err := e.DB.Pool.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if err = seedMediaFixture(ctx, tx, rng, policies); err != nil {
					tx.Rollback(ctx)
					t.Fatal(err)
				}
				blocks := make([]Block, 0, 8)
				for i, n := 0, 3+rng.Intn(5); i < n; i++ {
					blocks = append(blocks, g.block(int64(100*(i+1))))
				}
				counted := &historyCollectionCountingTx{Tx: tx}
				states, err := runMediaPull(ctx, e, counted, blocks, batched)
				if err != nil {
					tx.Rollback(ctx)
					t.Fatal(err)
				}
				snapshot, err := mediaSnapshot(ctx, tx)
				if err != nil {
					tx.Rollback(ctx)
					t.Fatal(err)
				}
				if batched {
					if snapshot != baseline {
						tx.Rollback(ctx)
						t.Fatalf("batched media state differs from per-block\nper-block %s\nbatched   %s", baseline, snapshot)
					}
					skipped += countMediaQueries(states)
				} else {
					baseline = snapshot
					perBlock += counted.invalidations
				}
				if err = tx.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	if skipped >= perBlock {
		t.Fatalf("media statement was never skipped: batched=%d per-block=%d", skipped, perBlock)
	}
}

func TestHistoryCollectionMediaQueryRunsOncePerAdditivePull(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p, q := strings.Repeat("a", 56), strings.Repeat("c", 56)
	blocks := []Block{}
	for i := 1; i <= 6; i++ {
		name := fmt.Sprintf("%02d", i)
		blocks = append(blocks, Block{Slot: int64(100 * i), Transactions: []store.Document{
			metadataTx(p, name, "1", store.Document{"name": "Series " + name, "image": "https://example.com/p" + name}),
			metadataTx(q, name, "1", store.Document{"name": "Other " + name, "image": "https://example.com/q" + name}),
		}})
	}
	var baseline string
	for _, batched := range []bool{false, true} {
		tx, err := e.DB.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		counted := &historyCollectionCountingTx{Tx: tx}
		states, err := runMediaPull(ctx, e, counted, blocks, batched)
		if err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		snapshot, err := mediaSnapshot(ctx, tx)
		if err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		if batched {
			if snapshot != baseline {
				tx.Rollback(ctx)
				t.Fatalf("batched differs from per-block\n%s\n%s", baseline, snapshot)
			}
			// One evaluation per policy for six additive blocks, plus the end-of-pull catch-up that keeps artwork exact now that aggregation is deferred.
			if states[p].mediaQueries != 2 || states[q].mediaQueries != 2 || countMediaQueries(states) != 4 || counted.invalidations != 4 || states[p].pending {
				tx.Rollback(ctx)
				t.Fatal(states[p], states[q], counted.invalidations)
			}
			var logo string
			var complete bool
			if err = tx.QueryRow(ctx, `SELECT logo,assets_complete FROM collections WHERE policy_id=$1`, p).Scan(&logo, &complete); err != nil || logo != "https://example.com/p06" || complete {
				tx.Rollback(ctx)
				t.Fatal(logo, complete, err)
			}
		} else {
			baseline = snapshot
			if counted.invalidations != 12 {
				tx.Rollback(ctx)
				t.Fatal(counted.invalidations)
			}
		}
		if err = tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHistoryCollectionMediaReevaluatesBeforeBurnBlock(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	blocks := []Block{
		{Slot: 100, Transactions: []store.Document{metadataTx(p, "01", "1", store.Document{"name": "One", "image": "https://example.com/first"})}},
		// Additive: skipped, so the logo is not yet "second" in the database.
		{Slot: 200, Transactions: []store.Document{metadataTx(p, "02", "1", store.Document{"name": "Two", "image": "https://example.com/second"})}},
		// Burning every imaged asset must retain the previous block's artwork,
		// which needs the skipped block evaluated before the burn removes rows.
		{Slot: 300, Transactions: []store.Document{metadataTx(p, "01", "-1", nil), metadataTx(p, "02", "-1", nil)}},
	}
	var baseline string
	for _, batched := range []bool{false, true} {
		tx, err := e.DB.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		states, err := runMediaPull(ctx, e, tx, blocks, batched)
		if err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		snapshot, err := mediaSnapshot(ctx, tx)
		if err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		var logo string
		if err = tx.QueryRow(ctx, `SELECT logo FROM collections WHERE policy_id=$1`, p).Scan(&logo); err != nil || logo != "https://example.com/second" {
			tx.Rollback(ctx)
			t.Fatal(logo, err)
		}
		if batched {
			if snapshot != baseline {
				tx.Rollback(ctx)
				t.Fatalf("batched differs from per-block\n%s\n%s", baseline, snapshot)
			}
			// First block, the flush before the burn block, and the burn block itself.
			if states[p].mediaQueries != 3 || states[p].pending {
				tx.Rollback(ctx)
				t.Fatal(*states[p])
			}
		} else {
			baseline = snapshot
		}
		if err = tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHistoryCollectionMediaBurnExposesLegacyMediaRow(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	blocks := []Block{
		{Slot: 100, Transactions: []store.Document{metadataTx(p, "01", "1", store.Document{"name": "One", "image": "https://example.com/one"})}},
		// Burning the newest row exposes the older legacy /media/ row, which then freezes the artwork.
		{Slot: 200, Transactions: []store.Document{metadataTx(p, "01", "-1", nil)}},
		{Slot: 300, Transactions: []store.Document{metadataTx(p, "02", "1", store.Document{"name": "Two", "image": "https://example.com/two"})}},
	}
	var baseline string
	for _, batched := range []bool{false, true} {
		tx, err := e.DB.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err = store.EnsureCollection(ctx, tx, p); err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,complete,created_at_slot,fetched_at,image,body) VALUES('cardano',$1,$2,'ff','1',true,50,1,'https://example.com/media/legacy','{}')`, p+"ff", p); err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		if _, err = runMediaPull(ctx, e, tx, blocks, batched); err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		snapshot, err := mediaSnapshot(ctx, tx)
		if err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		var logo, banner string
		if err = tx.QueryRow(ctx, `SELECT logo,banner FROM collections WHERE policy_id=$1`, p).Scan(&logo, &banner); err != nil || logo != "https://example.com/media/legacy" || banner != logo {
			tx.Rollback(ctx)
			t.Fatal(logo, banner, err)
		}
		if batched {
			if snapshot != baseline {
				tx.Rollback(ctx)
				t.Fatalf("batched differs from per-block\n%s\n%s", baseline, snapshot)
			}
		} else {
			baseline = snapshot
		}
		if err = tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
}
