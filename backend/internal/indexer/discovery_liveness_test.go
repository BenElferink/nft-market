package indexer

import (
	"context"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/testsupport"
	"github.com/jackc/pgx/v5"
)

// The probes before NFT-460, verbatim.
const (
	historyScanDiscoverLiveSQL       = `SELECT EXISTS(SELECT FROM indexer_jobs WHERE queue='chain-indexer-discover' AND payload->>'kind'='chain-discover' AND finished_at IS NULL AND id::text<>$1)`
	historyScanMetadataRepairLiveSQL = `SELECT EXISTS(SELECT FROM chain_metadata_repair WHERE state<>'complete') AND NOT EXISTS(SELECT FROM queue_failures WHERE queue='chain-indexer-discover' AND payload->>'kind'='chain-metadata-repair' AND resolved_at IS NULL),EXISTS(SELECT FROM indexer_jobs WHERE queue='chain-indexer-discover' AND payload->>'kind'='chain-metadata-repair' AND finished_at IS NULL AND id::text<>$1)`
)

func TestDiscoveryLivenessMatchesHistoryScan(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	random := rand.New(rand.NewPCG(460, 3))
	var positive, negative int
	for i := range 300 {
		func() {
			tx, err := e.DB.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			// A failed assertion must release the connection, or cleanup hangs.
			defer tx.Rollback(ctx)
			currents := []string{"", "not-a-uuid", "00000000-0000-0000-0000-000000000000"}
			for range random.IntN(4) {
				name := []string{"chain-indexer-discover", "chain-indexer-discover", "chain-indexer-policy"}[random.IntN(3)]
				payload := []string{`{"kind":"chain-discover"}`, `{"kind":"chain-metadata-repair"}`, `{"kind":"chain-start"}`, `{}`, `{"kind":null}`}[random.IntN(5)]
				var id string
				if err = tx.QueryRow(ctx, `INSERT INTO indexer_jobs(queue,payload,run_at,finished_at,locked_until)
VALUES($1,$2::jsonb,now()+make_interval(secs=>$3),CASE WHEN $4 THEN now() END,CASE WHEN $5 THEN now()+interval '1 minute' END) RETURNING id::text`, name, payload, float64(random.IntN(3)*60), random.IntN(3) == 0, random.IntN(2) == 0).Scan(&id); err != nil {
					t.Fatal(err)
				}
				currents = append(currents, id)
			}
			for _, current := range currents {
				var want, got, wantNeeded, gotNeeded, wantActive, gotActive bool
				if err = tx.QueryRow(ctx, historyScanDiscoverLiveSQL, current).Scan(&want); err != nil {
					t.Fatal(err)
				}
				if err = tx.QueryRow(ctx, discoverLiveSQL, current).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if err = tx.QueryRow(ctx, historyScanMetadataRepairLiveSQL, current).Scan(&wantNeeded, &wantActive); err != nil {
					t.Fatal(err)
				}
				if err = tx.QueryRow(ctx, metadataRepairLiveSQL, current).Scan(&gotNeeded, &gotActive); err != nil {
					t.Fatal(err)
				}
				if got != want || gotNeeded != wantNeeded || gotActive != wantActive {
					t.Fatal("liveness changed", i, current)
				}
				if got {
					positive++
				} else {
					negative++
				}
			}
		}()
	}
	if positive == 0 || negative == 0 {
		t.Fatal("truth table missed a branch", positive, negative)
	}
}

type probeRecordingTx struct {
	pgx.Tx
	statements []string
}

func (tx *probeRecordingTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	tx.statements = append(tx.statements, sql)
	return tx.Tx.QueryRow(ctx, sql, args...)
}

func TestDiscoveryEnqueueUsesBoundedProbes(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	ctx := context.Background()
	recorded := &probeRecordingTx{}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		recorded.Tx = tx
		if err := e.enqueueDiscover(ctx, recorded, "probe-test", ""); err != nil {
			return err
		}
		return e.enqueueMetadataRepair(ctx, recorded, "")
	}); err != nil {
		t.Fatal(err)
	}
	for _, probe := range []string{discoverLiveSQL, metadataRepairLiveSQL} {
		if !slices.Contains(recorded.statements, probe) {
			t.Fatal("enqueue bypassed a bounded probe", probe)
		}
	}
}

func TestDiscoveryLivenessIgnoresFinishedHistory(t *testing.T) {
	for _, statistics := range []string{"fresh", "stale"} {
		t.Run(statistics, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			conn, err := e.DB.Pool.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Release()
			defer conn.Exec(ctx, `RESET random_page_cost`)
			exec := func(sql string) {
				t.Helper()
				if _, err := conn.Exec(ctx, sql); err != nil {
					t.Fatal(err)
				}
			}
			exec(`ALTER TABLE indexer_jobs SET (autovacuum_enabled=false)`)
			if statistics == "stale" {
				// Analyzed while the queue was busy, finished afterwards.
				exec(`INSERT INTO indexer_jobs(queue,payload,run_at) SELECT 'chain-indexer-discover','{"kind":"chain-discover"}',now() FROM generate_series(1,5000)`)
				exec(`ANALYZE indexer_jobs`)
				exec(`UPDATE indexer_jobs SET finished_at=now()`)
			}
			exec(`INSERT INTO indexer_jobs(queue,payload,run_at,finished_at)
SELECT q,jsonb_build_object('kind',k),now(),now() FROM generate_series(1,20000),
(VALUES('chain-indexer-discover','chain-discover'),('chain-indexer-discover','chain-metadata-repair')) v(q,k)`)
			exec(`INSERT INTO indexer_jobs(queue,payload,run_at) VALUES('chain-indexer-discover','{"kind":"chain-start"}',now())`)
			// As in production, the live jobs are almost all in other queues. That
			// makes the planner overestimate the live part of the discovery queue.
			exec(`INSERT INTO indexer_jobs(queue,payload,run_at) SELECT 'market-indexer-item','{"kind":"market-item"}',now() FROM generate_series(1,15000)`)
			if statistics == "fresh" {
				// Without statistics the old probe happens to pick the live index.
				exec(`ANALYZE indexer_jobs`)
			}
			for _, cost := range []string{"1.1", "4"} {
				exec(`SET random_page_cost=` + cost)
				for _, probe := range []struct{ old, new string }{{historyScanDiscoverLiveSQL, discoverLiveSQL}, {historyScanMetadataRepairLiveSQL, metadataRepairLiveSQL}} {
					for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
						// Only fresh statistics make the old probe's scan deterministic.
						if statistics == "fresh" {
							if rows, _ := testsupport.PlanVisits(t, conn.Conn(), "indexer_jobs", mode, probe.old, ""); rows < 10000 {
								t.Fatalf("%s at %s: fixture no longer reproduces the history scan: %v rows", mode, cost, rows)
							}
						}
						if rows, _ := testsupport.PlanVisits(t, conn.Conn(), "indexer_jobs", mode, probe.new, ""); rows >= 20 {
							t.Fatalf("%s at %s: probe read %v jobs", mode, cost, rows)
						}
					}
				}
			}
		})
	}
}
