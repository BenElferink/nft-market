package capacity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	monitoring "google.golang.org/api/monitoring/v3"
	"google.golang.org/api/option"
	run "google.golang.org/api/run/v2"
	sqladmin "google.golang.org/api/sqladmin/v1beta4"
)

func googleTestPlatform(ctx context.Context, client *http.Client, endpoint string) (*GooglePlatform, error) {
	opt := []option.ClientOption{option.WithHTTPClient(client), option.WithEndpoint(endpoint)}
	r, err := run.NewService(ctx, opt...)
	if err != nil {
		return nil, err
	}
	s, err := sqladmin.NewService(ctx, opt...)
	if err != nil {
		return nil, err
	}
	m, err := monitoring.NewService(ctx, opt...)
	if err != nil {
		return nil, err
	}
	return &GooglePlatform{run: r, sql: s, monitor: m, allowMutations: true, now: time.Now}, nil
}

func nativeFixture(t Target) (*run.GoogleCloudRunV2WorkerPool, *sqladmin.DatabaseInstance) {
	w := &run.GoogleCloudRunV2WorkerPool{Name: t.WorkerName(), Uid: t.WorkerUID, Etag: "etag-1", LatestReadyRevision: t.WorkerRevision, LatestCreatedRevision: t.WorkerRevision, Generation: 1, ObservedGeneration: 1, TerminalCondition: &run.GoogleCloudRunV2Condition{State: "CONDITION_SUCCEEDED"}, Template: &run.GoogleCloudRunV2WorkerPoolRevisionTemplate{}, Scaling: &run.GoogleCloudRunV2WorkerPoolScaling{ManualInstanceCount: 1}, Annotations: map[string]string{"owner-note": "preserved"}}
	s := &sqladmin.DatabaseInstance{Name: t.SQLInstance, Project: t.Project, Region: t.Region, ConnectionName: t.SQLConnectionName, CreateTime: t.SQLCreateTime, DatabaseVersion: "POSTGRES_16", State: "RUNNABLE", Settings: &sqladmin.Settings{SettingsVersion: 1, Tier: string(Launch), Edition: "ENTERPRISE", AvailabilityType: "ZONAL", ActivationPolicy: "ALWAYS", DataDiskSizeGb: 100, StorageAutoResize: ptr(true), StorageAutoResizeLimit: 500, IpConfiguration: &sqladmin.IpConfiguration{PrivateNetwork: "projects/aggro-example/global/networks/aggro-private"}, UserLabels: map[string]string{"owner-note": "preserved"}}}
	return w, s
}

func TestNativeStorageDriftRefusesObservationAndMutation(t *testing.T) {
	for _, mode := range []string{"allocation-501", "auto-grow-limit-499", "auto-grow-limit-501"} {
		t.Run(mode, func(t *testing.T) {
			target := fixtureTarget()
			w, s := nativeFixture(target)
			s.Settings.BackupConfiguration = &sqladmin.BackupConfiguration{Enabled: true, PointInTimeRecoveryEnabled: true, TransactionLogRetentionDays: 7}
			switch mode {
			case "allocation-501":
				s.Settings.DataDiskSizeGb = 501
			case "auto-grow-limit-499":
				s.Settings.StorageAutoResizeLimit = 499
			case "auto-grow-limit-501":
				s.Settings.StorageAutoResizeLimit = 501
			}
			before := string(marshal([]any{w, s}))
			mutations := 0
			srv := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					mutations++
					t.Errorf("storage refusal attempted %s %s", r.Method, r.URL.Path)
					http.Error(out, "mutation forbidden", http.StatusBadRequest)
					return
				}
				switch {
				case strings.Contains(r.URL.Path, "/workerPools/"):
					_ = json.NewEncoder(out).Encode(w)
				case strings.Contains(r.URL.Path, "/instances/"):
					_ = json.NewEncoder(out).Encode(s)
				default:
					t.Errorf("storage refusal queried unrelated evidence %s", r.URL.Path)
					http.Error(out, "unexpected", http.StatusBadRequest)
				}
			}))
			defer srv.Close()
			p, err := googleTestPlatform(context.Background(), srv.Client(), srv.URL+"/")
			if err != nil {
				t.Fatal(err)
			}
			_, err = p.Observe(context.Background(), target)
			var gap *EvidenceError
			if !errors.As(err, &gap) || gap.Code != "sql_target_identity_or_profile_mismatch" {
				t.Fatal("storage drift did not produce an explicit evidence refusal", err)
			}
			_, observation, _ := fixture(time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC))
			for _, action := range []string{"worker", "sql"} {
				desired := Profile{2, Launch}
				if action == "sql" {
					desired = Profile{1, Medium}
				}
				i := Intent{ID: strings.Repeat("a", 32), Action: action, Before: observation, Desired: desired}
				if op, err := p.Apply(context.Background(), target, i); !errors.Is(err, ErrRejected) || op != "" {
					t.Fatal("storage drift admitted capacity mutation", action, op, err)
				}
			}
			if mutations != 0 || before != string(marshal([]any{w, s})) {
				t.Fatal("storage refusal changed current capacity, storage or backups", mutations)
			}
		})
	}
}

func TestNativeAdaptersNarrowMutationsCASAndTargetRevalidation(t *testing.T) {
	for _, action := range []string{"worker", "sql"} {
		t.Run(action, func(t *testing.T) {
			target := fixtureTarget()
			w, s := nativeFixture(target)
			now := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
			_, o, _ := fixture(now)
			desired := Profile{2, Launch}
			if action == "sql" {
				desired = Profile{1, Medium}
			}
			i := Intent{ID: strings.Repeat("a", 32), Action: action, Before: o, Desired: desired}
			patches := 0
			srv := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
				out.Header().Set("Content-Type", "application/json")
				switch {
				case r.Method == "GET" && strings.Contains(r.URL.Path, "/workerPools/"):
					_ = json.NewEncoder(out).Encode(w)
				case r.Method == "GET" && strings.Contains(r.URL.Path, "/instances/"):
					_ = json.NewEncoder(out).Encode(s)
				case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/operations"):
					_ = json.NewEncoder(out).Encode(map[string]any{"items": []any{}})
				case r.Method == "PATCH":
					patches++
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					if action == "worker" {
						if r.URL.Query().Get("updateMask") != "scaling.manualInstanceCount,annotations" || body["etag"] != "etag-1" || len(body) != 4 {
							t.Errorf("broad worker request: %v %v", r.URL, body)
						}
						a := body["annotations"].(map[string]any)
						if a["owner-note"] != "preserved" || a[intentAnnotation] != i.ID {
							t.Error(a)
						}
						_ = json.NewEncoder(out).Encode(map[string]any{"name": "projects/aggro-example/locations/us-central1/operations/worker-fixture"})
					} else {
						settings := body["settings"].(map[string]any)
						if len(body) != 1 || len(settings) != 3 || settings["tier"] != string(Medium) || settings["settingsVersion"] != "1" {
							t.Errorf("broad SQL request: %v", body)
						}
						labels := settings["userLabels"].(map[string]any)
						if labels["owner-note"] != "preserved" || labels[intentLabel] != i.ID {
							t.Error(labels)
						}
						_ = json.NewEncoder(out).Encode(map[string]any{"name": "sql-fixture", "targetProject": target.Project, "targetId": target.SQLInstance})
					}
				default:
					t.Errorf("unexpected native request %s %s", r.Method, r.URL.Path)
					http.Error(out, "unexpected", 400)
				}
			}))
			defer srv.Close()
			p, err := googleTestPlatform(context.Background(), srv.Client(), srv.URL+"/")
			if err != nil {
				t.Fatal(err)
			}
			op, err := p.Apply(context.Background(), target, i)
			if err != nil || op == "" || patches != 1 {
				t.Fatal(op, err, patches)
			}
			w.Etag = "concurrent-change"
			if _, err = p.Apply(context.Background(), target, i); !errors.Is(err, ErrConflict) || patches != 1 {
				t.Fatal("CAS bypass", err, patches)
			}
			w.Uid = "recreated-resource"
			if _, err = p.Apply(context.Background(), target, i); !errors.Is(err, ErrRejected) || patches != 1 {
				t.Fatal("identity bypass", err, patches)
			}
			p.allowMutations = false
			if _, err = p.Apply(context.Background(), target, i); !errors.Is(err, ErrRejected) || patches != 1 {
				t.Fatal("disarmed platform mutated", err)
			}
		})
	}
}

func TestNativeAmbiguousSQLReconcileRequiresMatchingMarkerAndOperationOwner(t *testing.T) {
	target := fixtureTarget()
	w, s := nativeFixture(target)
	now := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
	_, o, _ := fixture(now)
	i := Intent{ID: strings.Repeat("b", 32), Action: "sql", Before: o, Desired: Profile{1, Medium}}
	op := &sqladmin.Operation{TargetProject: target.Project, TargetId: target.SQLInstance, OperationType: "UPDATE", User: "aggro-controller@aggro-example.iam.gserviceaccount.com", Status: "PENDING"}
	patches := 0
	srv := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			patches++
			t.Error("reconciliation mutated platform")
		}
		out.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/workerPools/"):
			_ = json.NewEncoder(out).Encode(w)
		case strings.Contains(r.URL.Path, "/instances/"):
			_ = json.NewEncoder(out).Encode(s)
		case strings.HasSuffix(r.URL.Path, "/operations"):
			_ = json.NewEncoder(out).Encode(map[string]any{"items": []any{}})
		case strings.Contains(r.URL.Path, "/operations/"):
			_ = json.NewEncoder(out).Encode(op)
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer srv.Close()
	p, err := googleTestPlatform(context.Background(), srv.Client(), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	p.controllerIdentity = op.User
	got, err := p.Reconcile(context.Background(), target, i)
	if err != nil || !got.Ambiguous {
		t.Fatal(got, err)
	}
	s.Settings.Tier = string(Medium)
	s.Settings.UserLabels[intentLabel] = i.ID
	got, err = p.Reconcile(context.Background(), target, i)
	if err != nil || !got.Done || got.Failed {
		t.Fatal(got, err)
	}
	i.Operation = "operation-fixture"
	got, err = p.Reconcile(context.Background(), target, i)
	if err != nil || got.Done || got.Ambiguous {
		t.Fatal(got, err)
	}
	op.User = "wrong@aggro-example.iam.gserviceaccount.com"
	got, err = p.Reconcile(context.Background(), target, i)
	if err != nil || !got.Ambiguous {
		t.Fatal(got, err)
	}
	op.User = p.controllerIdentity
	op.Status = "DONE"
	got, err = p.Reconcile(context.Background(), target, i)
	if err != nil || !got.Done || got.Failed {
		t.Fatal(got, err)
	}
	s.Settings.UserLabels[intentLabel] = "different-intent"
	got, err = p.Reconcile(context.Background(), target, i)
	if err != nil || !got.Ambiguous {
		t.Fatal(got, err)
	}
	if patches != 0 {
		t.Fatal(patches)
	}
}

func TestNativeCPUFilterAndUnknownValueFailClosed(t *testing.T) {
	for _, resource := range []string{"cloud_run_worker_pool", "cloudsql_database"} {
		t.Run(resource, func(t *testing.T) {
			now := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
			unknown, wrongTarget := false, false
			utilization := 0.71
			metric, kind, valueType := "cloudsql.googleapis.com/database/cpu/utilization", "GAUGE", "DOUBLE"
			if resource == "cloud_run_worker_pool" {
				metric, kind, valueType = "run.googleapis.com/container/cpu/utilizations", "DELTA", "DISTRIBUTION"
			}
			labels := map[string]string{"project_id": "aggro-example"}
			srv := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
				filter := r.URL.Query().Get("filter")
				if !strings.Contains(filter, `metric.type="`+metric+`"`) || !strings.Contains(filter, `resource.type="`+resource+`"`) || !strings.Contains(filter, `resource.labels.project_id="aggro-example"`) || r.URL.Query().Get("aggregation.perSeriesAligner") != "" || r.URL.Query().Get("aggregation.alignmentPeriod") != "" || r.URL.Query().Get("view") != "FULL" || r.URL.Query().Get("pageSize") != "1000" {
					t.Error(r.URL)
				}
				value := map[string]any{"doubleValue": utilization}
				if resource == "cloud_run_worker_pool" {
					value = map[string]any{"distributionValue": map[string]any{"mean": utilization, "count": "2"}}
				}
				if unknown {
					value = map[string]any{}
				}
				returnedLabels := map[string]string{"project_id": "aggro-example"}
				if wrongTarget {
					returnedLabels["project_id"] = "wrong-project"
				}
				_ = json.NewEncoder(out).Encode(map[string]any{"timeSeries": []any{map[string]any{"metric": map[string]string{"type": metric}, "resource": map[string]any{"type": resource, "labels": returnedLabels}, "metricKind": kind, "valueType": valueType, "points": []any{map[string]any{"interval": map[string]string{"endTime": now.Format(time.RFC3339)}, "value": value}}}}})
			}))
			defer srv.Close()
			p, err := googleTestPlatform(context.Background(), srv.Client(), srv.URL+"/")
			if err != nil {
				t.Fatal(err)
			}
			p.now = func() time.Time { return now }
			v, at, err := p.cpu(context.Background(), "aggro-example", metric, resource, labels)
			if err != nil || v != 71 || at != now {
				t.Fatal(v, at, err)
			}
			utilization = 1.25
			v, _, err = p.cpu(context.Background(), "aggro-example", metric, resource, labels)
			if resource == "cloudsql_database" {
				if err != nil || v != 125 {
					t.Fatal("valid SQL overload was discarded", v, err)
				}
			} else if err == nil {
				t.Fatal("out-of-range worker value accepted")
			}
			utilization = 0.71
			unknown = true
			if _, _, err = p.cpu(context.Background(), "aggro-example", metric, resource, labels); err == nil {
				t.Fatal("unknown CPU became zero")
			}
			unknown = false
			wrongTarget = true
			if _, _, err = p.cpu(context.Background(), "aggro-example", metric, resource, labels); err == nil {
				t.Fatal("wrong target metric accepted")
			}
		})
	}
}

func TestNativeWorkerOperationUsesWorkerPoolAnyIdentity(t *testing.T) {
	for _, mode := range []string{"pending", "succeeded", "failed", "wrong-name", "wrong-uid", "wrong-type", "generic-target", "wrong-operation", "missing-marker"} {
		t.Run(mode, func(t *testing.T) {
			target := fixtureTarget()
			w, s := nativeFixture(target)
			_, before, _ := fixture(time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC))
			i := Intent{ID: strings.Repeat("b", 32), Action: "worker", Before: before, Desired: Profile{2, Launch}, Operation: "projects/aggro-example/locations/us-central1/operations/worker-op"}
			w.Scaling.ManualInstanceCount = 2
			w.Annotations[intentAnnotation] = i.ID
			metadata := map[string]string{"@type": "type.googleapis.com/google.cloud.run.v2.WorkerPool", "name": target.WorkerName(), "uid": target.WorkerUID}
			op := map[string]any{"name": i.Operation, "done": true, "metadata": metadata, "response": w}
			switch mode {
			case "pending":
				op["done"] = false
				delete(op, "response")
			case "failed":
				op["error"] = map[string]any{"code": 13, "message": "redacted fixture failure"}
				delete(op, "response")
				w.Scaling.ManualInstanceCount = 1
			case "wrong-name":
				metadata["name"] += "-other"
			case "wrong-uid":
				metadata["uid"] = "recreated-worker"
			case "wrong-type":
				metadata["@type"] = "type.googleapis.com/google.cloud.run.v2.Service"
			case "generic-target":
				op["metadata"] = map[string]string{"target": target.WorkerName()}
			case "wrong-operation":
				op["name"] = i.Operation + "-different"
			case "missing-marker":
				delete(w.Annotations, intentAnnotation)
			}
			mutations := 0
			srv := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					mutations++
					t.Error("reconcile mutated native API")
				}
				switch {
				case strings.Contains(r.URL.Path, "/workerPools/"):
					_ = json.NewEncoder(out).Encode(w)
				case strings.Contains(r.URL.Path, "/instances/"):
					_ = json.NewEncoder(out).Encode(s)
				case strings.Contains(r.URL.Path, "/operations/"):
					_ = json.NewEncoder(out).Encode(op)
				default:
					t.Error(r.URL.Path)
				}
			}))
			defer srv.Close()
			p, err := googleTestPlatform(context.Background(), srv.Client(), srv.URL+"/")
			if err != nil {
				t.Fatal(err)
			}
			got, err := p.Reconcile(context.Background(), target, i)
			if err != nil || mutations != 0 {
				t.Fatal(got, err, mutations)
			}
			switch mode {
			case "pending":
				if got.Done || got.Ambiguous {
					t.Fatal(got)
				}
			case "succeeded", "failed":
				if !got.Done || got.Ambiguous || got.Failed != (mode == "failed") || got.Profile == nil {
					t.Fatal(got)
				}
			default:
				if !got.Ambiguous || got.Done {
					t.Fatal("conflicting native identity accepted", got)
				}
			}
		})
	}
}

func TestNativeSQLOperationsPaginationIsBoundedAndChecksLaterActiveRows(t *testing.T) {
	for _, mode := range []string{"completed-over-100", "pending-second-page", "wrong-target", "unknown-status", "cycle", "bound"} {
		t.Run(mode, func(t *testing.T) {
			target := fixtureTarget()
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "GET" || r.URL.Query().Get("instance") != target.SQLInstance || r.URL.Query().Get("location") != target.Region || r.URL.Query().Get("maxResults") != "1000" {
					t.Error(r.URL)
				}
				items := []any{}
				for n := 0; n < 100; n++ {
					items = append(items, map[string]string{"targetProject": target.Project, "targetId": target.SQLInstance, "status": "DONE"})
				}
				next := ""
				if calls == 1 {
					next = "page-2"
				}
				switch mode {
				case "pending-second-page":
					if calls == 2 {
						items = append(items, map[string]string{"targetProject": target.Project, "targetId": target.SQLInstance, "status": "PENDING"})
					}
				case "wrong-target":
					items = []any{map[string]string{"targetProject": target.Project, "targetId": "wrong-target", "status": "DONE"}}
				case "unknown-status":
					items = []any{map[string]string{"targetProject": target.Project, "targetId": target.SQLInstance, "status": "UNKNOWN"}}
				case "cycle":
					next = "page-2"
				case "bound":
					next = fmt.Sprintf("page-%d", calls+1)
				}
				_ = json.NewEncoder(out).Encode(map[string]any{"items": items, "nextPageToken": next})
			}))
			defer srv.Close()
			p, err := googleTestPlatform(context.Background(), srv.Client(), srv.URL+"/")
			if err != nil {
				t.Fatal(err)
			}
			idle, err := p.sqlIdle(context.Background(), target)
			switch mode {
			case "completed-over-100":
				if err != nil || !idle || calls != 2 {
					t.Fatal(idle, calls, err)
				}
			case "pending-second-page":
				if err != nil || idle || calls != 2 {
					t.Fatal(idle, calls, err)
				}
			default:
				if err == nil || idle || calls > 10 {
					t.Fatal(idle, calls, err)
				}
			}
		})
	}
}
