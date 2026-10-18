package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type kubeRoundTrip func(*http.Request) (*http.Response, error)

func (fn kubeRoundTrip) RoundTrip(request *http.Request) (*http.Response, error) { return fn(request) }
func testKube(t *testing.T, reply func(*http.Request) string) *kubeClient {
	t.Helper()
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	return &kubeClient{base: "https://kubernetes.invalid", namespace: "cardano", namespaces: []string{"cardano"}, tokenFile: tokenFile, http: &http.Client{Transport: kubeRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "kubernetes.invalid" || r.Method != "GET" {
			t.Fatal("unexpected target", r.URL)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatal("missing authentication")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.ReplaceAll(reply(r), "2026-10-18T10:00:00Z", time.Now().UTC().Format(time.RFC3339)))), Header: make(http.Header)}, nil
	})}}
}
func TestKubernetesAttributionMetricsAndRedaction(t *testing.T) {
	client := testKube(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/api/v1/namespaces/cardano/pods":
			return `{"items":[{"metadata":{"name":"api-1","ownerReferences":[{"kind":"ReplicaSet","name":"api-abc","controller":true}]},"spec":{"nodeName":"node-a","containers":[{"name":"api","image":"registry/api@sha256:abc","resources":{"requests":{"cpu":"250m","memory":"128Mi"},"limits":{"cpu":"1","memory":"512Mi"}}}]},"status":{"phase":"Running","containerStatuses":[{"name":"api","ready":true,"restartCount":3,"imageID":"registry/api@sha256:running","lastState":{"terminated":{"reason":"OOMKilled"}}}]}},{"metadata":{"name":"unowned"},"spec":{"containers":[{"name":"sidecar","image":"image"}]},"status":{"phase":"Pending"}},{"metadata":{"name":"unknown-owner","ownerReferences":[{"kind":"CustomController","name":"custom"}]},"spec":{"containers":[{"name":"main"}]},"status":{"phase":"Pending"}}]}`
		case "/apis/apps/v1/namespaces/cardano/replicasets":
			return `{"items":[{"metadata":{"name":"api-abc","ownerReferences":[{"kind":"Deployment","name":"api","controller":true}]}}]}`
		case "/apis/apps/v1/namespaces/cardano/deployments":
			return `{"items":[{"metadata":{"name":"api"}},{"metadata":{"name":"scaled-zero"}}]}`
		case "/apis/metrics.k8s.io/v1beta1/namespaces/cardano/pods":
			return `{"items":[{"metadata":{"name":"api-1"},"timestamp":"2026-10-18T10:00:00Z","window":"30s","containers":[{"name":"api","usage":{"cpu":"125000000n","memory":"256Mi"}}]}]}`
		case "/api/v1/namespaces/cardano/persistentvolumeclaims":
			return `{"items":[{"metadata":{"name":"db-1"},"spec":{"storageClassName":"fast","resources":{"requests":{"storage":"10Gi"}}},"status":{"phase":"Bound","capacity":{"storage":"10Gi"}}}]}`
		case "/api/v1/namespaces/cardano/events":
			return `{"items":[{"type":"Warning","reason":"BackOff","message":"credential=SUPERSECRET","involvedObject":{"kind":"Pod","name":"api-1"},"count":2,"lastTimestamp":"2026-10-18T10:00:00Z"}]}`
		case "/api/v1/nodes":
			return `{"items":[{"metadata":{"name":"node-a"},"status":{"capacity":{"cpu":"4","memory":"8Gi"},"allocatable":{"cpu":"3900m","memory":"7Gi"},"conditions":[{"type":"Ready","status":"True","reason":"KubeletReady"}]}},{"metadata":{"name":"other-team-node"},"status":{"capacity":{"cpu":"64"}}}]}`
		case "/apis/metrics.k8s.io/v1beta1/nodes":
			return `{"items":[{"metadata":{"name":"node-a"},"timestamp":"2026-10-18T10:00:00Z","window":"30s","usage":{"cpu":"1000m","memory":"2Gi"}}]}`
		default:
			return `{"items":[]}`
		}
	})
	data, targets, status, reason, err := collectKubernetes(context.Background(), client)
	if err != nil || status != "partial" {
		t.Fatalf("collection %s %s %v", status, reason, err)
	}
	if len(targets) != 0 {
		t.Fatal("non-CNPG pods must not become scrape targets")
	}
	if len(data.Pods) != 3 || data.Pods[0].OwnerKind != "Deployment" || data.Pods[0].OwnerName != "api" || data.Pods[0].NodeName != "node-a" {
		t.Fatalf("attribution %+v", data.Pods)
	}
	container := data.Pods[0].Containers[0]
	if container.Reason != "OOMKilled" || container.Image != "registry/api@sha256:running" {
		t.Fatal("last termination or resolved image identity lost", container)
	}
	if container.CPUCores == nil || *container.CPUCores != 0.125 || container.SampledAt == nil || container.Window != "30s" {
		t.Fatalf("metric %+v", container)
	}
	if container.CPURequestCores == nil || *container.CPURequestCores != 0.25 || container.MemoryBytes == nil || *container.MemoryBytes != 256*1024*1024 {
		t.Fatal("quantity conversion failed")
	}
	if data.Pods[1].Containers[0].CPUCores != nil || data.Pods[1].OwnerKind != "Pod" || data.Pods[2].OwnerKind != "CustomController" {
		t.Fatal("unknown metrics/owners were lost")
	}
	if len(data.Workloads) != 4 {
		t.Fatalf("expected deployment, zero-pod, standalone, unknown owners; got %+v", data.Workloads)
	}
	if len(data.Nodes) != 1 || data.Nodes[0]["name"] != "node-a" || data.NodesStatus != "ok" {
		t.Fatalf("node isolation %+v", data.Nodes)
	}
	if len(data.PVCs) != 1 || data.PVCs[0].Namespace != "cardano" || *data.PVCs[0].CapacityBytes != 10*1024*1024*1024 {
		t.Fatal("PVC semantics failed")
	}
	raw, _ := json.Marshal(data)
	if strings.Contains(string(raw), "SUPERSECRET") || strings.Contains(string(raw), "message") {
		t.Fatal("event messages leaked")
	}
	aggregate := map[string]any{}
	if err = json.Unmarshal(raw, &aggregate); err != nil {
		t.Fatal(err)
	}
	trend := historyAggregate("kubernetes", aggregate)
	if trend["cpuCores"].(*float64) != nil || trend["memoryBytes"].(*float64) != nil {
		t.Fatal("missing container metrics must not become fabricated zero/partial totals")
	}
}
func TestKubernetesPaginationIsBounded(t *testing.T) {
	pages := 0
	client := testKube(t, func(r *http.Request) string {
		pages++
		if r.URL.Query().Get("limit") != "100" {
			t.Fatal("unbounded page")
		}
		return `{"metadata":{"continue":"again"},"items":[]}`
	})
	if _, err := client.list(context.Background(), "pods"); err == nil || pages != 20 {
		t.Fatalf("pagination limit: pages=%d error=%v", pages, err)
	}
	if _, err := client.endpoint("secrets"); err == nil {
		t.Fatal("arbitrary resource accepted")
	}
}
func TestKubernetesMetricsFailurePreservesNullablePods(t *testing.T) {
	client := testKube(t, func(r *http.Request) string {
		if strings.HasSuffix(r.URL.Path, "/pods") && !strings.Contains(r.URL.Path, "metrics") {
			return `{"items":[{"metadata":{"name":"p"},"spec":{"containers":[{"name":"app"}]}}]}`
		}
		return `{"items":[]}`
	})
	original := client.http.Transport
	client.http.Transport = kubeRoundTrip(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "metrics.k8s.io") {
			return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		}
		return original.RoundTrip(r)
	})
	data, _, status, _, err := collectKubernetes(context.Background(), client)
	if err != nil || status != "partial" || len(data.Pods) != 1 || data.Pods[0].Containers[0].CPUCores != nil {
		t.Fatalf("missing metrics must be partial, nullable: %s %v %+v", status, err, data)
	}
}
func TestQuantityAndUnknowns(t *testing.T) {
	for _, test := range []struct {
		raw  string
		cpu  bool
		want float64
	}{{"250m", true, .25}, {"345n", true, 345e-9}, {"2Gi", false, 2147483648}, {"1.5G", false, 1.5e9}, {"1", true, 1}} {
		got := quantity(test.raw, test.cpu)
		if got == nil || math.Abs(*got-test.want) > 1e-12*math.Max(1, test.want) {
			t.Fatalf("quantity %q=%v", test.raw, got)
		}
	}
	for _, raw := range []string{"", "NaN", "-2", "1e10000", "3bogus"} {
		if quantity(raw, false) != nil {
			t.Fatalf("accepted invalid quantity %q", raw)
		}
	}
}
func TestHistoryAggregateDoesNotDoubleCountNodeUsage(t *testing.T) {
	data := map[string]any{"pods": []any{map[string]any{"ready": true, "restarts": float64(2), "containers": []any{map[string]any{"cpuCores": float64(.5), "memoryBytes": float64(100)}}}}, "nodes": []any{map[string]any{"cpuCores": float64(8), "memoryBytes": float64(10000)}}}
	got := historyAggregate("kubernetes", data)
	if *got["cpuCores"].(*float64) != .5 || *got["memoryBytes"].(*float64) != 100 || got["readyPods"] != 1 {
		t.Fatalf("double-counted node data: %+v", got)
	}
}
func TestExporterAllowlistAndFiniteAggregation(t *testing.T) {
	input := `# TYPE cnpg_pg_database_size_bytes gauge
cnpg_pg_database_size_bytes{datname="a"} 10
cnpg_pg_database_size_bytes{datname="database with spaces"} 20
secret_metric{credential="nope"} 123
pg_up 1
cnpg_collector_up NaN
cnpg_pg_replication_lag +Inf
`
	samples, err := parseExporter(strings.NewReader(input), "db-1", time.Unix(10, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) != 2 || samples[0].Name != "cnpg_pg_database_size_bytes" || samples[0].Value != 30 || samples[1].Name != "pg_up" {
		t.Fatalf("unsafe/unaggregated samples %+v", samples)
	}
	raw, _ := json.Marshal(samples)
	if strings.Contains(string(raw), "datname") || strings.Contains(string(raw), "credential") {
		t.Fatal("exporter labels leaked")
	}
	_, err = parseExporter(strings.NewReader(fmt.Sprintf("pg_up %s", strings.Repeat("0", 70000))), "pod", time.Now())
	if err == nil {
		t.Fatal("unbounded exporter line accepted")
	}
}

func TestPipelineProgressKeepsAcceptedAndCoveredSeparate(t *testing.T) {
	data := map[string]any{"cursors": []any{map[string]any{"chain": "cardano", "slot": float64(7000)}}, "history": []any{map[string]any{"chain": "cardano", "slot": float64(9000), "covered_slot": float64(5000)}}}
	derivePipelineProgress(data, nil)
	if data["chainLagSlots"] != nil || data["historyLagSlots"] != nil || data["stableTargetSlot"] != nil {
		t.Fatal("lag invented without live tip", data)
	}
	tip := int64(12160)
	derivePipelineProgress(data, &tip)
	if data["stableTargetSlot"] != int64(10000) || data["chainLagSlots"] != int64(3000) || data["historyLagSlots"] != int64(5000) || data["historyAcceptedSlot"] != int64(9000) {
		t.Fatal("coverage conflated with accepted cursor", data)
	}
	delete(data, "history")
	derivePipelineProgress(data, &tip)
	if data["historyLagSlots"] != nil {
		t.Fatal("missing history became zero", data)
	}
}

func TestKubernetesExporterDiscoveryOnlyTargetsCNPGInstances(t *testing.T) {
	client := testKube(t, func(r *http.Request) string {
		if r.URL.Path != "/api/v1/namespaces/postgres/pods" {
			return `{"items":[]}`
		}
		return `{"items":[
   {"metadata":{"name":"aggro-pg-1","namespace":"postgres","labels":{"cnpg.io/cluster":"aggro-pg","cnpg.io/podRole":"instance"},"ownerReferences":[{"kind":"Cluster","name":"aggro-pg","controller":true}]},"spec":{"containers":[{"name":"postgres","image":"postgres:16","ports":[{"name":"metrics","containerPort":9187}]}]},"status":{"phase":"Running","podIP":"10.80.0.2"}},
   {"metadata":{"name":"aggro-pg-pooler-rw-abc","namespace":"postgres","labels":{"cnpg.io/cluster":"aggro-pg","cnpg.io/podRole":"pooler"},"ownerReferences":[{"kind":"ReplicaSet","name":"aggro-pg-pooler-rw","controller":true}]},"spec":{"containers":[{"name":"pgbouncer","image":"pgbouncer:1","ports":[{"name":"metrics","containerPort":9127}]}]},"status":{"phase":"Running","podIP":"10.80.0.3"}},
   {"metadata":{"name":"missing-role","namespace":"postgres","labels":{"cnpg.io/cluster":"aggro-pg"}},"spec":{"containers":[{"name":"postgres"}]},"status":{"phase":"Running","podIP":"10.80.0.4"}},
   {"metadata":{"name":"stopped-instance","namespace":"postgres","labels":{"cnpg.io/cluster":"aggro-pg","cnpg.io/podRole":"instance"}},"spec":{"containers":[{"name":"postgres"}]},"status":{"phase":"Failed","podIP":"10.80.0.5"}},
   {"metadata":{"name":"invalid-ip-instance","namespace":"postgres","labels":{"cnpg.io/cluster":"aggro-pg","cnpg.io/podRole":"instance"}},"spec":{"containers":[{"name":"postgres"}]},"status":{"phase":"Running","podIP":"not-an-ip"}},
   {"metadata":{"name":"missing-cluster","namespace":"postgres","labels":{"cnpg.io/podRole":"instance"}},"spec":{"containers":[{"name":"postgres"}]},"status":{"phase":"Running","podIP":"10.80.0.6"}}
  ]}`
	})
	client.namespace = "postgres"
	data, targets, _, _, err := collectKubernetesNamespace(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].pod != "postgres/aggro-pg-1" || targets[0].ip != "10.80.0.2" {
		t.Fatalf("only running CNPG instances may become PostgreSQL exporter targets: %+v", targets)
	}
	if len(data.Pods) != 6 {
		t.Fatalf("exporter selection changed pod inventory: %+v", data.Pods)
	}
	foundPooler := false
	for _, pod := range data.Pods {
		if pod.Name == "aggro-pg-pooler-rw-abc" {
			foundPooler = pod.OwnerKind == "ReplicaSet" && pod.OwnerName == "aggro-pg-pooler-rw" && len(pod.Containers) == 1 && pod.Containers[0].Name == "pgbouncer"
		}
	}
	if !foundPooler {
		t.Fatal("pooler workload inventory or owner attribution was lost")
	}
	foundPoolerWorkload := false
	for _, workload := range data.Workloads {
		if workload.Kind == "ReplicaSet" && workload.Name == "aggro-pg-pooler-rw" && workload.Namespace == "postgres" && workload.Pods == 1 {
			foundPoolerWorkload = true
		}
	}
	if !foundPoolerWorkload {
		t.Fatal("pooler was removed from the workload inventory")
	}
}

func TestHistoryAggregateUsesOnlyActivePodResources(t *testing.T) {
	pod := func(phase string, cpu, memory any, ready bool, restarts float64) any {
		return map[string]any{"phase": phase, "ready": ready, "restarts": restarts, "containers": []any{map[string]any{"cpuCores": cpu, "memoryBytes": memory}}}
	}
	number := func(value float64) *float64 { return &value }
	for _, test := range []struct {
		name        string
		data        map[string]any
		cpu, memory *float64
		pods, ready int
		restarts    float64
	}{
		{name: "terminal metrics omitted or retained", data: map[string]any{"pods": []any{pod("Running", .25, float64(128), true, 1), pod("Succeeded", nil, nil, false, 2), pod("Failed", float64(9), float64(4096), false, 3)}}, cpu: number(.25), memory: number(128), pods: 3, ready: 1, restarts: 6},
		{name: "missing active CPU stays unknown", data: map[string]any{"pods": []any{pod("Running", nil, float64(128), true, 0), pod("Succeeded", float64(9), float64(4096), false, 0)}}, memory: number(128), pods: 2, ready: 1},
		{name: "pending pods still require metrics", data: map[string]any{"pods": []any{pod("Pending", nil, nil, false, 0)}}, pods: 1},
		{name: "unknown phase is not terminal", data: map[string]any{"pods": []any{pod("Unknown", nil, nil, false, 0)}}, pods: 1},
		{name: "only terminal pods have zero active usage", data: map[string]any{"pods": []any{pod("Succeeded", nil, nil, false, 2), pod("Failed", float64(9), float64(4096), false, 3)}}, cpu: number(0), memory: number(0), pods: 2, restarts: 5},
		{name: "known empty inventory has zero usage", data: map[string]any{"pods": []any{}}, cpu: number(0), memory: number(0)},
		{name: "missing inventory remains unknown", data: map[string]any{}},
		{name: "unmeasured active pod does not disappear from totals", data: map[string]any{"pods": []any{pod("Running", .25, float64(128), true, 0), map[string]any{"phase": "Running", "containers": []any{}}}}, pods: 2, ready: 1},
		{name: "active pod missing container measurements remains unknown", data: map[string]any{"pods": []any{map[string]any{"phase": "Running", "containers": []any{}}}}, pods: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := historyAggregate("kubernetes", test.data)
			for key, want := range map[string]*float64{"cpuCores": test.cpu, "memoryBytes": test.memory} {
				actual, ok := got[key].(*float64)
				if !ok || (want == nil) != (actual == nil) || (want != nil && *actual != *want) {
					t.Fatalf("%s=%v, want %v", key, actual, want)
				}
			}
			if got["pods"] != test.pods || got["readyPods"] != test.ready || got["restarts"] != test.restarts {
				t.Fatalf("inventory counts changed: %+v", got)
			}
		})
	}
}
