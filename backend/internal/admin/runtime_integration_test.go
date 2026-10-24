package admin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRuntimeSQLSafeRoleFreshnessAndArchiveFailures(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO worker_leases(name,owner,fence,lease_until)VALUES('chain-source:mainnet','PRIVATE_OWNER_SECRET',8,clock_timestamp()+interval '1 minute');
 INSERT INTO worker_processes(process_id,network,observed_at,metrics)VALUES('PRIVATE_OWNER_SECRET','mainnet',clock_timestamp(),'{}');
 INSERT INTO evidence_archive_batches(network,state,failure_code)VALUES('mainnet','failed','PRIVATE_ERROR_SECRET');
 INSERT INTO capacity_decisions(decision_id,target_hash,network,observed_at,decision)VALUES(repeat('a',64),repeat('b',64),'mainnet',clock_timestamp(),' {"action":"refuse","reason":"metrics_stale","status":"refused","current":{"workers":1,"tier":"launch"},"desired":{"workers":1,"tier":"launch"},"armed":false,"dryRun":true,"evidenceGaps":["metrics_stale"],"PRIVATE_TOKEN":"PRIVATE_PAYLOAD_SECRET"}');
 SELECT * FROM provider_request_reserve('mainnet','kupo',repeat('c',64),0::smallint,5)`); err != nil {
		t.Fatal(err)
	}
	metrics := map[string]any{"schemaVersion": 1, "ready": true, "chainReady": true, "marketReady": true, "cpuPercent": 0, "goMemoryBytes": 128, "sqlConnections": 1, "sqlMaxConnections": 4, "sourceLease": map[string]any{"owner": "PRIVATE_OWNER_SECRET", "fence": 8}, "archive": map[string]any{"enabled": true, "healthy": false, "failures": 1, "lastSuccess": nil}, "rawError": "PRIVATE_PAYLOAD_SECRET"}
	raw, _ := json.Marshal(metrics)
	if _, err := db.Pool.Exec(ctx, `UPDATE worker_processes SET metrics=$1`, raw); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"aggro_console_web", "aggro_console_collector"} {
		web := diagnosticRoleDB(t, db, role)
		got := readRuntimeSQL(ctx, web)
		encoded, _ := json.Marshal(got)
		if strings.Contains(string(encoded), "PRIVATE_") || strings.Contains(string(encoded), "rawError") || strings.Contains(string(encoded), `"fence"`) {
			t.Fatal("private diagnostic data escaped", string(encoded))
		}
		if got["workers"].Status != "ok" || got["archive"].Status != "partial" || got["provider"].Status != "ok" || got["capacity"].Status != "ok" {
			t.Fatal("safe role source unavailable", role, string(encoded))
		}
		if !strings.Contains(string(encoded), "archive_operation_failed") || !strings.Contains(string(encoded), `"cpuPercent":0`) || !strings.Contains(string(encoded), `"forecast_usd_micros":null`) {
			t.Fatal("zero/unknown/failure semantics drift", string(encoded))
		}
		for _, query := range []string{`SELECT * FROM public.worker_processes`, `SELECT * FROM public.worker_leases`, `SELECT * FROM public.evidence_archive_records`, `SELECT * FROM public.evidence_archive_batches`, `SELECT * FROM public.capacity_controls`, `UPDATE public.capacity_decisions SET decision='{}'`, `SELECT console_observe.reconcile_runtime_grants()`} {
			diagnosticDenied(t, web, query)
		}
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE worker_processes SET observed_at=clock_timestamp()-interval '2 minutes'`); err != nil {
		t.Fatal(err)
	}
	web := diagnosticRoleDB(t, db, "aggro_console_web")
	got := readRuntimeSQL(ctx, web)
	if got["workers"].Status != "stale" || got["workers"].SampledAt == nil || time.Since(*got["workers"].SampledAt) < time.Minute {
		t.Fatal("stopped worker became healthy", got["workers"])
	}
}

func TestRuntimeSQLCollectorContinuesWithoutHTTPViewers(t *testing.T) {
	db := adminIntegrationDB(t)
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- RunSQLCollector(ctx, collector) }()
	defer cancel()
	deadline := time.Now().Add(8 * time.Second)
	for {
		var count int
		if err := db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM console_observe.snapshots WHERE section IN('pipeline','database','databaseActivity')`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("SQL observation did not continue without an HTTP server")
		}
		time.Sleep(25 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("collector ignored worker cancellation")
	}
	var native int
	if err := db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM console_observe.snapshots WHERE section IN('kubernetes','exporter','backups')`).Scan(&native); err != nil || native != 0 {
		t.Fatal("SQL collector invoked Kubernetes/native sources", native, err)
	}
}
