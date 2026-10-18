package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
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
	pipeline := map[string]any{"cursors": []map[string]any{{"chain": "cardano", "height": 14200000, "slot": 198419260}}, "history": []map[string]any{{"chain": "cardano", "slot": 198419260, "covered_slot": 198419260}}, "repair": []map[string]any{{"state": "projecting", "slot": 180000000, "target_slot": 198419260}}, "catalog": []map[string]any{{"policies": 420, "complete": 390, "incomplete": 30}}, "queues": []map[string]any{{"queue": "chain-indexer-policy", "ready": 12, "leased": 4, "delayed": 6, "exhausted": 0}}, "shards": []map[string]any{{"shard": 0, "current_policy": "aa", "lease_until": at.Add(time.Minute).UnixMilli()}}, "windows": []map[string]any{{"pipeline": "chain", "active": 3, "pending": 18}}, "failures": []map[string]any{{"pipeline": "chain", "unresolved": 1, "retryable": 1}}, "tipSlot": 198421840, "tipStatus": "ok", "tipReason": ""}
	for section, data := range map[string]any{"kubernetes": kube, "pipeline": pipeline, "database": map[string]any{"logicalBytes": 34 << 30, "connections": 28, "transactionsCommitted": 1250, "statsResetAt": at.Add(-time.Hour)}, "exporter": map[string]any{"metrics": []any{}}, "backups": map[string]any{"items": []any{}}} {
		if e := saveObservation(ctx, db, section, "local-browser-fixture", "ok", "", data); e != nil {
			t.Fatal(e)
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
