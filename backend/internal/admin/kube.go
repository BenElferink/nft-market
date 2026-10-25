package admin

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const serviceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount/"

var kubeName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

type kubeClient struct {
	base, namespace, tokenFile string
	namespaces                 []string
	http                       *http.Client
}
type kubeObject struct {
	Metadata struct {
		UID             string            `json:"uid"`
		Generation      *int64            `json:"generation"`
		Name            string            `json:"name"`
		Namespace       string            `json:"namespace"`
		Labels          map[string]string `json:"labels"`
		OwnerReferences []struct {
			Kind       string `json:"kind"`
			Name       string `json:"name"`
			Controller *bool  `json:"controller"`
		} `json:"ownerReferences"`
	} `json:"metadata"`
	Spec struct {
		Replicas   *int32 `json:"replicas"`
		Instances  *int32 `json:"instances"`
		Schedule   string `json:"schedule"`
		Suspend    bool   `json:"suspend"`
		NodeName   string `json:"nodeName"`
		Containers []struct {
			Name      string `json:"name"`
			Image     string `json:"image"`
			Resources struct {
				Requests map[string]string `json:"requests"`
				Limits   map[string]string `json:"limits"`
			} `json:"resources"`
		} `json:"containers"`
		StorageClassName string `json:"storageClassName"`
		Resources        struct {
			Requests map[string]string `json:"requests"`
		} `json:"resources"`
		Cluster struct {
			Name string `json:"name"`
		} `json:"cluster"`
	} `json:"spec"`
	Status struct {
		ObservedGeneration     *int64            `json:"observedGeneration"`
		Replicas               *int32            `json:"replicas"`
		ReadyReplicas          *int32            `json:"readyReplicas"`
		UpdatedReplicas        *int32            `json:"updatedReplicas"`
		DesiredNumberScheduled *int32            `json:"desiredNumberScheduled"`
		CurrentNumberScheduled *int32            `json:"currentNumberScheduled"`
		NumberReady            *int32            `json:"numberReady"`
		UpdatedNumberScheduled *int32            `json:"updatedNumberScheduled"`
		Phase                  string            `json:"phase"`
		Reason                 string            `json:"reason"`
		PodIP                  string            `json:"podIP"`
		Capacity               map[string]string `json:"capacity"`
		Allocatable            map[string]string `json:"allocatable"`
		Conditions             []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
			Reason string `json:"reason"`
		} `json:"conditions"`
		StartedAt            *time.Time `json:"startedAt"`
		StoppedAt            *time.Time `json:"stoppedAt"`
		LastScheduleTime     *time.Time `json:"lastScheduleTime"`
		LastSuccessfulBackup *time.Time `json:"lastSuccessfulBackup"`
		LastFailedBackup     *time.Time `json:"lastFailedBackup"`
		ContainerStatuses    []struct {
			Name                 string `json:"name"`
			ImageID              string `json:"imageID"`
			LastTerminationState struct {
				Terminated *struct {
					Reason string `json:"reason"`
				} `json:"terminated"`
			} `json:"lastState"`
			Ready        bool `json:"ready"`
			RestartCount int  `json:"restartCount"`
			State        struct {
				Waiting *struct {
					Reason string `json:"reason"`
				} `json:"waiting"`
				Terminated *struct {
					Reason string `json:"reason"`
				} `json:"terminated"`
			} `json:"state"`
		} `json:"containerStatuses"`
	} `json:"status"`
	Usage      map[string]string `json:"usage"`
	Timestamp  *time.Time        `json:"timestamp"`
	Window     string            `json:"window"`
	Containers []struct {
		Name  string            `json:"name"`
		Usage map[string]string `json:"usage"`
	} `json:"containers"`
	Type           string     `json:"type"`
	Reason         string     `json:"reason"`
	Count          int        `json:"count"`
	LastTimestamp  *time.Time `json:"lastTimestamp"`
	InvolvedObject struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"involvedObject"`
}
type exporterTarget struct{ pod, ip string }

func newKubeClient() (*kubeClient, error) {
	host := os.Getenv("KUBERNETES_SERVICE_HOST")
	port := os.Getenv("KUBERNETES_SERVICE_PORT_HTTPS")
	if port == "" {
		port = "443"
	}
	if host == "" {
		return nil, errors.New("Kubernetes in-cluster endpoint is unavailable")
	}
	if net.ParseIP(host) == nil {
		return nil, errors.New("Kubernetes service host must be an IP")
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return nil, errors.New("invalid Kubernetes service port")
	}
	ns, err := os.ReadFile(serviceAccountDir + "namespace")
	if err != nil {
		return nil, errors.New("Kubernetes namespace is unavailable")
	}
	namespace := strings.TrimSpace(string(ns))
	if !kubeName.MatchString(namespace) || len(namespace) > 63 {
		return nil, errors.New("invalid namespace")
	}
	ca, err := os.ReadFile(serviceAccountDir + "ca.crt")
	if err != nil {
		return nil, errors.New("Kubernetes CA is unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid Kubernetes CA")
	}
	namespaces := []string{namespace}
	if configured := os.Getenv("CONSOLE_NAMESPACES"); configured != "" {
		namespaces = strings.Split(configured, ",")
	}
	if len(namespaces) > 8 {
		return nil, errors.New("namespace cardinality exceeds bound")
	}
	seen := map[string]bool{}
	for _, ns := range namespaces {
		if !kubeName.MatchString(ns) || len(ns) > 63 || seen[ns] {
			return nil, errors.New("invalid namespace allowlist")
		}
		seen[ns] = true
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}, Proxy: nil, DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext, ResponseHeaderTimeout: 4 * time.Second, MaxIdleConns: 8, MaxIdleConnsPerHost: 4}
	return &kubeClient{base: "https://" + net.JoinHostPort(host, port), namespace: namespace, namespaces: namespaces, tokenFile: serviceAccountDir + "token", http: &http.Client{Transport: transport, Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirects are refused") }}}, nil
}
func (c *kubeClient) endpoint(resource string) (string, error) {
	ns := url.PathEscape(c.namespace)
	switch resource {
	case "nodes":
		return "/api/v1/nodes", nil
	case "nodeMetrics":
		return "/apis/metrics.k8s.io/v1beta1/nodes", nil
	case "pods", "persistentvolumeclaims", "events":
		return "/api/v1/namespaces/" + ns + "/" + resource, nil
	case "replicasets", "deployments", "statefulsets", "daemonsets":
		return "/apis/apps/v1/namespaces/" + ns + "/" + resource, nil
	case "jobs":
		return "/apis/batch/v1/namespaces/" + ns + "/jobs", nil
	case "metrics":
		return "/apis/metrics.k8s.io/v1beta1/namespaces/" + ns + "/pods", nil
	case "backups", "scheduledbackups", "clusters", "poolers":
		return "/apis/postgresql.cnpg.io/v1/namespaces/" + ns + "/" + resource, nil
	}
	return "", errors.New("unsupported Kubernetes resource")
}
func (c *kubeClient) list(ctx context.Context, resource string) ([]kubeObject, error) {
	path, err := c.endpoint(resource)
	if err != nil {
		return nil, err
	}
	out := []kubeObject{}
	continuation := ""
	for page := 0; page < 20; page++ {
		values := url.Values{"limit": {"100"}}
		if continuation != "" {
			values.Set("continue", continuation)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path+"?"+values.Encode(), nil)
		if err != nil {
			return nil, err
		}
		token, err := os.ReadFile(c.tokenFile)
		if err != nil {
			return nil, errors.New("Kubernetes token is unavailable")
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		response, err := c.http.Do(req)
		if err != nil {
			return nil, errors.New("Kubernetes request failed")
		}
		raw, readErr := io.ReadAll(io.LimitReader(response.Body, (4<<20)+1))
		response.Body.Close()
		if response.StatusCode != 200 {
			return nil, fmt.Errorf("Kubernetes resource %s returned HTTP %d", resource, response.StatusCode)
		}
		if readErr != nil || len(raw) > 4<<20 {
			return nil, errors.New("Kubernetes response exceeds bound")
		}
		var result struct {
			Metadata struct {
				Continue string `json:"continue"`
			} `json:"metadata"`
			Items []kubeObject `json:"items"`
		}
		if err = json.Unmarshal(raw, &result); err != nil {
			return nil, errors.New("invalid Kubernetes response")
		}
		if len(out)+len(result.Items) > 2000 {
			return nil, errors.New("Kubernetes resource cardinality exceeds bound")
		}
		out = append(out, result.Items...)
		continuation = result.Metadata.Continue
		if continuation == "" {
			return out, nil
		}
		if len(continuation) > 8192 {
			return nil, errors.New("Kubernetes continuation exceeds bound")
		}
	}
	return nil, errors.New("Kubernetes pagination exceeds bound")
}
func owner(object kubeObject) (string, string) {
	for _, o := range object.Metadata.OwnerReferences {
		if o.Controller != nil && *o.Controller {
			return o.Kind, o.Name
		}
	}
	if len(object.Metadata.OwnerReferences) > 0 {
		o := object.Metadata.OwnerReferences[0]
		return o.Kind, o.Name
	}
	return "Pod", object.Metadata.Name
}

var quantityPattern = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)([a-zA-Z]*)$`)

func quantity(value string, cpu bool) *float64 {
	parts := quantityPattern.FindStringSubmatch(value)
	if parts == nil {
		return nil
	}
	number, err := strconv.ParseFloat(parts[1], 64)
	if err != nil {
		return nil
	}
	multiplier := 1.0
	switch parts[2] {
	case "":
	case "n":
		multiplier = 1e-9
	case "u":
		multiplier = 1e-6
	case "m":
		multiplier = 1e-3
	case "k", "K":
		multiplier = 1e3
	case "M":
		multiplier = 1e6
	case "G":
		multiplier = 1e9
	case "T":
		multiplier = 1e12
	case "P":
		multiplier = 1e15
	case "E":
		multiplier = 1e18
	case "Ki":
		multiplier = 1024
	case "Mi":
		multiplier = 1024 * 1024
	case "Gi":
		multiplier = 1024 * 1024 * 1024
	case "Ti":
		multiplier = math.Pow(1024, 4)
	case "Pi":
		multiplier = math.Pow(1024, 5)
	case "Ei":
		multiplier = math.Pow(1024, 6)
	default:
		return nil
	}
	if cpu && strings.HasSuffix(parts[2], "i") {
		return nil
	}
	number *= multiplier
	if math.IsNaN(number) || math.IsInf(number, 0) || number < 0 {
		return nil
	}
	return &number
}
func sumPointers(values []*float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	sum := 0.0
	for _, v := range values {
		if v == nil {
			return nil
		}
		sum += *v
	}
	return &sum
}
func addWorkloadResources(w *Workload, containers []Container) {
	cpu, mem, cr, cl, mr, ml := []*float64{}, []*float64{}, []*float64{}, []*float64{}, []*float64{}, []*float64{}
	for _, c := range containers {
		cpu = append(cpu, c.CPUCores)
		mem = append(mem, c.MemoryBytes)
		cr = append(cr, c.CPURequestCores)
		cl = append(cl, c.CPULimitCores)
		mr = append(mr, c.MemoryRequestBytes)
		ml = append(ml, c.MemoryLimitBytes)
	}
	add := func(old *float64, values []*float64) *float64 {
		v := sumPointers(values)
		if w.Pods == 1 {
			return v
		}
		if v == nil || old == nil {
			return nil
		}
		n := *old + *v
		return &n
	}
	w.CPUCores = add(w.CPUCores, cpu)
	w.MemoryBytes = add(w.MemoryBytes, mem)
	w.CPURequestCores = add(w.CPURequestCores, cr)
	w.CPULimitCores = add(w.CPULimitCores, cl)
	w.MemoryRequestBytes = add(w.MemoryRequestBytes, mr)
	w.MemoryLimitBytes = add(w.MemoryLimitBytes, ml)
}
func nonnegativeReplicas(value *int32) *int32 {
	if value == nil || *value < 0 {
		return nil
	}
	return value
}
func nonnegativeGeneration(value *int64) *int64 {
	if value == nil || *value < 0 {
		return nil
	}
	return value
}
func controllerReplicaEvidence(w *Workload, controller kubeObject) {
	w.UID = controller.Metadata.UID
	w.Generation = nonnegativeGeneration(controller.Metadata.Generation)
	w.ObservedGeneration = nonnegativeGeneration(controller.Status.ObservedGeneration)
	if w.UID != "" && w.Generation != nil && *w.Generation > 0 && w.ObservedGeneration != nil {
		current := *w.Generation == *w.ObservedGeneration
		w.GenerationCurrent = &current
	}
	switch w.Kind {
	case "Deployment", "StatefulSet":
		w.DesiredReplicas = nonnegativeReplicas(controller.Spec.Replicas)
		w.ObservedReplicas = nonnegativeReplicas(controller.Status.Replicas)
		w.ReadyReplicas = nonnegativeReplicas(controller.Status.ReadyReplicas)
		w.UpdatedReplicas = nonnegativeReplicas(controller.Status.UpdatedReplicas)
	case "DaemonSet":
		w.DesiredReplicas = nonnegativeReplicas(controller.Status.DesiredNumberScheduled)
		w.ObservedReplicas = nonnegativeReplicas(controller.Status.CurrentNumberScheduled)
		w.ReadyReplicas = nonnegativeReplicas(controller.Status.NumberReady)
		w.UpdatedReplicas = nonnegativeReplicas(controller.Status.UpdatedNumberScheduled)
	}
}
func collectKubernetesNamespace(ctx context.Context, c *kubeClient) (KubernetesData, []exporterTarget, string, string, error) {
	out := KubernetesData{Workloads: []Workload{}, Pods: []Pod{}, Nodes: []map[string]any{}, NodesStatus: "unsupported: namespaced collection does not grant cluster node access", PVCs: []PVC{}, Events: []Event{}}
	pods, err := c.list(ctx, "pods")
	if err != nil {
		return out, nil, "unavailable", "Kubernetes pods could not be observed", err
	}
	rs, rsErr := c.list(ctx, "replicasets")
	metrics, metricErr := c.list(ctx, "metrics")
	pvcs, pvcErr := c.list(ctx, "persistentvolumeclaims")
	events, eventErr := c.list(ctx, "events")
	owners := map[string][2]string{}
	for _, r := range rs {
		k, n := owner(r)
		if k != "Pod" {
			owners[r.Metadata.Name] = [2]string{k, n}
		}
	}
	metricsByPod := map[string]kubeObject{}
	for _, m := range metrics {
		metricsByPod[m.Metadata.Name] = m
	}
	grouped := map[string]*Workload{}
	targets := []exporterTarget{}
	missingMetrics := 0
	for _, p := range pods {
		kind, name := owner(p)
		if kind == "ReplicaSet" {
			if resolved, ok := owners[name]; ok {
				kind, name = resolved[0], resolved[1]
			}
		}
		row := Pod{Name: p.Metadata.Name, NodeName: p.Spec.NodeName, Namespace: c.namespace, OwnerKind: kind, OwnerName: name, Phase: p.Status.Phase, Reason: p.Status.Reason, Containers: []Container{}, Ready: len(p.Spec.Containers) > 0}
		metric, hasMetric := metricsByPod[p.Metadata.Name]
		for _, spec := range p.Spec.Containers {
			container := Container{Name: spec.Name, Image: spec.Image, CPURequestCores: quantity(spec.Resources.Requests["cpu"], true), CPULimitCores: quantity(spec.Resources.Limits["cpu"], true), MemoryRequestBytes: quantity(spec.Resources.Requests["memory"], false), MemoryLimitBytes: quantity(spec.Resources.Limits["memory"], false)}
			for _, s := range p.Status.ContainerStatuses {
				if s.Name != spec.Name {
					continue
				}
				container.Ready = s.Ready
				container.Restarts = s.RestartCount
				if s.ImageID != "" {
					container.Image = s.ImageID
				}
				if s.LastTerminationState.Terminated != nil {
					container.Reason = s.LastTerminationState.Terminated.Reason
				}
				if s.State.Waiting != nil {
					container.Reason = s.State.Waiting.Reason
				}
				if s.State.Terminated != nil {
					container.Reason = s.State.Terminated.Reason
				}
			}
			if hasMetric {
				for _, m := range metric.Containers {
					if m.Name == spec.Name {
						container.CPUCores = quantity(m.Usage["cpu"], true)
						container.MemoryBytes = quantity(m.Usage["memory"], false)
						container.SampledAt = metric.Timestamp
						container.Window = metric.Window
					}
				}
			}
			if p.Status.Phase != "Succeeded" && p.Status.Phase != "Failed" && (container.CPUCores == nil || container.MemoryBytes == nil || container.SampledAt == nil || time.Since(*container.SampledAt) > 90*time.Second || container.SampledAt.After(time.Now().Add(time.Minute))) {
				missingMetrics++
			}
			row.Ready = row.Ready && container.Ready
			row.Restarts += container.Restarts
			row.Containers = append(row.Containers, container)
		}
		out.Pods = append(out.Pods, row)
		key := kind + "/" + name
		w := grouped[key]
		if w == nil {
			w = &Workload{Kind: kind, Name: name, Namespace: c.namespace}
			grouped[key] = w
		}
		w.Pods++
		if row.Ready {
			w.Ready++
		}
		addWorkloadResources(w, row.Containers)
		// Only live CNPG instances expose the fixed-port PostgreSQL exporter;
		// poolers share the cluster label but expose a different exporter.
		if p.Metadata.Labels["cnpg.io/cluster"] != "" && p.Metadata.Labels["cnpg.io/podRole"] == "instance" && p.Status.Phase == "Running" && net.ParseIP(p.Status.PodIP) != nil {
			targets = append(targets, exporterTarget{c.namespace + "/" + p.Metadata.Name, p.Status.PodIP})
		}
	}
	controllerErrors := []string{}
	out.PoolersStatus = "unavailable"
	poolers, poolerErr := c.list(ctx, "poolers")
	if poolerErr != nil {
		controllerErrors = append(controllerErrors, "Pooler owner inventory unavailable")
	} else {
		out.PoolersStatus = "ok"
		out.Poolers = []PoolerOwner{}
		for _, pooler := range poolers {
			out.Poolers = append(out.Poolers, PoolerOwner{Namespace: c.namespace, Name: pooler.Metadata.Name, UID: pooler.Metadata.UID, Cluster: pooler.Spec.Cluster.Name, Generation: nonnegativeGeneration(pooler.Metadata.Generation), DesiredInstances: nonnegativeReplicas(pooler.Spec.Instances)})
		}
	}
	for _, resource := range []struct{ name, kind string }{{"deployments", "Deployment"}, {"statefulsets", "StatefulSet"}, {"daemonsets", "DaemonSet"}, {"jobs", "Job"}} {
		controllers, e := c.list(ctx, resource.name)
		if e != nil {
			controllerErrors = append(controllerErrors, resource.kind+" inventory unavailable")
			continue
		}
		for _, controller := range controllers {
			key := resource.kind + "/" + controller.Metadata.Name
			if grouped[key] == nil {
				grouped[key] = &Workload{Kind: resource.kind, Name: controller.Metadata.Name, Namespace: c.namespace}
			}
			controllerReplicaEvidence(grouped[key], controller)
		}
	}
	keys := []string{}
	for key := range grouped {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		out.Workloads = append(out.Workloads, *grouped[key])
	}
	for _, p := range pvcs {
		out.PVCs = append(out.PVCs, PVC{Namespace: c.namespace, Name: p.Metadata.Name, Phase: p.Status.Phase, StorageClass: p.Spec.StorageClassName, CapacityBytes: quantity(p.Status.Capacity["storage"], false), RequestedBytes: quantity(p.Spec.Resources.Requests["storage"], false)})
	}
	// Event message, annotations, and arbitrary fields are intentionally omitted.
	for _, e := range events {
		out.Events = append(out.Events, Event{Namespace: c.namespace, Type: e.Type, Reason: e.Reason, Kind: e.InvolvedObject.Kind, Name: e.InvolvedObject.Name, Count: e.Count, LastTimestamp: e.LastTimestamp})
	}
	sort.Slice(out.Events, func(i, j int) bool {
		a, b := out.Events[i].LastTimestamp, out.Events[j].LastTimestamp
		if a == nil {
			return false
		}
		if b == nil {
			return true
		}
		return a.After(*b)
	})
	if len(out.Events) > 100 {
		out.EventsOmitted += len(out.Events) - 100
		out.Events = out.Events[:100]
	}
	reasons := controllerErrors
	if missingMetrics > 0 {
		reasons = append(reasons, fmt.Sprintf("Metrics are missing or stale for %d containers", missingMetrics))
	}
	for _, failure := range []struct {
		err    error
		reason string
	}{{rsErr, "Owner resolution incomplete"}, {metricErr, "Container metrics unavailable"}, {pvcErr, "PVC observations unavailable"}, {eventErr, "Events unavailable"}} {
		if failure.err != nil {
			reasons = append(reasons, failure.reason)
		}
	}
	if len(reasons) > 0 {
		return out, targets, "partial", strings.Join(reasons, "; "), nil
	}
	return out, targets, "ok", "", nil
}
func collectBackupsNamespace(ctx context.Context, c *kubeClient) (map[string]any, error) {
	backups, err := c.list(ctx, "backups")
	if err != nil {
		return nil, err
	}
	clusters, err := c.list(ctx, "clusters")
	if err != nil {
		return nil, err
	}
	schedules, err := c.list(ctx, "scheduledbackups")
	if err != nil {
		return nil, err
	}
	out := []Backup{}
	for _, b := range backups {
		out = append(out, Backup{Namespace: c.namespace, Kind: "Backup", Name: b.Metadata.Name, Cluster: b.Spec.Cluster.Name, Phase: b.Status.Phase, StartedAt: b.Status.StartedAt, StoppedAt: b.Status.StoppedAt})
	}
	for _, cluster := range clusters {
		if cluster.Status.LastSuccessfulBackup != nil {
			out = append(out, Backup{Namespace: c.namespace, Kind: "ClusterLastSuccessfulBackup", Name: cluster.Metadata.Name, Cluster: cluster.Metadata.Name, Phase: "completed", StoppedAt: cluster.Status.LastSuccessfulBackup})
		}
		if cluster.Status.LastFailedBackup != nil {
			out = append(out, Backup{Namespace: c.namespace, Kind: "ClusterLastFailedBackup", Name: cluster.Metadata.Name, Cluster: cluster.Metadata.Name, Phase: "failed", StoppedAt: cluster.Status.LastFailedBackup})
		}
	}
	for _, b := range schedules {
		phase := "scheduled"
		if b.Spec.Suspend {
			phase = "suspended"
		}
		out = append(out, Backup{Namespace: c.namespace, Kind: "ScheduledBackup", Name: b.Metadata.Name, Cluster: b.Spec.Cluster.Name, Phase: phase, Schedule: b.Spec.Schedule, LastScheduledAt: b.Status.LastScheduleTime})
	}
	if len(out) > 500 {
		return nil, errors.New("backup cardinality exceeds bound")
	}
	return map[string]any{"items": out}, nil
}

func collectKubernetes(ctx context.Context, c *kubeClient) (KubernetesData, []exporterTarget, string, string, error) {
	out := KubernetesData{Workloads: []Workload{}, Pods: []Pod{}, Nodes: []map[string]any{}, NodesStatus: "unsupported: cluster node access is outside the namespaced collector scope", PVCs: []PVC{}, Events: []Event{}}
	targets := []exporterTarget{}
	reasons := []string{}
	success := 0
	poolerSuccess := 0
	out.Poolers = []PoolerOwner{}
	for _, namespace := range c.namespaces {
		scoped := *c
		scoped.namespace = namespace
		part, t, status, reason, err := collectKubernetesNamespace(ctx, &scoped)
		if err != nil {
			reasons = append(reasons, "Namespace "+namespace+" is unavailable")
			continue
		}
		success++
		if status != "ok" {
			reasons = append(reasons, namespace+": "+reason)
		}
		out.Workloads = append(out.Workloads, part.Workloads...)
		out.Poolers = append(out.Poolers, part.Poolers...)
		if part.PoolersStatus == "ok" {
			poolerSuccess++
		}
		out.Pods = append(out.Pods, part.Pods...)
		out.PVCs = append(out.PVCs, part.PVCs...)
		out.Events = append(out.Events, part.Events...)
		out.EventsOmitted += part.EventsOmitted
		targets = append(targets, t...)
		if len(out.Pods) > 2000 || len(out.PVCs) > 2000 || len(out.Workloads) > 2000 || len(out.Poolers) > 2000 {
			return out, nil, "unavailable", "Kubernetes total cardinality exceeds bound", errors.New("Kubernetes total cardinality exceeds bound")
		}
	}
	out.PoolersStatus = "partial"
	if poolerSuccess == len(c.namespaces) {
		out.PoolersStatus = "ok"
	}
	if poolerSuccess == 0 {
		out.PoolersStatus = "unavailable"
		out.Poolers = nil
	}
	if success == 0 {
		return out, nil, "unavailable", "No configured Kubernetes namespace could be observed", errors.New("namespaces unavailable")
	}
	if len(out.Events) > 100 {
		out.EventsOmitted += len(out.Events) - 100
		out.Events = out.Events[:100]
	}
	nodes, nodesErr := collectNodes(ctx, c, out.Pods)
	out.Nodes = nodes
	if nodesErr != nil {
		out.NodesStatus = "unavailable: node capacity or metrics could not be observed"
		reasons = append(reasons, "Node observations unavailable")
	} else {
		out.Nodes = nodes
		out.NodesStatus = "ok"
	}
	if len(reasons) > 0 {
		return out, targets, "partial", strings.Join(reasons, "; "), nil
	}
	return out, targets, "ok", "", nil
}
func collectBackups(ctx context.Context, c *kubeClient) (map[string]any, error) {
	items := []Backup{}
	for _, namespace := range c.namespaces {
		scoped := *c
		scoped.namespace = namespace
		part, err := collectBackupsNamespace(ctx, &scoped)
		if err != nil {
			return nil, err
		}
		items = append(items, part["items"].([]Backup)...)
		if len(items) > 500 {
			return nil, errors.New("backup cardinality exceeds bound")
		}
	}
	return map[string]any{"items": items}, nil
}

func collectNodes(ctx context.Context, c *kubeClient, pods []Pod) ([]map[string]any, error) {
	nodes, err := c.list(ctx, "nodes")
	if err != nil {
		return nil, err
	}
	metrics, metricErr := c.list(ctx, "nodeMetrics")
	used := map[string]bool{}
	for _, p := range pods {
		if p.NodeName != "" {
			used[p.NodeName] = true
		}
	}
	byName := map[string]kubeObject{}
	for _, metric := range metrics {
		byName[metric.Metadata.Name] = metric
	}
	out := []map[string]any{}
	for _, node := range nodes {
		if !used[node.Metadata.Name] {
			continue
		}
		metric, ok := byName[node.Metadata.Name]
		var cpu, mem *float64
		var timestamp *time.Time
		window := ""
		if ok {
			cpu = quantity(metric.Usage["cpu"], true)
			mem = quantity(metric.Usage["memory"], false)
			timestamp = metric.Timestamp
			window = metric.Window
		}
		conditions := []map[string]string{}
		for _, c := range node.Status.Conditions {
			if c.Type == "Ready" || c.Type == "MemoryPressure" || c.Type == "DiskPressure" || c.Type == "PIDPressure" {
				conditions = append(conditions, map[string]string{"type": c.Type, "status": c.Status, "reason": c.Reason})
			}
		}
		out = append(out, map[string]any{"name": node.Metadata.Name, "cpuCores": cpu, "memoryBytes": mem, "cpuCapacityCores": quantity(node.Status.Capacity["cpu"], true), "memoryCapacityBytes": quantity(node.Status.Capacity["memory"], false), "cpuAllocatableCores": quantity(node.Status.Allocatable["cpu"], true), "memoryAllocatableBytes": quantity(node.Status.Allocatable["memory"], false), "conditions": conditions, "sampledAt": timestamp, "window": window})
	}
	return out, metricErr
}
