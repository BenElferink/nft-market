package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func TestHistoryMetadataRepairReinterpretsExactPositionOnly(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	unit := p + "41"
	persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{metadataTx(p, "41", "1", nil)}})
	old := store.Document{"metadata": store.Document{"type": "old", "removed": "gone"}, "traits": []any{store.Document{"trait_type": "type", "value": "old"}}, "name": "old", "complete": true}
	fresh := store.Document{"metadata": store.Document{"new": "value", "integer": json.Number("9007199254740993")}, "traits": []any{}, "name": "repaired", "complete": false}
	err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := e.mergeHistoryMetadata(ctx, tx, unit, old, 100, 0); err != nil {
			return err
		}
		// Ordinary ingestion is idempotent at the exact old point.
		if err := e.mergeHistoryMetadata(ctx, tx, unit, fresh, 100, 0); err != nil {
			return err
		}
		var d store.Document
		if err := tx.QueryRow(ctx, `SELECT metadata FROM chain_history_assets WHERE unit=$1`, unit).Scan(&d); err != nil {
			return err
		}
		if store.String(mapOf(d["metadata"]), "type") != "old" {
			return errors.New("ordinary replay reinterpreted source")
		}
		if err := e.mergePositionedHistoryMetadata(ctx, tx, unit, fresh, 100, 0, true); err != nil {
			return err
		}
		// Strictly newer fields must survive repair; same-slot ordinal matters too.
		if err := e.mergeHistoryMetadata(ctx, tx, unit, store.Document{"name": "later", "complete": false}, 100, 1); err != nil {
			return err
		}
		if err := e.mergePositionedHistoryMetadata(ctx, tx, unit, old, 100, 0, true); err != nil {
			return err
		}
		// Restore the exact semantic snapshot, including removing stale traits/type.
		if err := e.mergePositionedHistoryMetadata(ctx, tx, unit, fresh, 100, 0, true); err != nil {
			return err
		}
		if err := e.mergeHistoryMetadata(ctx, tx, unit, store.Document{"complete": false}, 101, 0); err != nil {
			return err
		}
		return e.updateRepairedAssets(ctx, tx, []string{unit})
	})
	if err != nil {
		t.Fatal(err)
	}
	var d, positions store.Document
	if err = e.DB.Pool.QueryRow(ctx, `SELECT metadata,metadata_positions FROM chain_history_assets WHERE unit=$1`, unit).Scan(store.ScanDocument(&d), &positions); err != nil {
		t.Fatal(err)
	}
	semantic := mapOf(d["metadata"])
	if len(semantic) != 2 || semantic["new"] != "value" || fmt.Sprint(semantic["integer"]) != "9007199254740993" || len(d["traits"].([]any)) != 0 || d["name"] != "later" || d["complete"] != false || store.Number(mapOf(positions["name"]), "ordinal") != 1 {
		t.Fatal(d, positions)
	}
	a, err := e.DB.Asset(ctx, unit)
	if err != nil || a["quantity"] != "1" || a["name"] != "later" || a["complete"] != false || mapOf(a["metadata"])["new"] != "value" || fmt.Sprint(mapOf(a["metadata"])["integer"]) != "9007199254740993" || len(a["traits"].([]any)) != 0 {
		t.Fatal(a, err)
	}
	var title string
	if err = e.DB.Pool.QueryRow(ctx, `SELECT title FROM collections WHERE policy_id=$1`, p).Scan(&title); err != nil || title != "later" {
		t.Fatal("collection was not refreshed", title, err)
	}
}

type metadataDeadlineStream struct {
	responses []store.Document
	deadline  time.Time
	err       error
	calls     int
}

func (s *metadataDeadlineStream) AdmissionDeadline() time.Time { return s.deadline }
func (s *metadataDeadlineStream) CallSized(ctx context.Context, _ string, _ any) (store.Document, int, error) {
	s.calls++
	if len(s.responses) > 0 {
		r := s.responses[0]
		s.responses = s.responses[1:]
		return r, 100, nil
	}
	if s.err != nil {
		return nil, 0, s.err
	}
	<-ctx.Done()
	return nil, 0, fmt.Errorf("bounded read: %w", ctx.Err())
}
func TestHistoryMetadataRepairDeliberateDeadlinePreservesOnlyValidatedPrefix(t *testing.T) {
	first := batchingBlock(0, 1)
	target := &metadataRepair{TargetHeight: 1, TargetSlot: 200, TargetHash: fmt.Sprintf("%064x", 2)}
	// batchingBlock fixture has slots 1 and 2; make the fixed target explicit.
	firstBlock := mapOf(first["block"])
	firstBlock["slot"] = 100
	firstBlock["id"] = fmt.Sprintf("%064x", 1)
	for _, mode := range []string{"yield", "empty", "caller-cancel", "io", "lease-lost", "rollback", "wrong-target"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := &metadataDeadlineStream{deadline: time.Now().Add(530 * time.Millisecond), responses: []store.Document{first}}
			switch mode {
			case "empty":
				s.responses = nil
			case "caller-cancel":
				cancel()
			case "io":
				s.err = errors.New("injected transport")
			case "lease-lost":
				s.err = provider.ErrAdmissionLeaseLost
			case "rollback":
				s.responses = append(s.responses, store.Document{"direction": "backward", "point": "origin"})
			case "wrong-target":
				s.responses = append(s.responses, store.Document{"direction": "forward", "block": store.Document{"height": 1, "slot": 200, "id": strings.Repeat("f", 64), "ancestor": fmt.Sprintf("%064x", 1), "transactions": []any{}}})
			}
			blocks, reached, err := pullMetadataRepair(ctx, s, -1, 0, "", target)
			if mode != "yield" {
				if err == nil || len(blocks) != 0 {
					t.Fatal("failed pull retained prefix", blocks, reached, err)
				}
				return
			}
			if err != nil || reached || len(blocks) != 1 || blocks[0].Height != 0 || blocks[0].Hash != fmt.Sprintf("%064x", 1) {
				t.Fatal(blocks, reached, err)
			}
			next := &metadataDeadlineStream{responses: []store.Document{{"direction": "forward", "block": store.Document{"height": 1, "slot": 200, "id": target.TargetHash, "ancestor": blocks[0].Hash, "transactions": []any{}}}}}
			resumed, done, err := pullMetadataRepair(ctx, next, blocks[0].Height, blocks[0].Slot, blocks[0].Hash, target)
			if err != nil || !done || len(resumed) != 1 || resumed[0].Hash != target.TargetHash {
				t.Fatal(resumed, done, err)
			}
		})
	}
}

func TestHistoryMetadataRepairPreemptsForwardDiscovery(t *testing.T) {
	for _, state := range []string{"scanning", "projecting"} {
		t.Run(state, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			e.Provider.Config.HistorySource = "ogmios"
			seedHistoryCursor(t, e, 5000)
			seedMetadataRepair(t, e, 1, 5000, strings.Repeat("e", 64))
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_metadata_repair SET state=$1`, state); err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int64
			e.Provider.HTTP.Transport = mockUpstreams(func(*http.Request) (*http.Response, error) {
				calls.Add(1)
				return nil, errors.New("unexpected provider call")
			})
			e.Queue.SourceLeaseRequired = true
			_, err := queue.Enqueue(ctx, e.DB.Pool, "chain-indexer-discover", Work{Kind: "chain-discover"}, "retained-forward", 0)
			if err != nil {
				t.Fatal(err)
			}
			j, err := e.Queue.Claim(ctx, "chain-indexer-discover")
			if err != nil || j == nil {
				t.Fatal(j, err)
			}
			// A missing source lease cannot finish the old receipt or create new work.
			if err = e.Process(ctx, j); !errors.Is(err, store.ErrWorkerLeaseLost) {
				t.Fatal(err)
			}
			lease, err := e.DB.AcquireWorkerLease(ctx, "chain-source:mainnet", "repair-priority-test", time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Release(ctx)
			before := metadataProtectedSnapshot(t, e)
			if err = e.Process(store.WithWorkerLease(ctx, lease), j); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 0 || metadataProtectedSnapshot(t, e) != before {
				t.Fatal("forward discovery changed protected state", calls.Load())
			}
			if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.enqueueDiscover(ctx, tx, "new-forward", "") }); err != nil {
				t.Fatal(err)
			}
			var repairs, forward int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE payload->>'kind'='chain-metadata-repair'),count(*) FILTER(WHERE payload->>'kind'='chain-discover') FROM indexer_jobs WHERE queue='chain-indexer-discover' AND finished_at IS NULL`).Scan(&repairs, &forward); err != nil || repairs != 1 || forward != 0 {
				t.Fatal(repairs, forward, err)
			}
			if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_metadata_repair SET state='complete'`); err != nil {
				t.Fatal(err)
			}
			if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.enqueueDiscover(ctx, tx, "after-complete", "") }); err != nil {
				t.Fatal(err)
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE payload->>'kind'='chain-discover' AND finished_at IS NULL`).Scan(&forward); err != nil || forward != 1 {
				t.Fatal("complete repair blocked normal scheduling", forward, err)
			}
		})
	}
}

func TestHistoryMetadataRepairArmingDuringPullDiscardsForwardBuffer(t *testing.T) {
	e := integrationEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	e.Provider.Config.HistorySource = "ogmios"
	seedHistoryCursor(t, e, 5000)
	before := metadataProtectedSnapshot(t, e)
	f := newHistoryCapacityFixture(t, e, ctx, func(context.Context) store.Document {
		seedMetadataRepair(t, e, 1, 5000, strings.Repeat("e", 64))
		block := batchingBlock(2, discoveryUnits)
		mapOf(block["block"])["slot"] = 6000
		mapOf(block["block"])["ancestor"] = strings.Repeat("e", 64)
		return block
	})
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"})); err != nil {
		t.Fatal(err)
	}
	if f.accepted.Load() != 1 || metadataProtectedSnapshot(t, e) != before {
		t.Fatal("armed repair allowed buffered forward write")
	}
	var repairs int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE queue='chain-indexer-discover' AND payload->>'kind'='chain-metadata-repair' AND finished_at IS NULL`).Scan(&repairs); err != nil || repairs != 1 {
		t.Fatal(repairs, err)
	}
}

func TestHistoryMintMetadataPreservesInvalidSemanticVerdict(t *testing.T) {
	p := strings.Repeat("a", 56)
	got := historyMintMetadata(historyTransaction{Metadata: store.Document{"721": store.Document{p: store.Document{"A": store.Document{"name": "visible", "custom": strings.Repeat("x", 100001)}}}}}, p+"41")
	if got["complete"] != false || got["metadata"] != nil {
		t.Fatal("invalid semantics became complete", got)
	}
}
