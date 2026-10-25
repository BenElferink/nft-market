package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// This fixture exists only in the Go test binary, guarded by an explicit flag
// and the disposable loopback database helper. Production has no seed or expiry route.
func TestConsoleBrowserQA(t *testing.T) {
	if os.Getenv("NFT_MARKET_CONSOLE_BROWSER_QA") != "true" {
		t.Skip("browser QA fixture not requested")
	}
	db := adminIntegrationDB(t)
	ctx := context.Background()
	at := time.Now().UTC()
	cpu, memory, req, limit := .61, float64(812<<20), .75, 1.0
	kube := KubernetesData{Workloads: []Workload{{Namespace: "cardano", Kind: "Deployment", Name: "chain-indexer", Pods: 1, Ready: 1, CPUCores: &cpu, MemoryBytes: &memory, CPURequestCores: &req, CPULimitCores: &limit}, {Namespace: "postgres", Kind: "Cluster", Name: "aggro-pg", Pods: 1, Ready: 1}}, Pods: []Pod{{Name: "chain-indexer-qa", Namespace: "cardano", OwnerKind: "Deployment", OwnerName: "chain-indexer", Phase: "Running", Ready: true, Containers: []Container{{Name: "backend", Image: "registry/chain@sha256:fixture", Ready: true, CPUCores: &cpu, MemoryBytes: &memory, CPURequestCores: &req, SampledAt: &at}}}}, Nodes: []map[string]any{}, NodesStatus: "unavailable", PVCs: []PVC{}, Events: []Event{}}

	one, zero, generation, previous := int32(1), int32(0), int64(3), int64(2)
	pending := false
	kube.Workloads = append(kube.Workloads, Workload{Namespace: "public", Kind: "Deployment", Name: "api", UID: "api-browser-fixture", DesiredReplicas: &one, ObservedReplicas: &zero, ReadyReplicas: &zero, UpdatedReplicas: &zero, Generation: &generation, ObservedGeneration: &previous, GenerationCurrent: &pending})
	kube.PoolersStatus = "ok"
	kube.Poolers = []PoolerOwner{{Namespace: "postgres", Name: "aggro-pooler", UID: "pooler-browser-fixture", Cluster: "aggro-pg", Generation: &generation, DesiredInstances: &one}}
	t.Setenv("OGMIOS_URL", "")
	seedPipelineFixture(t, db)
	pipeline, _, _, e := collectPipeline(ctx, db)
	if e != nil {
		t.Fatal(e)
	}
	tip := int64(5000)
	derivePipelineProgress(pipeline, &tip)
	pipeline["tipSlot"] = tip
	pipeline["tipStatus"] = "ok"
	pipeline["tipReason"] = ""
	summary := map[string]map[string]*float64{}
	for _, node := range pipeline["topology"].(PipelineTopology).Stages {
		summary[strings.TrimPrefix(node.ID, "stage:")] = node.Metrics
	}
	pipeline["topology"] = buildPipelineTopology(pipeline, summary)
	database, e := collectDatabase(ctx, db)
	if e != nil {
		t.Fatal(e)
	}
	activity, e := collectDatabaseActivity(ctx, db)
	if e != nil {
		t.Fatal(e)
	}
	for section, data := range map[string]any{"kubernetes": kube, "pipeline": pipeline, "database": database, "databaseActivity": activity, "exporter": map[string]any{"metrics": []any{}}, "backups": map[string]any{"items": []any{}}} {
		if e := saveObservation(ctx, db, section, "local-browser-fixture", "ok", "", data); e != nil {
			t.Fatal(e)
		}
	}
	// Use bounded aggregates from the real fixture; old gaps are deliberately retained.
	if e := aggregateHistory(ctx, db); e != nil {
		t.Fatal(e)
	}
	for _, section := range []string{"pipeline", "database", "databaseActivity"} {
		for i := 1; i <= 3; i++ {
			if _, e := db.Pool.Exec(ctx, `INSERT INTO console_observe.history(section,sampled_at,data) SELECT section,sampled_at-($2::integer*interval '1 minute'),data FROM console_observe.history WHERE section=$1 ORDER BY sampled_at DESC LIMIT 1 ON CONFLICT DO NOTHING`, section, i); e != nil {
				t.Fatal(e)
			}
		}
	}

	// Failed exporter collection retains last-good evidence with an explicit partial state.
	if e := saveObservation(ctx, db, "exporter", "cnpg-exporter", "unavailable", "Exporter temporarily unavailable", nil); e != nil {
		t.Fatal(e)
	}
	for i, value := range []any{.5, nil, .61} {
		data, _ := json.Marshal(map[string]any{"cpuCores": value, "memoryBytes": 812 << 20})
		if _, e := db.Pool.Exec(ctx, `INSERT INTO console_observe.history(section,sampled_at,data)VALUES('kubernetes',$1,$2)`, at.Truncate(time.Minute).Add(time.Duration(i-3)*time.Minute), data); e != nil {
			t.Fatal(e)
		}
	}
	port := 18121
	if raw := os.Getenv("CONSOLE_BROWSER_PORT"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1024 || n > 65535 {
			t.Fatal("invalid browser test port")
		}
		port = n
	}
	address := fmt.Sprintf("127.0.0.1:%d", port)
	assets := os.DirFS(os.Getenv("CONSOLE_ASSET_DIR"))
	if e := ValidateAssets(assets); e != nil {
		t.Fatal("build console assets before browser test", e)
	}
	service := NewServer(db, Settings{Origin: "http://" + address, PasswordHash: passwordFixture(t), Development: true, RuntimePlatform: os.Getenv("CONSOLE_BROWSER_RUNTIME")}, assets)
	if service.Settings.RuntimePlatform == "cloud-run" {
		seedManagedRuntimeBrowserFixture(t, service)
	}
	handler := service.Handler()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Isolate the additional managed browser cases from earlier successful
		// logins consuming the real eight-attempt test-fixture budget.
		if r.URL.Path == "/__test/reset-login-budget" && service.Settings.RuntimePlatform == "cloud-run" {
			if r.Method != "POST" {
				w.WriteHeader(405)
				return
			}
			if _, err := db.Pool.Exec(r.Context(), `DELETE FROM console_auth.attempts`); err != nil {
				w.WriteHeader(500)
				return
			}
			w.WriteHeader(204)
			return
		}
		if r.URL.Path == "/__test/expire" {
			if r.Method != "POST" {
				w.WriteHeader(405)
				return
			}
			if _, e := db.Pool.Exec(r.Context(), `DELETE FROM console_auth.sessions`); e != nil {
				w.WriteHeader(500)
				return
			}
			w.WriteHeader(204)
			return
		}
		handler.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
	listener, e := net.Listen("tcp", address)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { server.Close() })
	t.Log("Console browser QA fixture ready", address)
	if e = server.Serve(listener); e != http.ErrServerClosed {
		t.Fatal(e)
	}
}

func seedManagedRuntimeBrowserFixture(t *testing.T, service *Server) {
	t.Helper()
	if _, err := service.DB.Pool.Exec(context.Background(), `
 INSERT INTO worker_processes(process_id,network,observed_at,metrics) VALUES('browser-private-owner','mainnet',clock_timestamp()-interval '2 minutes','{"schemaVersion":1,"ready":true,"chainReady":true,"marketReady":true,"cpuPercent":0,"goMemoryBytes":1024,"sqlConnections":1,"sqlMaxConnections":4,"archive":{"enabled":true,"healthy":false,"failures":1}}');
 INSERT INTO evidence_archive_batches(network,state,failure_code)VALUES('mainnet','failed','browser-private-error');
 INSERT INTO capacity_decisions(decision_id,target_hash,network,observed_at,decision)VALUES(repeat('e',64),repeat('f',64),'mainnet',clock_timestamp(),'{"action":"refuse","reason":"cost_stale","status":"refused","current":{"workers":2,"tier":"launch"},"desired":{"workers":2,"tier":"launch"},"armed":false,"dryRun":true,"evidenceGaps":["cost_stale"]}')`); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	stale := at.Add(-6 * time.Minute)
	service.runtimeCache.at = at // A manual click reuses this bounded local fixture.
	service.runtimeCache.sources = map[string]RuntimeSource{
		"cloudRun":      observedRuntime("local-native-browser-fixture", map[string]any{"resources": []any{map[string]any{"name": "api", "kind": "service", "state": "ready", "generation": "2", "observedGeneration": "2", "reconciling": false, "minInstances": 0, "maxInstances": 2, "latestReadyRevision": "api-00002-fixture"}, map[string]any{"name": "worker", "kind": "worker pool", "state": "reconciling", "generation": "3", "observedGeneration": "2", "manualInstances": 2}}}, at),
		"cloudSQL":      observedRuntime("local-native-browser-fixture", map[string]any{"instance": "primary", "state": "RUNNABLE", "tier": "db-custom-1-3840", "diskSizeGiB": "100", "storageAutoResizeLimitGiB": "500", "usedBytes": nil, "restoreVerified": nil}, stale),
		"cloudBackups":  runtimeSource("local-native-browser-fixture", "Native backup read permission is unavailable"),
		"cloudRecovery": observedRuntime("local-native-browser-fixture", map[string]any{"earliestRecoveryAt": at.Add(-7*24*time.Hour - time.Minute), "latestRecoveryAt": at.Add(-time.Minute), "restoreVerified": nil}, at),
		"cloudMetrics":  observedRuntime("local-native-browser-fixture", map[string]any{"coverage": "Bounded active and idle samples; missing samples remain unknown", "items": []any{map[string]any{"resource": "api", "revision": "api-00002-fixture", "metric": "instances", "state": "idle", "value": 0, "observedAt": at}}}, at),
	}
	run := service.runtimeCache.sources["cloudRun"]
	run.Status = "partial"
	run.Reason = "A configured worker-pool generation is still reconciling"
	service.runtimeCache.sources["cloudRun"] = run
}
