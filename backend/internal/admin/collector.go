package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// RunSQLCollector publishes bounded SQL observations independently of visitors.
// The broker owns its separately capped observation pool.
func RunSQLCollector(ctx context.Context, db *store.DB) error {
	if db == nil || db.Pool == nil {
		return fmt.Errorf("collector database is required")
	}
	runSQLObserver(ctx, db)
	return ctx.Err()
}
func aggregateHistory(ctx context.Context, db *store.DB) error {
	return aggregateHistoryTo(ctx, db.Pool)
}
func aggregateHistoryTo(ctx context.Context, sql store.Querier) error {
	rows, err := sql.Query(ctx, `SELECT section,data,sampled_at FROM console_observe.snapshots WHERE status IN ('ok','partial') AND last_success_at IS NOT NULL AND sampled_at>now()-interval '2 minutes' AND sampled_at>=last_success_at AND sampled_at-last_success_at<interval '1 second' AND sampled_at<=now()+interval '1 minute'`)
	if err != nil {
		return err
	}
	type sample struct {
		section string
		raw     []byte
		at      time.Time
	}
	samples := []sample{}
	for rows.Next() {
		s := sample{}
		if err = rows.Scan(&s.section, &s.raw, &s.at); err != nil {
			rows.Close()
			return err
		}
		samples = append(samples, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, sample := range samples {
		var data map[string]any
		if err = json.Unmarshal(sample.raw, &data); err != nil {
			return err
		}
		aggregate := historyAggregate(sample.section, data)
		raw, err := json.Marshal(aggregate)
		if err != nil {
			return err
		}
		_, err = sql.Exec(ctx, `INSERT INTO console_observe.history(section,sampled_at,data) VALUES($1,date_trunc('minute',$3::timestamptz),$2) ON CONFLICT(section,sampled_at) DO UPDATE SET data=EXCLUDED.data`, sample.section, raw, sample.at)
		if err != nil {
			return err
		}
	}
	return nil
}
func historyAggregate(section string, data map[string]any) map[string]any {
	out := map[string]any{}
	array := func(key string) []any { v, _ := data[key].([]any); return v }
	sum := func(rows []any, key string) float64 {
		total := 0.0
		for _, item := range rows {
			m, _ := item.(map[string]any)
			n, _ := m[key].(float64)
			total += n
		}
		return total
	}
	switch section {
	case "pipeline":
		for _, key := range []string{"stableTargetSlot", "stabilitySlots", "chainLagSlots", "historyLagSlots", "historyAcceptedSlot", "historyCoveredSlot"} {
			out[key] = data[key]
		}
		if v := data["tipSlot"]; v != nil && data["tipStatus"] == "ok" {
			out["tipSlot"] = v
		}
		for _, v := range []struct{ source, target string }{{"cursors", "chainSlot"}, {"history", "historySlot"}} {
			rows := array(v.source)
			if len(rows) > 0 {
				if m, ok := rows[0].(map[string]any); ok {
					if v.source == "history" {
						out[v.target] = m["covered_slot"]
					} else {
						out[v.target] = m["slot"]
					}
				}
			}
		}
		for _, key := range []string{"ready", "leased", "delayed", "exhausted", "waitingDatum", "dormant"} {
			out[key] = sum(array("queues"), key)
		}
		out["activeWindows"] = sum(array("windows"), "active")
		out["pendingItems"] = sum(array("windows"), "pending")
		out["unresolvedFailures"] = sum(array("failures"), "unresolved")
		stages := map[string]any{}
		topology, _ := data["topology"].(map[string]any)
		nodes, _ := topology["stages"].([]any)
		allowedStages := map[string]bool{"stage:history": true, "stage:repair": true, "stage:catalog": true, "stage:market": true, "stage:datum": true, "stage:resync": true}
		allowedMetrics := map[string]bool{"acceptedSlot": true, "coveredSlot": true, "height": true, "stableTargetSlot": true, "lagSlots": true, "slot": true, "targetSlot": true, "targetHeight": true, "policies": true, "complete": true, "incomplete": true, "parked": true, "ready": true, "leased": true, "delayed": true, "exhausted": true, "retryable": true, "queueParked": true, "venues": true, "gates": true, "waitingJobs": true, "outage": true, "targets": true, "dormant": true, "acceptedUnavailable": true, "dormantJobs": true}
		for _, item := range nodes {
			node, _ := item.(map[string]any)
			id, _ := node["id"].(string)
			if !allowedStages[id] {
				continue
			}
			metrics, _ := node["metrics"].(map[string]any)
			safe := map[string]any{}
			for key, value := range metrics {
				if allowedMetrics[key] {
					if _, ok := value.(float64); ok || value == nil {
						safe[key] = value
					}
				}
			}
			stages[id] = safe
		}
		out["stages"] = stages
	case "database":
		for _, key := range []string{"logicalBytes", "connections", "transactionsCommitted", "transactionsRolledBack", "blocksRead", "blocksHit", "deadlocks", "temporaryBytes", "statsResetAt", "tuplesReturned", "tuplesFetched", "tuplesInserted", "tuplesUpdated", "tuplesDeleted", "blocksReadMs", "blockWriteMs"} {
			out[key] = data[key]
		}
		durability, _ := data["durability"].(map[string]any)
		wal, _ := durability["wal"].(map[string]any)
		archiver, _ := durability["archiver"].(map[string]any)
		for target, source := range map[string]string{"walRecords": "records", "walBytes": "bytes", "walWrites": "writes", "walSyncs": "syncs", "walStatsResetAt": "statsResetAt"} {
			out[target] = wal[source]
		}
		if at, exists := wal["ioStatsResetAt"]; exists {
			out["walIoStatsResetAt"] = at
		}
		for target, source := range map[string]string{"archivedCount": "archivedCount", "archiveFailedCount": "failedCount", "archiverStatsResetAt": "statsResetAt"} {
			out[target] = archiver[source]
		}
		storage, _ := data["storage"].(map[string]any)
		relations, _ := storage["topRelations"].([]any)
		bounded := []any{}
		for i, item := range relations {
			if i >= 20 {
				break
			}
			relation, _ := item.(map[string]any)
			key, ok := relation["key"].(string)
			if !ok || len(key) > 512 {
				continue
			}
			bytes := relation["bytes"]
			if _, ok := bytes.(float64); !ok && bytes != nil {
				bytes = nil
			}
			bounded = append(bounded, map[string]any{"key": key, "label": key, "kind": relation["kind"], "bytes": bytes})
		}
		out["relations"] = bounded
	case "databaseActivity":
		summary, _ := data["summary"].(map[string]any)
		for _, key := range []string{"connections", "active", "idle", "idleInTransaction", "waiting", "blocked", "maxConnections", "oldestTransactionAgeSeconds"} {
			out[key] = summary[key]
		}
	}
	return out
}
