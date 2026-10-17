package admin

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type staticWork struct {
	set liveSet
	err error
}

func (s staticWork) Read(context.Context) (liveSet, error) { return s.set, s.err }

type staticMetrics struct {
	points []seriesPoint
	err    error
	volume *int64
	volErr error
}

func (s staticMetrics) Series(context.Context, time.Time, time.Time, time.Duration) ([]seriesPoint, error) {
	return s.points, s.err
}
func (s staticMetrics) VolumeUsed(context.Context) (*int64, error) { return s.volume, s.volErr }

func TestProgressAndLag(t *testing.T) {
	if progress(0, 0) != 0 || progress(1, 2) != 0.333333 || progress(1, 3) != 0.25 {
		t.Fatalf("progress values %v %v %v", progress(0, 0), progress(1, 2), progress(1, 3))
	}
	if lagBehind(10000, 1000) != 6840 || lagBehind(3000, 1000) != 0 || stableTarget(10000) != 7840 {
		t.Fatalf("lag %d caught-up %d target %d", lagBehind(10000, 1000), lagBehind(3000, 1000), stableTarget(10000))
	}
}

func TestQuantityParsing(t *testing.T) {
	if parseCPUMillis("500m") != 500 || parseCPUMillis("1") != 1000 || parseCPUMillis("100n") != 0 || parseCPUMillis("nope") != 0 {
		t.Fatalf("cpu parse %d %d %d", parseCPUMillis("500m"), parseCPUMillis("1"), parseCPUMillis("100n"))
	}
	if parseBytes("1Gi") != 1024*1024*1024 || parseBytes("512Mi") != 512*1024*1024 || parseBytes("209715200") != 209715200 {
		t.Fatal("memory parse mismatch")
	}
}

func TestClusterJSONCoverageAndSeriesSource(t *testing.T) {
	s := newTestServer()
	capacity := int64(10)
	volume := int64(4)
	s.Cluster = staticWork{set: liveSet{MetricsOK: true, PVCBytes: &capacity, Namespaces: []namespaceBody{{
		Name: "public", CPUMillis: 100, MemoryBytes: 200,
		Deployments: []deploymentBody{{
			Name: "api", Replicas: 2, Ready: 1, CPUMillis: 100, MemoryBytes: 200,
			CPURequestMillis: 1000, MemoryRequestBytes: 2048,
			Pods: []podBody{{Name: "api-0", CPUMillis: 100, MemoryBytes: 200, CPURequestMillis: 500, MemoryRequestBytes: 1024, Ready: true}},
		}},
	}}}}
	s.Monitor = staticMetrics{volume: &volume}
	s.Tip = func(context.Context) (int64, error) { return 9, nil }
	cookie := loginCookie(t, s)
	rec := perform(s, http.MethodGet, "/api/cluster", cookie, consoleOrigin, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cluster status %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "percent") || strings.Contains(rec.Body.String(), testPassword) {
		t.Fatal("cluster response included a derived percent or credential")
	}
	var body clusterBody
	if json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatal("cluster json")
	}
	if body.Coverage.Metrics != coverOK || body.Coverage.Monitoring != coverOK || body.Coverage.Tip != coverOK {
		t.Fatalf("coverage %+v", body.Coverage)
	}
	if body.Totals.CPUMillis != 100 || body.Totals.CPURequestMillis != 1000 || body.Disk.Postgres.Coverage != coverPartial || body.Disk.Postgres.LogicalBytes != 0 {
		t.Fatalf("totals %+v disk %+v", body.Totals, body.Disk.Postgres)
	}
	if body.Disk.Postgres.VolumeUsedBytes == nil || *body.Disk.Postgres.VolumeUsedBytes != 4 || len(body.Namespaces) != 1 || !body.Namespaces[0].Deployments[0].Pods[0].Ready {
		t.Fatal("cluster shape mismatch")
	}

	s.tips = tipCache{}
	s.Cluster = staticWork{set: liveSet{MetricsOK: false, Namespaces: []namespaceBody{{Name: "public", CPUMillis: 100, Deployments: []deploymentBody{{Name: "api", CPUMillis: 100, CPURequestMillis: 1000, Pods: []podBody{}}}}}}}
	s.Monitor = staticMetrics{volErr: errUnavailable}
	s.Tip = func(context.Context) (int64, error) { return 0, errUnavailable }
	gap := perform(s, http.MethodGet, "/api/cluster", cookie, "", "", nil)
	var partial clusterBody
	if json.Unmarshal(gap.Body.Bytes(), &partial) != nil || partial.Coverage.Metrics != coverUnavailable || partial.Coverage.Monitoring != coverUnavailable || partial.Coverage.Tip != coverUnavailable {
		t.Fatalf("gap coverage %+v", partial.Coverage)
	}
	if partial.Namespaces[0].CPUMillis != 0 || partial.Namespaces[0].Deployments[0].CPURequestMillis != 1000 || partial.Disk.Postgres.VolumeUsedBytes != nil {
		t.Fatal("unavailable metrics still reported usage or volume bytes")
	}

	s.Cluster = staticWork{err: errUnavailable, set: liveSet{Namespaces: []namespaceBody{{Name: "public"}}}}
	empty := perform(s, http.MethodGet, "/api/cluster", cookie, "", "", nil)
	var down clusterBody
	if json.Unmarshal(empty.Body.Bytes(), &down) != nil || len(down.Namespaces) != 0 || strings.Contains(empty.Body.String(), `"namespaces":null`) {
		t.Fatal("kubernetes outage did not degrade to an empty namespace list")
	}

	used := int64(9)
	when := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)
	s.Monitor = staticMetrics{points: []seriesPoint{{At: when, CPU: 1, Memory: 2, Disk: &used}}}
	series := perform(s, http.MethodGet, "/api/cluster/series?range=24h", cookie, "", "", nil)
	var chart seriesBody
	if json.Unmarshal(series.Body.Bytes(), &chart) != nil || chart.Source != sourceMonitoring || chart.Range != "24h" || len(chart.Points) != 1 || chart.Points[0].DiskUsedBytes == nil || *chart.Points[0].DiskUsedBytes != 9 {
		t.Fatalf("monitoring series %+v", chart)
	}
	s.Monitor = staticMetrics{err: errUnavailable}
	fallback := perform(s, http.MethodGet, "/api/cluster/series?range=1h", cookie, "", "", nil)
	var missing seriesBody
	if json.Unmarshal(fallback.Body.Bytes(), &missing) != nil || missing.Source != coverUnavailable || strings.Contains(fallback.Body.String(), `"points":null`) {
		t.Fatalf("fallback series %+v %s", missing, fallback.Body.String())
	}
}

func TestKubernetesSnapshotGroupsDeployments(t *testing.T) {
	token := "kube-test-token"
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	if err := os.WriteFile(path, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "secret-kube-body", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/pods":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"api-0","namespace":"public","labels":{"app":"api"}},"spec":{"containers":[{"resources":{"requests":{"cpu":"500m","memory":"1Gi"}}}]},"status":{"conditions":[{"type":"Ready","status":"True"}]}},{"metadata":{"name":"orphan","namespace":"public","labels":{"app":"other"}},"spec":{"containers":[{"resources":{"requests":{"cpu":"100m","memory":"1Mi"}}}]}}]}`))
		case "/apis/apps/v1/deployments":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"api","namespace":"public"},"spec":{"replicas":2,"selector":{"matchLabels":{"app":"api"}},"template":{"spec":{"containers":[{"resources":{"requests":{"cpu":"500m","memory":"1Gi"}}}]}}},"status":{"readyReplicas":1}}]}`))
		case "/apis/metrics.k8s.io/v1beta1/pods":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"api-0","namespace":"public"},"containers":[{"usage":{"cpu":"100m","memory":"209715200"}}]}]}`))
		case "/api/v1/persistentvolumeclaims":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"aggro-pg-1","namespace":"postgres","labels":{"cnpg.io/cluster":"aggro-pg"}},"status":{"capacity":{"storage":"10Gi"}}},{"metadata":{"name":"other","namespace":"postgres"},"status":{"capacity":{"storage":"1Gi"}}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := &kubeClient{base: srv.URL, tokenPath: path, client: srv.Client()}
	set, err := client.Read(context.Background())
	if err != nil || !set.MetricsOK || set.PVCBytes == nil || *set.PVCBytes != 10*1024*1024*1024 {
		t.Fatalf("snapshot err=%v pvc=%v", err, set.PVCBytes)
	}
	if len(set.Namespaces) != 1 || set.Namespaces[0].Name != "public" || len(set.Namespaces[0].Deployments) != 1 {
		t.Fatalf("namespaces %+v", set.Namespaces)
	}
	deploy := set.Namespaces[0].Deployments[0]
	if deploy.Name != "api" || deploy.Replicas != 2 || deploy.Ready != 1 || deploy.CPUMillis != 100 || deploy.CPURequestMillis != 1000 || deploy.MemoryRequestBytes != 2*1024*1024*1024 {
		t.Fatalf("deployment %+v", deploy)
	}
	if len(deploy.Pods) != 1 || deploy.Pods[0].Name != "api-0" || !deploy.Pods[0].Ready || deploy.Pods[0].MemoryBytes != 209715200 || deploy.Pods[0].CPURequestMillis != 500 {
		t.Fatalf("pod %+v", deploy.Pods)
	}

	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "secret-kube-body", http.StatusInternalServerError)
	}))
	defer denied.Close()
	broken := &kubeClient{base: denied.URL, tokenPath: path, client: denied.Client()}
	if _, err := broken.Read(context.Background()); err == nil || strings.Contains(err.Error(), "secret-kube-body") {
		t.Fatalf("kubernetes error leaked or was ignored: %v", err)
	}
}

func TestMonitoringSeriesParsesRates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		filter := r.URL.Query().Get("filter")
		switch {
		case strings.Contains(filter, metricCPU):
			_, _ = w.Write([]byte(`{"timeSeries":[{"points":[{"interval":{"endTime":"2026-10-17T12:00:00Z"},"value":{"doubleValue":0.25}},{"interval":{"endTime":"2026-10-17T11:59:00Z"},"value":{"doubleValue":0.5}}]}]}`))
		case strings.Contains(filter, metricMemory):
			_, _ = w.Write([]byte(`{"timeSeries":[{"points":[{"interval":{"endTime":"2026-10-17T12:00:00Z"},"value":{"int64Value":"1048576"}},{"interval":{"endTime":"2026-10-17T11:59:00Z"},"value":{"int64Value":"2097152"}}]}]}`))
		case strings.Contains(filter, "namespace_name=\"postgres\""):
			_, _ = w.Write([]byte(`{"timeSeries":[{"points":[{"interval":{"endTime":"2026-10-17T12:00:00Z"},"value":{"int64Value":"4096"}}]}]}`))
		case strings.Contains(filter, metricVolume):
			_, _ = w.Write([]byte(`{"timeSeries":[{"points":[{"interval":{"endTime":"2026-10-17T12:00:00Z"},"value":{"doubleValue":8192}},{"interval":{"endTime":"2026-10-17T11:59:00Z"},"value":{"doubleValue":4096}}]}]}`))
		default:
			http.Error(w, "secret-monitor-body", http.StatusForbidden)
		}
	}))
	defer srv.Close()
	monitor := &cloudMonitor{project: "aggro-prod", base: srv.URL, client: srv.Client()}
	points, err := monitor.Series(context.Background(), time.Now().Add(-time.Hour), time.Now(), time.Minute)
	if err != nil || len(points) != 2 {
		t.Fatalf("series err=%v points=%d", err, len(points))
	}
	if points[0].CPU != 500 || points[1].CPU != 250 || points[1].Memory != 1048576 || points[1].Disk == nil || *points[1].Disk != 8192 {
		t.Fatalf("points %+v %+v", points[0], points[1])
	}
	used, err := monitor.VolumeUsed(context.Background())
	if err != nil || used == nil || *used != 4096 {
		t.Fatalf("volume %v %v", used, err)
	}
	if math.Abs(float64(points[0].CPU-500)) > 0 {
		t.Fatal("cpu rate was not converted to millis")
	}
}

func TestSampleBucketsAverage(t *testing.T) {
	start := time.Date(2026, 10, 17, 12, 0, 10, 0, time.UTC)
	points := bucketSamples([]sampleRow{
		{at: start, cpu: 100, memory: 10},
		{at: start.Add(20 * time.Second), cpu: 300, memory: 30},
		{at: start.Add(2 * time.Minute), cpu: 50, memory: 5},
	}, time.Minute)
	if len(points) != 2 || points[0].CPU != 200 || points[0].Memory != 20 || points[0].Disk != nil || points[1].CPU != 50 {
		t.Fatalf("buckets %+v", points)
	}
}
