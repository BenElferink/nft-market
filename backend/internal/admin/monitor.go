package admin

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	metricCPU       = "kubernetes.io/container/cpu/core_usage_time"
	metricMemory    = "kubernetes.io/container/memory/used_bytes"
	metricVolume    = "kubernetes.io/pod/volume/used_bytes"
	metricEphemeral = "kubernetes.io/node/ephemeral_storage/used_bytes"
)

var (
	projectIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)
	clusterPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

type cloudMonitor struct {
	project string
	cluster string
	base    string
	client  *http.Client
	mu      sync.Mutex
}

func newMonitor() metricSource {
	project := os.Getenv("GOOGLE_CLOUD_PROJECT")
	if !projectIDPattern.MatchString(project) {
		return nil
	}
	cluster := os.Getenv("CONSOLE_CLUSTER_NAME")
	if cluster != "" && !clusterPattern.MatchString(cluster) {
		cluster = ""
	}
	return &cloudMonitor{project: project, cluster: cluster}
}

func (m *cloudMonitor) Series(ctx context.Context, start, end time.Time, step time.Duration) ([]seriesPoint, error) {
	cpuRaw, err := m.query(ctx, m.filter(metricCPU, "k8s_container", ""), "ALIGN_RATE", start, end, step)
	if err != nil {
		return nil, err
	}
	memRaw, err := m.query(ctx, m.filter(metricMemory, "k8s_container", ""), "ALIGN_MEAN", start, end, step)
	if err != nil {
		return nil, err
	}
	diskRaw, diskErr := m.query(ctx, m.filter(metricVolume, "k8s_pod", ""), "ALIGN_MEAN", start, end, step)
	diskOK := diskErr == nil && len(diskRaw) > 0
	if !diskOK {
		if alt, altErr := m.query(ctx, m.filter(metricEphemeral, "k8s_node", ""), "ALIGN_MEAN", start, end, step); altErr == nil && len(alt) > 0 {
			diskRaw = alt
			diskOK = true
		}
	}
	if len(cpuRaw) == 0 && len(memRaw) == 0 {
		return nil, nil
	}
	cpu := map[int64]float64{}
	for ts, value := range cpuRaw {
		cpu[ts] = value * 1000
	}
	return mergeSeries(cpu, memRaw, diskRaw, diskOK), nil
}

func (m *cloudMonitor) VolumeUsed(ctx context.Context) (*int64, error) {
	end := time.Now().UTC()
	raw, err := m.query(ctx, m.filter(metricVolume, "k8s_pod", "postgres"), "ALIGN_MEAN", end.Add(-10*time.Minute), end, time.Minute)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var latest int64
	var value float64
	first := true
	for ts, item := range raw {
		if first || ts >= latest {
			latest = ts
			value = item
			first = false
		}
	}
	used := int64(math.Round(value))
	return &used, nil
}

func (m *cloudMonitor) filter(metric, resource, namespace string) string {
	filter := `metric.type="` + metric + `" AND resource.type="` + resource + `"`
	if namespace != "" {
		filter += ` AND resource.labels.namespace_name="` + namespace + `"`
	}
	if m.cluster != "" {
		filter += ` AND resource.labels.cluster_name="` + m.cluster + `"`
	}
	return filter
}

func (m *cloudMonitor) query(ctx context.Context, filter, aligner string, start, end time.Time, step time.Duration) (map[int64]float64, error) {
	if step <= 0 {
		return nil, errUnavailable
	}
	client, err := m.httpClient(ctx)
	if err != nil {
		return nil, errUnavailable
	}
	base := m.base
	if base == "" {
		base = "https://monitoring.googleapis.com"
	}
	out := map[int64]float64{}
	pageToken := ""
	for page := 0; page < 5; page++ {
		values := url.Values{}
		values.Set("filter", filter)
		values.Set("interval.startTime", start.UTC().Format(time.RFC3339))
		values.Set("interval.endTime", end.UTC().Format(time.RFC3339))
		values.Set("aggregation.alignmentPeriod", strconv.FormatInt(int64(step.Seconds()), 10)+"s")
		values.Set("aggregation.perSeriesAligner", aligner)
		values.Set("aggregation.crossSeriesReducer", "REDUCE_SUM")
		values.Set("pageSize", "20")
		if pageToken != "" {
			values.Set("pageToken", pageToken)
		}
		endpoint := base + "/v3/projects/" + url.PathEscape(m.project) + "/timeSeries?" + values.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, errUnavailable
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, errUnavailable
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
		resp.Body.Close()
		if readErr != nil || len(body) > 4<<20 || resp.StatusCode != http.StatusOK {
			return nil, errUnavailable
		}
		var parsed monitoringPage
		if json.Unmarshal(body, &parsed) != nil {
			return nil, errUnavailable
		}
		for _, series := range parsed.TimeSeries {
			for _, point := range series.Points {
				ts, ok := parseMonitorTime(point.Interval.EndTime)
				if !ok {
					continue
				}
				value, ok := point.Value.number()
				if !ok {
					continue
				}
				out[ts.UTC().Truncate(step).Unix()] = value
			}
		}
		if parsed.NextPageToken == "" || parsed.NextPageToken == pageToken {
			break
		}
		pageToken = parsed.NextPageToken
	}
	return out, nil
}

func (m *cloudMonitor) httpClient(ctx context.Context) (*http.Client, error) {
	if m.client != nil {
		return m.client, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.client != nil {
		return m.client, nil
	}
	creds, err := google.FindDefaultCredentials(ctx, "https://www.googleapis.com/auth/monitoring.read")
	if err != nil {
		return nil, err
	}
	client := oauth2.NewClient(context.Background(), creds.TokenSource)
	client.Timeout = 8 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errUnavailable }
	m.client = client
	return client, nil
}

type monitoringPage struct {
	TimeSeries []struct {
		Points []struct {
			Interval struct {
				EndTime string `json:"endTime"`
			} `json:"interval"`
			Value monitorValue `json:"value"`
		} `json:"points"`
	} `json:"timeSeries"`
	NextPageToken string `json:"nextPageToken"`
}

type monitorValue struct {
	DoubleValue *float64 `json:"doubleValue"`
	Int64Value  *string  `json:"int64Value"`
}

func (v monitorValue) number() (float64, bool) {
	if v.Int64Value != nil {
		n, err := strconv.ParseFloat(*v.Int64Value, 64)
		return n, err == nil
	}
	if v.DoubleValue != nil {
		return *v.DoubleValue, true
	}
	return 0, false
}

func parseMonitorTime(raw string) (time.Time, bool) {
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts, true
	}
	ts, err := time.Parse(time.RFC3339Nano, raw)
	return ts, err == nil
}

func mergeSeries(cpu, memory, disk map[int64]float64, diskOK bool) []seriesPoint {
	keys := map[int64]struct{}{}
	for ts := range cpu {
		keys[ts] = struct{}{}
	}
	for ts := range memory {
		keys[ts] = struct{}{}
	}
	ordered := make([]int64, 0, len(keys))
	for ts := range keys {
		ordered = append(ordered, ts)
	}
	sortInt64(ordered)
	out := make([]seriesPoint, 0, len(ordered))
	for _, ts := range ordered {
		point := seriesPoint{At: time.Unix(ts, 0).UTC(), CPU: int64(math.Round(cpu[ts])), Memory: int64(math.Round(memory[ts]))}
		if diskOK {
			if value, ok := disk[ts]; ok {
				used := int64(math.Round(value))
				point.Disk = &used
			}
		}
		out = append(out, point)
	}
	return out
}

func sortInt64(values []int64) {
	for i := 1; i < len(values); i++ {
		item := values[i]
		j := i
		for j > 0 && values[j-1] > item {
			values[j] = values[j-1]
			j--
		}
		values[j] = item
	}
}
