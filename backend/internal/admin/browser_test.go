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
	service := NewServer(db, Settings{Origin: "http://" + address, PasswordHash: passwordFixture(t), Development: true}, assets)
	handler := service.Handler()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
