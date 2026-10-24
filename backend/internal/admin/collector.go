package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// RunCollector samples bounded read-only sources. It does not open API, auth,
// signing, provider fallback, migration, or business-write capabilities.
func RunCollector(ctx context.Context, db *store.DB) error {
	return runCollector(ctx, db, false)
}

// RunSQLCollector runs beside the continuous worker using its separately capped
// collector-role pool. It never polls request services or a cloud/Kubernetes API.
func RunSQLCollector(ctx context.Context, db *store.DB) error {
	return runCollector(ctx, db, true)
}

func runCollector(ctx context.Context, db *store.DB, sqlOnly bool) error {
	if db == nil || db.Pool == nil {
		return fmt.Errorf("collector database is required")
	}
	var lock sync.Mutex
	var targets []exporterTarget
	var targetsAt time.Time
	var kube *kubeClient
	if !sqlOnly {
		kube, _ = newKubeClient()
	}
	var workers sync.WaitGroup
	repeat := func(interval time.Duration, fn func(context.Context)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				if ctx.Err() != nil {
					return
				}
				c, cancel := context.WithTimeout(ctx, 12*time.Second)
				fn(c)
				cancel()
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
	sections := []string{"pipeline", "kubernetes", "database", "databaseActivity", "exporter", "backups"}
	if sqlOnly {
		sections = []string{"pipeline", "database", "databaseActivity"}
	}
	for _, section := range sections {
		section := section
		repeat(time.Duration(sectionIntervals[section])*time.Second, func(sampleCtx context.Context) {
			var data any
			status, reason, source := "ok", "", section
			switch section {
			case "pipeline":
				value, s, r, e := collectPipeline(sampleCtx, db)
				status, reason = s, r
				source = "postgresql"
				if e == nil {
					data = value
				}
			case "database":
				value, e := collectDatabase(sampleCtx, db)
				if capabilities, ok := value["capabilities"].(map[string]any); ok && capabilities["status"] != "ok" {
					status, reason = "partial", "Some database diagnostics are unavailable"
					if capabilities["status"] == "unsupported" {
						reason = "Privileged database diagnostics are not configured"
					}
				}
				source = "postgresql"
				if e != nil {
					status, reason = "unavailable", "Database statistics could not be observed"
				} else {
					data = value
				}
			case "databaseActivity":
				value, e := collectDatabaseActivity(sampleCtx, db)
				if capability, ok := value["capability"].(map[string]any); ok && capability["status"] != "available" {
					status, reason = "partial", "Database activity tracking is incomplete"
				}
				source = "postgresql-activity"
				if e != nil {
					status, reason = "unavailable", "Database activity could not be observed"
				} else {
					data = value
				}
			case "kubernetes":
				source = "kubernetes"
				if kube == nil {
					status, reason = "unavailable", "Kubernetes in-cluster credentials are unavailable"
				} else {
					value, t, s, r, e := collectKubernetes(sampleCtx, kube)
					status, reason = s, r
					lock.Lock()
					if e == nil {
						data = value
						targets = t
						targetsAt = time.Now()
					} else {
						targets = nil
						targetsAt = time.Time{}
					}
					lock.Unlock()
				}
			case "exporter":
				source = "cnpg-exporter"
				lock.Lock()
				observedTargets := append([]exporterTarget{}, targets...)
				observedAt := targetsAt
				lock.Unlock()
				if time.Since(observedAt) > 90*time.Second {
					status, reason = "unavailable", "CNPG pod discovery is stale"
				} else {
					value, s, r, e := collectExporters(sampleCtx, observedTargets)
					status, reason = s, r
					if e == nil {
						data = value
					}
				}
			case "backups":
				source = "kubernetes-cnpg"
				if kube == nil {
					status, reason = "unavailable", "Kubernetes in-cluster credentials are unavailable"
				} else {
					value, e := collectBackups(sampleCtx, kube)
					if e != nil {
						status, reason = "unavailable", "CNPG backups could not be observed"
					} else {
						data = value
					}
				}
			}
			// Reserve a separate short deadline for persistence even if a source times out.
			writeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if err := saveObservation(writeCtx, db, section, source, status, reason, data); err != nil {
				slog.Warn("console collector observation write failed", "section", section)
			}
		})
	}
	repeat(time.Minute, func(c context.Context) {
		if err := aggregateHistory(c, db); err != nil {
			slog.Warn("console collector history write failed")
		}
	})
	repeat(time.Hour, func(c context.Context) {
		if _, err := db.Pool.Exec(c, `DELETE FROM console_observe.history WHERE sampled_at<now()-interval '7 days' OR sampled_at>now()+interval '5 minutes';DELETE FROM console_observe.history h USING(SELECT section,sampled_at,row_number()OVER(PARTITION BY section ORDER BY sampled_at DESC) AS position FROM console_observe.history)bounded WHERE h.section=bounded.section AND h.sampled_at=bounded.sampled_at AND bounded.position>10080`); err != nil {
			slog.Warn("console collector history cleanup failed")
		}
	})
	<-ctx.Done()
	workers.Wait()
	return ctx.Err()
}
func aggregateHistory(ctx context.Context, db *store.DB) error {
	rows, err := db.Pool.Query(ctx, `SELECT section,data,sampled_at FROM console_observe.snapshots WHERE status IN ('ok','partial') AND last_success_at IS NOT NULL AND sampled_at>now()-interval '2 minutes' AND sampled_at>=last_success_at AND sampled_at-last_success_at<interval '1 second' AND sampled_at<=now()+interval '1 minute'`)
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
		_, err = db.Pool.Exec(ctx, `INSERT INTO console_observe.history(section,sampled_at,data) VALUES($1,date_trunc('minute',$3::timestamptz),$2) ON CONFLICT(section,sampled_at) DO UPDATE SET data=EXCLUDED.data`, sample.section, raw, sample.at)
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
		if v := data["tipSlot"]; v != nil {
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
	case "kubernetes":
		out["pods"] = len(array("pods"))
		ready := 0
		restarts := 0.0
		cpus, mems := []*float64{}, []*float64{}
		activePods := 0
		for _, item := range array("pods") {
			p, _ := item.(map[string]any)
			if p["ready"] == true {
				ready++
			}
			n, _ := p["restarts"].(float64)
			restarts += n
			// Terminal pods remain inventory evidence, but no longer consume
			// application resources or require a current metrics sample.
			if p["phase"] == "Succeeded" || p["phase"] == "Failed" {
				continue
			}
			activePods++
			containers, _ := p["containers"].([]any)
			if len(containers) == 0 {
				cpus = append(cpus, nil)
				mems = append(mems, nil)
			}
			for _, item := range containers {
				c, _ := item.(map[string]any)
				cpu, cpuOK := c["cpuCores"].(float64)
				mem, memOK := c["memoryBytes"].(float64)
				if cpuOK {
					cpus = append(cpus, &cpu)
				} else {
					cpus = append(cpus, nil)
				}
				if memOK {
					mems = append(mems, &mem)
				} else {
					mems = append(mems, nil)
				}
			}
		}
		// A known empty active pod set has zero usage. Missing inventory or
		// an active pod without container measurements must remain unknown.
		if _, knownPods := data["pods"].([]any); knownPods && activePods == 0 {
			zero := 0.0
			cpus = append(cpus, &zero)
			mems = append(mems, &zero)
		}
		out["readyPods"] = ready
		out["restarts"] = restarts
		out["cpuCores"] = sumPointers(cpus)
		out["memoryBytes"] = sumPointers(mems)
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
	case "exporter":
		out["targets"] = data["targets"]
		out["successfulTargets"] = data["successfulTargets"]
	case "backups":
		out["total"] = len(array("items"))
		completed, failed, running := 0, 0, 0
		for _, item := range array("items") {
			b, _ := item.(map[string]any)
			if b["kind"] != "Backup" {
				continue
			}
			switch b["phase"] {
			case "completed":
				completed++
			case "failed":
				failed++
			default:
				running++
			}
		}
		out["completed"], out["failed"], out["running"] = completed, failed, running
	}
	return out
}
