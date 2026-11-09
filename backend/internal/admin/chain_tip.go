package admin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

const pipelineTipFreshness = 2 * time.Minute

type pipelineTip struct {
	Slot       *int64    `json:"slot"`
	BlockHash  string    `json:"blockHash"`
	ObservedAt time.Time `json:"observedAt"`
}

// Only the broker collector reads the process table. The web role continues to
// read safe stored pipeline snapshots, with no new grants or provider requests.
func collectPipelineTip(ctx context.Context, db *store.DB, data map[string]any) {
	derivePipelineProgress(data, nil)
	data["tipSlot"], data["tipObservedAt"], data["tipBlockHash"] = nil, nil, nil
	data["tipSource"] = "worker-node-confirmation"
	data["tipStatus"] = "unavailable"
	data["tipReason"] = "No authenticated node head has been published by the current source worker."
	data["tipUnavailableAt"] = time.Now().UTC().Format(time.RFC3339Nano)
	network := strings.TrimSpace(os.Getenv("NETWORK"))
	if network == "" {
		network = "mainnet"
	}
	if network != "mainnet" && network != "preprod" && network != "preview" {
		data["tipReason"] = "The collector network is invalid."
		return
	}
	var heartbeat time.Time
	var raw, version json.RawMessage
	err := readOnly(ctx, db, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT p.observed_at,p.metrics->'chainTip',p.metrics->'schemaVersion'
 FROM operations.worker_processes p JOIN operations.worker_leases l
 ON l.name='chain-source:'||p.network AND l.owner=p.process_id AND l.lease_until>clock_timestamp()
 WHERE p.network=$1 ORDER BY p.observed_at DESC LIMIT 1`, network).Scan(&heartbeat, &raw, &version)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		data["tipReason"] = "The source worker's stored node-head observation is unavailable."
		return
	}
	var tip pipelineTip
	if string(version) != "1" || json.Unmarshal(raw, &tip) != nil || tip.Slot == nil || *tip.Slot < 0 || *tip.Slot > 9007199254740991 || !pipelineHash.MatchString(tip.BlockHash) || tip.ObservedAt.IsZero() || tip.ObservedAt.After(heartbeat.Add(time.Second)) {
		data["tipReason"] = "The source worker has no valid authenticated node-head observation."
		return
	}
	data["tipSlot"], data["tipBlockHash"] = *tip.Slot, tip.BlockHash
	data["tipStatus"] = "ok"
	data["tipObservedAt"] = tip.ObservedAt.UTC().Format(time.RFC3339Nano)
	refreshPipelineTip(data, time.Now().UTC())
	if runtimeStale(heartbeat, 45*time.Second) && data["tipStatus"] == "ok" {
		data["tipStatus"] = "stale"
		data["tipReason"] = "The source worker has not published a fresh process observation."
		derivePipelineProgress(data, nil)
	}
}

// Recheck the original node observation on every API read. A new collector
// sample or browser refresh cannot make an old head current again.
func refreshPipelineTip(data map[string]any, now time.Time) {
	derivePipelineProgress(data, nil)
	if data["tipStatus"] != "ok" {
		return
	}
	var tip int64
	validSlot := false
	switch n := data["tipSlot"].(type) {
	case int64:
		tip, validSlot = n, n >= 0 && n <= 9007199254740991
	case float64:
		tip, validSlot = int64(n), n >= 0 && n <= 9007199254740991 && n == float64(int64(n))
	}
	at, _ := data["tipObservedAt"].(string)
	hash, _ := data["tipBlockHash"].(string)
	observed, err := time.Parse(time.RFC3339Nano, at)
	if !validSlot || err != nil || !pipelineHash.MatchString(hash) || data["tipSource"] != "worker-node-confirmation" {
		data["tipStatus"], data["tipReason"] = "unavailable", "The stored node-head observation is missing or invalid."
		return
	}
	if observed.After(now.Add(5 * time.Second)) {
		data["tipStatus"], data["tipReason"] = "unavailable", "The node-head observation timestamp is in the future."
		return
	}
	if now.Sub(observed) > pipelineTipFreshness {
		data["tipStatus"], data["tipReason"] = "stale", "The last authenticated node head is older than two minutes."
		return
	}
	data["tipReason"] = "Node head verified during indexing."
	data["tipUnavailableAt"] = nil
	derivePipelineProgress(data, &tip)
}

func refreshPipelineObservation(o *Observation) error {
	if string(o.Data) == "null" {
		return nil
	}
	var data map[string]any
	if err := json.Unmarshal(o.Data, &data); err != nil {
		return err
	}
	if data == nil {
		return nil
	}
	if (o.Status == "stale" || o.Status == "unavailable") && data["tipStatus"] == "ok" {
		data["tipStatus"], data["tipReason"] = "stale", "The collector sample is historical; current source ownership is unverified."
	}
	refreshPipelineTip(data, time.Now().UTC())
	if data["tipStatus"] != "ok" && o.Status == "ok" {
		o.Status = "partial"
		o.Reason = "Stored indexing evidence is available; a fresh node head is unavailable."
	}
	if topology, ok := data["topology"].(map[string]any); ok {
		stages, _ := topology["stages"].([]any)
		for _, value := range stages {
			node, _ := value.(map[string]any)
			if node["id"] != "stage:history" {
				continue
			}
			metrics, _ := node["metrics"].(map[string]any)
			if metrics != nil {
				metrics["stableTargetSlot"] = data["stableTargetSlot"]
				metrics["lagSlots"] = data["historyLagSlots"]
			}
			details, _ := node["details"].(map[string]any)
			if details != nil {
				details["tipStatus"] = data["tipStatus"]
				details["tipReason"] = data["tipReason"]
				details["tipObservedAt"] = data["tipObservedAt"]
			}
		}
	}
	raw, err := json.Marshal(data)
	if err == nil {
		o.Data = raw
	}
	return err
}

func enrichHistoryProgress(ctx context.Context, db *store.DB, nodes []PipelineNode) error {
	needed := false
	for _, node := range nodes {
		if node.Kind == "history" {
			needed = true
		}
	}
	if !needed {
		return nil
	}
	o, err := ReadObservation(ctx, db, "pipeline")
	if err != nil {
		return err
	}
	var data map[string]any
	if err = json.Unmarshal(o.Data, &data); err != nil {
		return err
	}
	for i := range nodes {
		node := &nodes[i]
		if node.Kind != "history" {
			continue
		}
		node.Details["tipStatus"] = data["tipStatus"]
		node.Details["tipReason"] = data["tipReason"]
		node.Details["tipObservedAt"] = data["tipObservedAt"]
		node.Metrics["stableTargetSlot"], node.Metrics["lagSlots"] = nil, nil
		if o.Status == "stale" || o.Status == "unavailable" || data["tipStatus"] != "ok" {
			continue
		}
		pipelineMetric(node.Metrics, "stableTargetSlot", data["stableTargetSlot"])
		if target, covered := node.Metrics["stableTargetSlot"], node.Metrics["coveredSlot"]; target != nil && covered != nil {
			lag := max(0, *target-*covered)
			node.Metrics["lagSlots"] = &lag
		}
	}
	return nil
}
