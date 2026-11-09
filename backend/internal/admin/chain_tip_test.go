package admin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPipelineTipFreshnessNeverRenewsObservation(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name   string
		age    time.Duration
		status string
	}{
		{"current", time.Second, "ok"}, {"old", 3 * time.Minute, "stale"}, {"future", -time.Minute, "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := now.Add(-tc.age).Format(time.RFC3339Nano)
			data := map[string]any{"tipSlot": float64(5000), "tipStatus": "ok", "tipSource": "worker-node-confirmation", "tipBlockHash": strings.Repeat("a", 64), "tipObservedAt": at, "history": []any{map[string]any{"chain": "cardano", "slot": float64(1000), "covered_slot": float64(900)}}}
			refreshPipelineTip(data, now)
			if data["tipStatus"] != tc.status || data["tipObservedAt"] != at {
				t.Fatal(data)
			}
			if tc.status == "ok" {
				if data["stableTargetSlot"] != int64(2840) || data["historyLagSlots"] != int64(1940) {
					t.Fatal(data)
				}
			} else if data["stableTargetSlot"] != nil || data["historyLagSlots"] != nil {
				t.Fatal("stale head established a live target", data)
			}
		})
	}
}

func TestStoredPipelineTipExpiresAcrossStageDetails(t *testing.T) {
	at := time.Now().Add(-3 * time.Minute).UTC().Format(time.RFC3339Nano)
	data := map[string]any{"tipSlot": 5000, "tipStatus": "ok", "tipSource": "worker-node-confirmation", "tipBlockHash": strings.Repeat("a", 64), "tipObservedAt": at, "stableTargetSlot": 2840, "historyLagSlots": 1940, "topology": map[string]any{"stages": []any{map[string]any{"id": "stage:history", "metrics": map[string]any{"lagSlots": 1940, "stableTargetSlot": 2840}, "details": map[string]any{}}}}}
	raw, _ := json.Marshal(data)
	o := Observation{Status: "ok", Data: raw}
	if err := refreshPipelineObservation(&o); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(o.Data, &got); err != nil {
		t.Fatal(err)
	}
	stage := got["topology"].(map[string]any)["stages"].([]any)[0].(map[string]any)
	if o.Status != "partial" || got["tipStatus"] != "stale" || stage["metrics"].(map[string]any)["lagSlots"] != nil || stage["details"].(map[string]any)["tipObservedAt"] != at {
		t.Fatal(o, string(o.Data))
	}
}

func TestCollectorReusesOnlyCurrentNetworkSourceOwnerTip(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	t.Setenv("NETWORK", "mainnet")
	collector := diagnosticRoleDB(t, db, "aggro_render_broker")
	if _, err := db.Pool.Exec(ctx, `INSERT INTO operations.worker_leases(name,owner,fence,lease_until) VALUES('chain-source:mainnet','source',1,clock_timestamp()+interval '1 minute'); INSERT INTO operations.worker_processes(process_id,network,observed_at,metrics) VALUES('source','mainnet',clock_timestamp(),'{}')`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		age      time.Duration
		network  string
		owner    string
		expected string
	}{
		{"fresh", time.Second, "mainnet", "source", "ok"},
		{"stale-head", 3 * time.Minute, "mainnet", "source", "stale"},
		{"foreign-network", time.Second, "preview", "source", "unavailable"},
		{"lost-source-owner", time.Second, "mainnet", "new-owner", "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := time.Now().Add(-tc.age).UTC()
			raw, _ := json.Marshal(map[string]any{"schemaVersion": 1, "chainTip": map[string]any{"slot": 5000, "blockHash": strings.Repeat("b", 64), "observedAt": at}, "privatePayload": "PRIVATE_SENTINEL"})
			if _, err := db.Pool.Exec(ctx, `UPDATE operations.worker_processes SET network=$1,observed_at=clock_timestamp(),metrics=$2 WHERE process_id='source'`, tc.network, raw); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Pool.Exec(ctx, `UPDATE operations.worker_leases SET owner=$1`, tc.owner); err != nil {
				t.Fatal(err)
			}
			data, status, _, err := collectPipeline(ctx, collector)
			if err != nil {
				t.Fatal(err)
			}
			if data["tipStatus"] != tc.expected || tc.expected == "ok" && status != "ok" {
				t.Fatal(status, data["tipStatus"], data["tipReason"])
			}
			if tc.expected == "ok" && data["stableTargetSlot"] != int64(2840) {
				t.Fatal(data)
			}
			if tc.expected != "ok" && data["stableTargetSlot"] != nil {
				t.Fatal(data)
			}
			if err := saveObservation(ctx, db, "pipeline", "postgresql", status, "", data); err != nil {
				t.Fatal(err)
			}
			web := diagnosticRoleDB(t, db, "aggro_render_console")
			o, err := ReadObservation(ctx, web, "pipeline")
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(o.Data), "PRIVATE_SENTINEL") || strings.Contains(string(o.Data), "new-owner") {
				t.Fatal("private worker fields escaped")
			}
			if tc.expected == "ok" {
				node, err := ReadPipelineDetail(ctx, web, "stage:history")
				if err != nil || node.Metrics["stableTargetSlot"] == nil || *node.Metrics["stableTargetSlot"] != 2840 {
					t.Fatal(node, err)
				}
			}
		})
	}
}

func TestCollectorRejectsStoppedOrExpiredTipPublisher(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	t.Setenv("NETWORK", "mainnet")
	collector := diagnosticRoleDB(t, db, "aggro_render_broker")
	if _, err := db.Pool.Exec(ctx, `INSERT INTO operations.worker_leases(name,owner,fence,lease_until) VALUES('chain-source:mainnet','source',1,clock_timestamp()+interval '1 minute'); INSERT INTO operations.worker_processes(process_id,network,observed_at,metrics) VALUES('source','mainnet',clock_timestamp(),'{}')`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                  string
		headAge, heartbeatAge time.Duration
		expired               bool
		want                  string
	}{
		{"stale-heartbeat", 90 * time.Second, time.Minute, false, "stale"},
		{"expired-lease", time.Second, 0, true, "unavailable"},
		{"renewed-heartbeat-old-head", 3 * time.Minute, 0, false, "stale"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]any{"schemaVersion": 1, "chainTip": map[string]any{"slot": 5000, "blockHash": strings.Repeat("c", 64), "observedAt": time.Now().Add(-tc.headAge).UTC()}})
			if _, err := db.Pool.Exec(ctx, `UPDATE operations.worker_processes SET metrics=$1,observed_at=$2`, raw, time.Now().Add(-tc.heartbeatAge)); err != nil {
				t.Fatal(err)
			}
			until := time.Now().Add(time.Minute)
			if tc.expired {
				until = time.Now().Add(-time.Second)
			}
			if _, err := db.Pool.Exec(ctx, `UPDATE operations.worker_leases SET lease_until=$1`, until); err != nil {
				t.Fatal(err)
			}
			data := map[string]any{}
			collectPipelineTip(ctx, collector, data)
			if data["tipStatus"] != tc.want || data["stableTargetSlot"] != nil {
				t.Fatal(data)
			}
		})
	}
}
