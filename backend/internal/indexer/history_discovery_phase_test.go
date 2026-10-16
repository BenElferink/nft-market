package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type discoveryPhaseSpan struct {
	start    time.Time
	category string
}
type discoveryPhaseKey struct{}
type discoveryPhaseTrace struct {
	durations map[string]time.Duration
	calls     map[string]int
}

func (t *discoveryPhaseTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	category := "ledger"
	switch {
	case d.SQL == "begin":
		category = "begin"
	case d.SQL == "commit":
		category = "commit"
	case strings.Contains(d.SQL, "pg_advisory_xact_lock"):
		category = "fence"
	case strings.Contains(d.SQL, "chain_history_cursor") || strings.Contains(d.SQL, "block_cursors") || strings.Contains(d.SQL, "pipeline_runs"):
		category = "cursor"
	case strings.Contains(d.SQL, "INSERT INTO indexer_jobs") || strings.Contains(d.SQL, "SELECT EXISTS(SELECT FROM indexer_jobs"):
		category = "successor"
	case strings.Contains(d.SQL, "indexer_jobs"):
		category = "claim"
	}
	return context.WithValue(ctx, discoveryPhaseKey{}, discoveryPhaseSpan{time.Now(), category})
}
func (t *discoveryPhaseTrace) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	s := ctx.Value(discoveryPhaseKey{}).(discoveryPhaseSpan)
	t.durations[s.category] += time.Since(s.start)
	t.calls[s.category]++
}

// The complete real discover/Queue.Commit path is profiled against disposable
// PostgreSQL and a synthetic loopback provider. SQL timings include local round
// trips and row consumption, and the remaining phase includes websocket work,
// decoding and Go work between queries. No production telemetry is installed.
func BenchmarkHistoryDiscoveryPhases(b *testing.B) {
	e := integrationEngine(b)
	ctx := context.Background()
	e.Provider.Config.HistorySource = "ogmios"
	trace := &discoveryPhaseTrace{map[string]time.Duration{}, map[string]int{}}
	cfg := e.DB.Pool.Config()
	cfg.ConnConfig.Tracer = trace
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(pool.Close)
	e.DB = &store.DB{Pool: pool}
	e.Queue.DB = e.DB
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		height := 1
		hash := strings.Repeat("e", 64)
		for {
			_, raw, err := c.Read(r.Context())
			if err != nil {
				return
			}
			var q store.Document
			if json.Unmarshal(raw, &q) != nil {
				return
			}
			var result store.Document
			if q["method"] == "findIntersection" {
				point := mapOf(mapOf(q["params"])["points"].([]any)[0])
				height = int(store.Number(point, "slot")) - 1
				hash = store.String(point, "id")
				result = store.Document{"intersection": point}
			} else {
				height++
				result = batchingBlock(height, 1)
				mapOf(result["block"])["ancestor"] = hash
				hash = store.String(mapOf(result["block"]), "id")
			}
			if c.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": q["id"], "result": result})) != nil {
				return
			}
		}
	}))
	defer server.Close()
	e.Provider.Config.OgmiosURL = server.URL
	totals := map[string]time.Duration{}
	counts := map[string]int{}
	var elapsed time.Duration
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		if _, err = pool.Exec(ctx, `TRUNCATE chain_history_assets,chain_history_transactions,chain_history_outputs,chain_history_datums,assets,collections,chain_history_cursor,block_cursors,pipeline_runs,indexer_jobs CASCADE`); err != nil {
			b.Fatal(err)
		}
		if _, err = pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',1,2,$1,$2,2,0)`, strings.Repeat("e", 64), e.historyWatchHash()); err != nil {
			b.Fatal(err)
		}
		if _, err = queue.Enqueue(ctx, pool, "qa-phase", Work{Kind: "chain-discover"}, "", 0); err != nil {
			b.Fatal(err)
		}
		job, err := e.Queue.Claim(ctx, "qa-phase")
		if err != nil || job == nil {
			b.Fatal(job, err)
		}
		trace.durations = map[string]time.Duration{}
		trace.calls = map[string]int{}
		b.StartTimer()
		start := time.Now()
		err = e.Process(ctx, job)
		elapsed += time.Since(start)
		b.StopTimer()
		if err != nil {
			b.Fatal(err)
		}
		for k, v := range trace.durations {
			totals[k] += v
		}
		for k, v := range trace.calls {
			counts[k] += v
		}
		var height, assets, successors int
		if err = pool.QueryRow(ctx, `SELECT (SELECT height FROM chain_history_cursor),(SELECT count(*) FROM chain_history_assets),(SELECT count(*) FROM indexer_jobs WHERE finished_at IS NULL AND payload->>'kind'='chain-discover')`).Scan(&height, &assets, &successors); err != nil || height != 1+discoveryUnits || assets != discoveryUnits || successors != 1 {
			b.Fatal(height, assets, successors, err)
		}
	}
	var sqlTime time.Duration
	den := float64(b.N)
	for k, v := range totals {
		sqlTime += v
		b.ReportMetric(float64(v)/den/1e6, fmt.Sprintf("%s-ms/op", k))
		b.ReportMetric(float64(counts[k])/den, fmt.Sprintf("%s-SQL/op", k))
	}
	b.ReportMetric(float64(elapsed-sqlTime)/den/1e6, "stream-and-Go-ms/op")
	b.ReportMetric(float64(discoveryUnits), "blocks/op")
}
