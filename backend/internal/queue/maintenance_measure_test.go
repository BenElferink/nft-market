package queue

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// This opt-in measurement uses the same guarded, exclusive disposable database
// helper as queue integration tests. It never starts an indexer/provider, claims
// production work, sleeps through a real cadence or infers billed savings.
type maintenanceMeasureKey struct{}
type maintenanceStatement struct {
	kind string
	at   time.Time
}
type maintenanceMeasureTrace struct {
	mu       sync.Mutex
	counts   map[string]int
	affected map[string]int64
	elapsed  time.Duration
}

func maintenanceStatementKind(sql string) string {
	switch {
	case strings.HasPrefix(sql, "WITH expired AS("):
		return "recovery-final-claims"
	case strings.HasPrefix(sql, "SELECT f.job_id::text"):
		return "recovery-retries"
	case strings.Contains(sql, "UPDATE queue_failures f SET payload="):
		return "retention-failures"
	case strings.Contains(sql, "UPDATE indexer_jobs j SET payload="):
		return "retention-jobs"
	case strings.Contains(sql, "UPDATE work_windows w SET body="):
		return "retention-windows"
	case strings.HasPrefix(sql, "SET LOCAL statement_timeout="):
		return "statement-timeout"
	case sql == "begin" || sql == "commit" || sql == "rollback":
		return "transaction-control"
	default:
		return "other"
	}
}
func (m *maintenanceMeasureTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if ctx.Value(maintenanceMeasureKey{}) != true {
		return ctx
	}
	return context.WithValue(ctx, maintenanceStatement{}, maintenanceStatement{kind: maintenanceStatementKind(data.SQL), at: time.Now()})
}
func (m *maintenanceMeasureTrace) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	s, ok := ctx.Value(maintenanceStatement{}).(maintenanceStatement)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.counts[s.kind]++
	m.affected[s.kind] += data.CommandTag.RowsAffected()
	m.elapsed += time.Since(s.at)
}

type maintenanceMeasureCounts struct {
	Jobs, Failures, Windows, Receipts int
	IdentityFingerprints              [4]string
}

func maintenanceCounts(t *testing.T, ctx context.Context, db *store.DB) maintenanceMeasureCounts {
	t.Helper()
	var c maintenanceMeasureCounts
	var identities [4]string
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM indexer_jobs),(SELECT count(*) FROM queue_failures),(SELECT count(*) FROM work_windows),(SELECT count(*) FROM window_completions),
  COALESCE((SELECT string_agg(id::text,',' ORDER BY id) FROM indexer_jobs),''),
  COALESCE((SELECT string_agg(job_id::text,',' ORDER BY job_id) FROM queue_failures),''),
  COALESCE((SELECT jsonb_agg(id ORDER BY id)::text FROM work_windows),''),
  COALESCE((SELECT jsonb_agg(jsonb_build_array(window_id,item_key) ORDER BY window_id,item_key)::text FROM window_completions),'')`).Scan(&c.Jobs, &c.Failures, &c.Windows, &c.Receipts, &identities[0], &identities[1], &identities[2], &identities[3]); err != nil {
		t.Fatal(err)
	}
	for i, identity := range identities {
		c.IdentityFingerprints[i] = fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
	}
	return c
}
func seedMaintenanceMeasure(t *testing.T, ctx context.Context, db *store.DB, fixture string) {
	t.Helper()
	if _, err := db.Pool.Exec(ctx, `DELETE FROM queue_failures;DELETE FROM window_completions;DELETE FROM indexer_jobs;DELETE FROM work_windows`); err != nil {
		t.Fatal(err)
	}
	var sql string
	switch fixture {
	case "empty":
		return
	case "already-pruned-20000":
		sql = `INSERT INTO indexer_jobs(queue,payload,finished_at,detail_pruned_at) SELECT 'market-indexer-item','{"kind":"scan-output"}',now()-interval '15 days',now() FROM generate_series(1,20000)`
	case "protected-signed-2000":
		sql = `INSERT INTO indexer_jobs(queue,payload,finished_at) SELECT 'market-indexer-item','{"kind":"sync-market-policy","metadata":{"fixture":true}}',now()-interval '15 days' FROM generate_series(1,2000)`
	case "eligible-backlog":
		sql = `INSERT INTO indexer_jobs(queue,payload,finished_at) SELECT 'market-indexer-item','{"kind":"scan-output","match":{"fixture":true},"metadata":{"fixture":true}}',now()-interval '15 days' FROM generate_series(1,1200);
  INSERT INTO queue_failures(job_id,queue,payload,resolved_at) SELECT id,queue,payload,now()-interval '15 days' FROM indexer_jobs;
  INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body,completed_at) SELECT 'measurement-window-'||n,'market','fixture',1,2,0,'{"diagnostics":{"fixture":true}}',now()-interval '15 days' FROM generate_series(1,24)n;
  INSERT INTO window_completions(window_id,item_key) SELECT id,'durable-receipt' FROM work_windows`
	default:
		t.Fatal("unsupported fixture")
	}
	if _, err := db.Pool.Exec(ctx, sql); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `ANALYZE indexer_jobs;ANALYZE queue_failures;ANALYZE work_windows`); err != nil {
		t.Fatal(err)
	}
}
func TestQueueMaintenanceMeasurement(t *testing.T) {
	if os.Getenv("QUEUE_MAINTENANCE_MEASURE") != "1" {
		t.Skip("explicit bounded maintenance measurement not requested")
	}
	owner := integrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	trace := &maintenanceMeasureTrace{}
	cfg.MaxConns = 16
	cfg.MinConns = 0
	cfg.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := &store.DB{Pool: pool}
	q := Queue{DB: db}
	// Establish only local fixture connections before timing, with no provider work.
	connections := []*pgxpool.Conn{}
	defer func() {
		for _, conn := range connections {
			conn.Release()
		}
	}()
	for i := 0; i < 16; i++ {
		conn, e := pool.Acquire(ctx)
		if e != nil {
			t.Fatal(e)
		}
		connections = append(connections, conn)
	}
	for _, conn := range connections {
		conn.Release()
	}
	connections = nil
	for _, fixture := range []string{"empty", "already-pruned-20000", "protected-signed-2000", "eligible-backlog"} {
		for _, participants := range []int{1, 4, 16} {
			t.Run(fmt.Sprintf("%s/%d", fixture, participants), func(t *testing.T) {
				seedMaintenanceMeasure(t, ctx, owner, fixture)
				before := maintenanceCounts(t, ctx, owner)
				rounds := 5
				if fixture == "eligible-backlog" {
					rounds = 1
				}
				trace.mu.Lock()
				trace.counts = map[string]int{}
				trace.affected = map[string]int64{}
				trace.elapsed = 0
				trace.mu.Unlock()
				batchMS := []float64{}
				for round := 0; round < rounds; round++ {
					var wg sync.WaitGroup
					start := make(chan struct{})
					errors := make(chan error, participants)
					at := time.Now()
					for i := 0; i < participants; i++ {
						wg.Add(1)
						go func() {
							defer wg.Done()
							<-start
							work := context.WithValue(ctx, maintenanceMeasureKey{}, true)
							if err := q.Recover(work, "market-indexer-item"); err != nil {
								errors <- err
								return
							}
							if err := q.PruneHistory(work, "market-indexer-item"); err != nil {
								errors <- err
							}
						}()
					}
					close(start)
					wg.Wait()
					close(errors)
					batchMS = append(batchMS, float64(time.Since(at))/float64(time.Millisecond))
					for err := range errors {
						t.Fatal(err)
					}
				}
				after := maintenanceCounts(t, ctx, owner)
				if before != after {
					t.Fatalf("maintenance removed durable identities/receipts: before=%+v after=%+v", before, after)
				}
				passes := participants * rounds
				for _, kind := range []string{"recovery-final-claims", "recovery-retries", "retention-failures", "retention-jobs", "retention-windows", "statement-timeout"} {
					if trace.counts[kind] != passes {
						t.Fatalf("unexpected %s statement count %d, expected %d", kind, trace.counts[kind], passes)
					}
				}
				if trace.counts["other"] != 0 {
					t.Fatal("unclassified maintenance statement", trace.counts)
				}
				if fixture != "eligible-backlog" && (trace.affected["retention-jobs"] != 0 || trace.affected["retention-failures"] != 0 || trace.affected["retention-windows"] != 0) {
					t.Fatal("supposed no-op fixture changed protected/already-pruned history", trace.affected)
				}
				if fixture == "eligible-backlog" && participants == 1 && (trace.affected["retention-jobs"] != 500 || trace.affected["retention-failures"] != 500 || trace.affected["retention-windows"] != 8) {
					t.Fatal("one pass violated unchanged 500/500/8 bounds", trace.affected)
				}
				sorted := append([]float64{}, batchMS...)
				sort.Float64s(sorted)
				result := map[string]any{"fixture": fixture, "concurrentSameQueueParticipants": participants, "compressedCadenceRounds": rounds, "maintenancePasses": passes, "statementsByKind": trace.counts, "rowsAffectedByKind": trace.affected, "batchWallMilliseconds": batchMS, "medianBatchWallMilliseconds": sorted[len(sorted)/2], "summedClientStatementMilliseconds": float64(trace.elapsed) / float64(time.Millisecond), "durableBefore": before, "durableAfter": after, "scope": "dedicated disposable loopback SQL; timing is client latency, not CPU, native capacity, billed cost or live savings"}
				raw, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("QUEUE_MAINTENANCE_MEASUREMENT %s", raw)
			})
		}
	}

	t.Run("interrupted-recovery", func(t *testing.T) {
		seedMaintenanceMeasure(t, ctx, owner, "empty")
		var id string
		if err := owner.Pool.QueryRow(ctx, `INSERT INTO indexer_jobs(queue,payload,attempts,max_attempts,locked_until) VALUES('market-indexer-item','{"kind":"scan-output","fixture":"interruption"}',6,6,now()-interval '1 second') RETURNING id::text`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		blocker, err := owner.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer blocker.Rollback(context.Background())
		if _, err = blocker.Exec(ctx, `SELECT id FROM indexer_jobs WHERE id=$1::uuid FOR UPDATE`, id); err != nil {
			t.Fatal(err)
		}
		interrupted, stop := context.WithTimeout(ctx, 75*time.Millisecond)
		err = q.Recover(interrupted, "market-indexer-item")
		stop()
		if err == nil {
			t.Fatal("blocked recovery ignored interruption")
		}
		if err = blocker.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		var finished bool
		var failures int
		if err = owner.Pool.QueryRow(ctx, `SELECT finished_at IS NOT NULL,(SELECT count(*) FROM queue_failures WHERE job_id=$1::uuid) FROM indexer_jobs WHERE id=$1::uuid`, id).Scan(&finished, &failures); err != nil || finished || failures != 0 {
			t.Fatalf("interruption partially committed recovery: %v/%d/%v", finished, failures, err)
		}
		if err = q.Recover(ctx, "market-indexer-item"); err != nil {
			t.Fatal(err)
		}
		if err = owner.Pool.QueryRow(ctx, `SELECT finished_at IS NOT NULL,(SELECT count(*) FROM queue_failures WHERE job_id=$1::uuid AND resolved_at IS NULL) FROM indexer_jobs WHERE id=$1::uuid`, id).Scan(&finished, &failures); err != nil || !finished || failures != 1 {
			t.Fatalf("recovery did not resume durably: %v/%d/%v", finished, failures, err)
		}
		t.Log("QUEUE_MAINTENANCE_INTERRUPTION canceled row-blocked recovery rolled back; subsequent recovery preserved the job and created exactly one unresolved failure")
	})
}
