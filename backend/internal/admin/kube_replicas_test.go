package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestControllerReplicaEvidencePreservesNativeUnknownAndZero(t *testing.T) {
	client := testKube(t, func(r *http.Request) string {
		switch {
		case strings.HasSuffix(r.URL.Path, "/deployments"):
			return `{"items":[{"metadata":{"name":"api","uid":"api-uid","generation":5},"spec":{"replicas":1},"status":{"observedGeneration":4,"replicas":2,"readyReplicas":1,"updatedReplicas":1}},{"metadata":{"name":"zero","uid":"zero-uid","generation":1},"spec":{"replicas":0},"status":{"observedGeneration":1,"replicas":0,"readyReplicas":0,"updatedReplicas":0}},{"metadata":{"name":"legacy"}},{"metadata":{"name":"invalid","uid":"invalid-uid","generation":-1},"spec":{"replicas":-1},"status":{"observedGeneration":-1,"replicas":-1}}]}`
		case strings.HasSuffix(r.URL.Path, "/statefulsets"):
			return `{"items":[{"metadata":{"name":"stateful","uid":"stateful-uid","generation":2},"spec":{"replicas":1},"status":{"observedGeneration":2,"replicas":1,"readyReplicas":0,"updatedReplicas":1}}]}`
		case strings.HasSuffix(r.URL.Path, "/daemonsets"):
			return `{"items":[{"metadata":{"name":"daemon","uid":"daemon-uid","generation":3},"status":{"observedGeneration":3,"desiredNumberScheduled":2,"currentNumberScheduled":1,"numberReady":0,"updatedNumberScheduled":1}}]}`
		case strings.HasSuffix(r.URL.Path, "/poolers"):
			return `{"items":[{"metadata":{"name":"api","uid":"independent-pooler-uid","generation":2},"spec":{"cluster":{"name":"db"},"instances":1}},{"metadata":{"name":"zero-pooler","uid":"zero-pooler-uid"},"spec":{"instances":0}},{"metadata":{"name":"unknown-pooler"}}]}`
		default:
			return `{"items":[]}`
		}
	})
	data, _, _, _, err := collectKubernetesNamespace(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	find := func(name string) Workload {
		for _, w := range data.Workloads {
			if w.Name == name {
				return w
			}
		}
		t.Fatalf("missing owner %s", name)
		return Workload{}
	}
	api := find("api")
	if api.UID != "api-uid" || api.DesiredReplicas == nil || *api.DesiredReplicas != 1 || api.ObservedReplicas == nil || *api.ObservedReplicas != 2 || api.ReadyReplicas == nil || *api.ReadyReplicas != 1 || api.UpdatedReplicas == nil || *api.UpdatedReplicas != 1 || api.GenerationCurrent == nil || *api.GenerationCurrent {
		t.Fatalf("lost pending native API fields: %+v", api)
	}
	zero := find("zero")
	if zero.DesiredReplicas == nil || *zero.DesiredReplicas != 0 || zero.ObservedReplicas == nil || *zero.ObservedReplicas != 0 || zero.ReadyReplicas == nil || *zero.ReadyReplicas != 0 || zero.GenerationCurrent == nil || !*zero.GenerationCurrent {
		t.Fatalf("actual zero lost: %+v", zero)
	}
	for _, name := range []string{"legacy", "invalid"} {
		w := find(name)
		if w.DesiredReplicas != nil || w.ObservedReplicas != nil || w.GenerationCurrent != nil {
			t.Fatalf("invented legacy/invalid replicas %+v", w)
		}
	}
	if w := find("stateful"); w.GenerationCurrent == nil || !*w.GenerationCurrent || w.ReadyReplicas == nil || *w.ReadyReplicas != 0 {
		t.Fatalf("stateful native fields lost %+v", w)
	}
	if w := find("daemon"); w.DesiredReplicas == nil || *w.DesiredReplicas != 2 || w.ObservedReplicas == nil || *w.ObservedReplicas != 1 || w.ReadyReplicas == nil || *w.ReadyReplicas != 0 {
		t.Fatalf("daemon native fields lost %+v", w)
	}
	if len(data.Workloads) != 6 || len(data.Poolers) != 3 || data.PoolersStatus != "ok" {
		t.Fatalf("pooler owners changed workloads or coverage: %+v", data)
	}
	if data.Poolers[0].UID != "independent-pooler-uid" || data.Poolers[0].DesiredInstances == nil || *data.Poolers[0].DesiredInstances != 1 || data.Poolers[1].DesiredInstances == nil || *data.Poolers[1].DesiredInstances != 0 || data.Poolers[2].DesiredInstances != nil {
		t.Fatalf("pooler config evidence lost %+v", data.Poolers)
	}
	if api.Pods != 0 || api.Ready != 0 || api.CPUCores != nil || api.MemoryBytes != nil {
		t.Fatal("Pooler config invented workload readiness/resources")
	}
	raw, _ := json.Marshal(data.Poolers)
	if strings.Contains(string(raw), "ready") || strings.Contains(string(raw), "cpu") {
		t.Fatal("Pooler owners must not carry inferred readiness or totals")
	}
}

func TestControllerMissingGenerationAndUnsupportedReplicaKindsRemainUnknown(t *testing.T) {
	for _, raw := range []string{`{"metadata":{"uid":"id","generation":1},"spec":{"replicas":1}}`, `{"metadata":{"generation":1},"status":{"observedGeneration":1}}`, `{"metadata":{"uid":"id","generation":0},"status":{"observedGeneration":0}}`} {
		var object kubeObject
		if err := json.Unmarshal([]byte(raw), &object); err != nil {
			t.Fatal(err)
		}
		w := Workload{Kind: "Deployment"}
		controllerReplicaEvidence(&w, object)
		if w.GenerationCurrent != nil {
			t.Fatal("missing or invalid identity/generation became current", w)
		}
	}
	var object kubeObject
	if err := json.Unmarshal([]byte(`{"spec":{"replicas":1},"status":{"replicas":1}}`), &object); err != nil {
		t.Fatal(err)
	}
	w := Workload{Kind: "Job"}
	controllerReplicaEvidence(&w, object)
	if w.DesiredReplicas != nil || w.ObservedReplicas != nil {
		t.Fatal("Job parallelism/replicas inferred", w)
	}
}

func TestPoolerOwnerReadFailuresStayUnknownAndNeverEmptySuccess(t *testing.T) {
	for _, deny := range []bool{false, true} {
		t.Run(map[bool]string{false: "observed-empty", true: "denied"}[deny], func(t *testing.T) {
			client := testKube(t, func(*http.Request) string { return `{"items":[]}` })
			base := client.http.Transport
			client.http.Transport = kubeRoundTrip(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/poolers") && deny {
					return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(`{"error":"private"}`)), Header: make(http.Header)}, nil
				}
				return base.RoundTrip(r)
			})
			data, _, status, reason, err := collectKubernetesNamespace(context.Background(), client)
			if err != nil {
				t.Fatal(err)
			}
			if deny {
				if data.Poolers != nil || data.PoolersStatus != "unavailable" || status != "partial" || !strings.Contains(reason, "Pooler owner inventory unavailable") {
					t.Fatalf("denial became empty success %+v %s %s", data, status, reason)
				}
			} else if data.Poolers == nil || len(data.Poolers) != 0 || data.PoolersStatus != "ok" {
				t.Fatal("observed empty pooler inventory lost", data)
			}
		})
	}
}
