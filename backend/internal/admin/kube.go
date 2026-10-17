package admin

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var errUnavailable = errors.New("source unavailable")

type podInfo struct {
	Namespace, Name           string
	Labels                    map[string]string
	CPUMillis, MemoryBytes    int64
	CPURequest, MemoryRequest int64
	Ready                     bool
}

type deployInfo struct {
	Namespace, Name           string
	Selector                  map[string]string
	Replicas, Ready           int64
	CPURequest, MemoryRequest int64
}

type kubeClient struct {
	base      string
	tokenPath string
	client    *http.Client
}

func inClusterKube() workloadSource {
	host := os.Getenv("KUBERNETES_SERVICE_HOST")
	port := os.Getenv("KUBERNETES_SERVICE_PORT")
	if host == "" || port == "" {
		return nil
	}
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	ca, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/ca.crt")
	if err != nil {
		return nil
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil
	}
	if _, err := os.Stat("/var/run/secrets/kubernetes.io/serviceaccount/token"); err != nil {
		return nil
	}
	return &kubeClient{
		base:      "https://" + host + ":" + port,
		tokenPath: "/var/run/secrets/kubernetes.io/serviceaccount/token",
		client: &http.Client{
			Timeout: 8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errUnavailable
			},
			Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}},
		},
	}
}

func (k *kubeClient) Read(ctx context.Context) (liveSet, error) {
	var podsBody, deployBody, metricBody, pvcBody []byte
	var podsErr, deployErr, metricErr, pvcErr error
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		podsBody, podsErr = k.get(ctx, "/api/v1/pods")
	}()
	go func() {
		defer wg.Done()
		deployBody, deployErr = k.get(ctx, "/apis/apps/v1/deployments")
	}()
	go func() {
		defer wg.Done()
		metricBody, metricErr = k.get(ctx, "/apis/metrics.k8s.io/v1beta1/pods")
	}()
	go func() {
		defer wg.Done()
		pvcBody, pvcErr = k.get(ctx, "/api/v1/persistentvolumeclaims")
	}()
	wg.Wait()
	if podsErr != nil || deployErr != nil {
		return liveSet{}, errUnavailable
	}
	pods, err := parsePods(podsBody)
	if err != nil {
		return liveSet{}, errUnavailable
	}
	deploys, err := parseDeploys(deployBody)
	if err != nil {
		return liveSet{}, errUnavailable
	}
	metricsOK := metricErr == nil
	if metricsOK {
		usage, usageErr := parseUsage(metricBody)
		if usageErr != nil {
			metricsOK = false
		} else {
			for i := range pods {
				if item, ok := usage[pods[i].Namespace+"/"+pods[i].Name]; ok {
					pods[i].CPUMillis = item.cpu
					pods[i].MemoryBytes = item.memory
				}
			}
		}
	}
	set := liveSet{MetricsOK: metricsOK, Namespaces: groupWorkloads(pods, deploys)}
	if pvcErr == nil {
		if capacity, capErr := parsePVC(pvcBody); capErr == nil {
			set.PVCBytes = capacity
		}
	}
	return set, nil
}

func (k *kubeClient) get(ctx context.Context, p string) ([]byte, error) {
	token, err := os.ReadFile(k.tokenPath)
	if err != nil {
		return nil, errUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.base+p, nil)
	if err != nil {
		return nil, errUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	req.Header.Set("Accept", "application/json")
	resp, err := k.client.Do(req)
	if err != nil {
		return nil, errUnavailable
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20+1))
	if err != nil || len(body) > 16<<20 || resp.StatusCode != http.StatusOK {
		return nil, errUnavailable
	}
	return body, nil
}

func groupWorkloads(pods []podInfo, deploys []deployInfo) []namespaceBody {
	grouped := map[string][]deploymentBody{}
	for _, deploy := range deploys {
		item := deploymentBody{
			Name:               deploy.Name,
			Replicas:           deploy.Replicas,
			Ready:              deploy.Ready,
			CPURequestMillis:   mulNonNeg(deploy.CPURequest, deploy.Replicas),
			MemoryRequestBytes: mulNonNeg(deploy.MemoryRequest, deploy.Replicas),
			Pods:               []podBody{},
		}
		for _, pod := range pods {
			owner, ok := matchDeployment(pod, deploys)
			if !ok || owner.Namespace != deploy.Namespace || owner.Name != deploy.Name {
				continue
			}
			item.Pods = append(item.Pods, podBody{
				Name: pod.Name, CPUMillis: pod.CPUMillis, MemoryBytes: pod.MemoryBytes,
				CPURequestMillis: pod.CPURequest, MemoryRequestBytes: pod.MemoryRequest, Ready: pod.Ready,
			})
			item.CPUMillis += pod.CPUMillis
			item.MemoryBytes += pod.MemoryBytes
		}
		sort.Slice(item.Pods, func(i, j int) bool { return item.Pods[i].Name < item.Pods[j].Name })
		grouped[deploy.Namespace] = append(grouped[deploy.Namespace], item)
	}
	names := make([]string, 0, len(grouped))
	for name := range grouped {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]namespaceBody, 0, len(names))
	for _, name := range names {
		deploys := grouped[name]
		sort.Slice(deploys, func(i, j int) bool { return deploys[i].Name < deploys[j].Name })
		ns := namespaceBody{Name: name, Deployments: deploys}
		for _, deploy := range deploys {
			ns.CPUMillis += deploy.CPUMillis
			ns.MemoryBytes += deploy.MemoryBytes
		}
		out = append(out, ns)
	}
	return out
}

func matchDeployment(pod podInfo, deploys []deployInfo) (deployInfo, bool) {
	var best deployInfo
	found := false
	for _, deploy := range deploys {
		if deploy.Namespace != pod.Namespace || !labelsMatch(deploy.Selector, pod.Labels) {
			continue
		}
		if !found || len(deploy.Selector) > len(best.Selector) || (len(deploy.Selector) == len(best.Selector) && deploy.Name < best.Name) {
			best = deploy
			found = true
		}
	}
	return best, found
}

func labelsMatch(selector, labels map[string]string) bool {
	if len(selector) == 0 {
		return false
	}
	for key, value := range selector {
		if labels[key] != value {
			return false
		}
	}
	return true
}

func mulNonNeg(value, replicas int64) int64 {
	if value <= 0 || replicas <= 0 {
		return 0
	}
	if value > math.MaxInt64/replicas {
		return math.MaxInt64
	}
	return value * replicas
}

type k8sPod struct {
	Metadata struct {
		Name, Namespace string
		Labels          map[string]string
	} `json:"metadata"`
	Spec struct {
		Containers []k8sContainer `json:"containers"`
	} `json:"spec"`
	Status struct {
		Conditions []struct {
			Type, Status string
		} `json:"conditions"`
	} `json:"status"`
}

type k8sContainer struct {
	Resources struct {
		Requests map[string]string `json:"requests"`
	} `json:"resources"`
}

type k8sDeploy struct {
	Metadata struct {
		Name, Namespace string
	} `json:"metadata"`
	Spec struct {
		Replicas *int `json:"replicas"`
		Selector struct {
			MatchLabels map[string]string `json:"matchLabels"`
		} `json:"selector"`
		Template struct {
			Spec struct {
				Containers []k8sContainer `json:"containers"`
			} `json:"spec"`
		} `json:"template"`
	} `json:"spec"`
	Status struct {
		ReadyReplicas int64 `json:"readyReplicas"`
	} `json:"status"`
}

type podMetric struct {
	Metadata struct {
		Name, Namespace string
	} `json:"metadata"`
	Containers []struct {
		Usage map[string]string `json:"usage"`
	} `json:"containers"`
}

type pvcItem struct {
	Metadata struct {
		Name, Namespace string
		Labels          map[string]string
	} `json:"metadata"`
	Status struct {
		Capacity map[string]string `json:"capacity"`
	} `json:"status"`
}

func parsePods(body []byte) ([]podInfo, error) {
	var list struct {
		Items []k8sPod `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	out := make([]podInfo, 0, len(list.Items))
	for _, item := range list.Items {
		pod := podInfo{Namespace: item.Metadata.Namespace, Name: item.Metadata.Name, Labels: item.Metadata.Labels}
		pod.CPURequest, pod.MemoryRequest = containerRequests(item.Spec.Containers)
		for _, condition := range item.Status.Conditions {
			if condition.Type == "Ready" && condition.Status == "True" {
				pod.Ready = true
			}
		}
		out = append(out, pod)
	}
	return out, nil
}

func parseDeploys(body []byte) ([]deployInfo, error) {
	var list struct {
		Items []k8sDeploy `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	out := make([]deployInfo, 0, len(list.Items))
	for _, item := range list.Items {
		replicas := int64(1)
		if item.Spec.Replicas != nil {
			replicas = int64(*item.Spec.Replicas)
		}
		cpu, memory := containerRequests(item.Spec.Template.Spec.Containers)
		out = append(out, deployInfo{
			Namespace: item.Metadata.Namespace, Name: item.Metadata.Name, Selector: item.Spec.Selector.MatchLabels,
			Replicas: replicas, Ready: item.Status.ReadyReplicas, CPURequest: cpu, MemoryRequest: memory,
		})
	}
	return out, nil
}

func parseUsage(body []byte) (map[string]struct{ cpu, memory int64 }, error) {
	var list struct {
		Items []podMetric `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	out := map[string]struct{ cpu, memory int64 }{}
	for _, item := range list.Items {
		var cpu, memory int64
		for _, container := range item.Containers {
			cpu += parseCPUMillis(container.Usage["cpu"])
			memory += parseBytes(container.Usage["memory"])
		}
		out[item.Metadata.Namespace+"/"+item.Metadata.Name] = struct{ cpu, memory int64 }{cpu, memory}
	}
	return out, nil
}

func parsePVC(body []byte) (*int64, error) {
	var list struct {
		Items []pvcItem `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	var labeled, plain []int64
	for _, item := range list.Items {
		if item.Metadata.Namespace != "postgres" {
			continue
		}
		size := parseBytes(item.Status.Capacity["storage"])
		if size <= 0 {
			continue
		}
		if item.Metadata.Labels["cnpg.io/cluster"] == "aggro-pg" {
			labeled = append(labeled, size)
			continue
		}
		plain = append(plain, size)
	}
	chosen := labeled
	if len(chosen) == 0 {
		chosen = plain
	}
	if len(chosen) == 0 {
		return nil, nil
	}
	var sum int64
	for _, size := range chosen {
		sum += size
	}
	return &sum, nil
}

func containerRequests(containers []k8sContainer) (int64, int64) {
	var cpu, memory int64
	for _, container := range containers {
		cpu += parseCPUMillis(container.Resources.Requests["cpu"])
		memory += parseBytes(container.Resources.Requests["memory"])
	}
	return cpu, memory
}

func parseCPUMillis(raw string) int64 {
	number, suffix, ok := splitQuantity(raw)
	if !ok {
		return 0
	}
	factor, known := map[string]float64{"": 1000, "m": 1, "u": 0.001, "n": 1e-6}[suffix]
	if !known {
		return 0
	}
	return scaleRound(number, factor)
}

func parseBytes(raw string) int64 {
	number, suffix, ok := splitQuantity(raw)
	if !ok {
		return 0
	}
	factor, known := map[string]float64{
		"": 1, "Ki": 1024, "Mi": 1024 * 1024, "Gi": 1024 * 1024 * 1024, "Ti": 1024 * 1024 * 1024 * 1024,
		"K": 1e3, "M": 1e6, "G": 1e9, "T": 1e12, "k": 1e3,
	}[suffix]
	if !known {
		return 0
	}
	return scaleRound(number, factor)
}

func splitQuantity(raw string) (float64, string, bool) {
	raw = strings.TrimSpace(raw)
	i := 0
	for i < len(raw) && (raw[i] == '.' || (raw[i] >= '0' && raw[i] <= '9')) {
		i++
	}
	if i == 0 {
		return 0, "", false
	}
	number, err := strconv.ParseFloat(raw[:i], 64)
	if err != nil || math.IsNaN(number) || math.IsInf(number, 0) || number < 0 {
		return 0, "", false
	}
	return number, raw[i:], true
}

func scaleRound(number, factor float64) int64 {
	value := number * factor
	if value < 0 || value >= float64(math.MaxInt64) {
		return 0
	}
	return int64(math.Round(value))
}
