package admin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

type cloudDiagnosticsSettings struct {
	Project, Region, Instance, WorkerPool string
	Services                              []string
}

var cloudProjectID = regexp.MustCompile(`^[a-z][a-z0-9-]{4,62}$`)
var cloudRegion = regexp.MustCompile(`^[a-z]+-[a-z]+[0-9]$`)
var cloudResourceID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,97}$`)
var cloudRevisionID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,127}$`)

func loadCloudDiagnosticsSettings() (cloudDiagnosticsSettings, error) {
	c := cloudDiagnosticsSettings{Project: os.Getenv("CONSOLE_CLOUD_PROJECT"), Region: os.Getenv("CONSOLE_CLOUD_REGION"), WorkerPool: os.Getenv("CONSOLE_CLOUD_RUN_WORKER_POOL")}
	if !cloudProjectID.MatchString(c.Project) || !cloudRegion.MatchString(c.Region) {
		return c, errors.New("Native platform project and region are not configured")
	}
	if c.WorkerPool != "" && !cloudResourceID.MatchString(c.WorkerPool) {
		return c, errors.New("Native worker pool identity is invalid")
	}
	seen := map[string]bool{}
	for _, name := range strings.Split(os.Getenv("CONSOLE_CLOUD_RUN_SERVICES"), ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !cloudResourceID.MatchString(name) || seen[name] || len(c.Services) >= 4 {
			return c, errors.New("Native service identities are invalid or exceed the four-service bound")
		}
		seen[name] = true
		c.Services = append(c.Services, name)
	}
	if raw := os.Getenv("CLOUD_SQL_INSTANCE_CONNECTION_NAME"); raw != "" {
		parts := strings.Split(raw, ":")
		if len(parts) != 3 || parts[0] != c.Project || parts[1] != c.Region || !cloudResourceID.MatchString(parts[2]) {
			return c, errors.New("Native SQL identity does not match the selected project and region")
		}
		c.Instance = parts[2]
	}
	return c, nil
}

// No cloud client or ADC lookup exists until an authenticated owner explicitly
// requests collection. Only fixed native GET endpoints are reachable.
func (s *Server) refreshCloud(ctx context.Context) {
	s.runtimeCache.mu.Lock()
	if s.runtimeCache.loading || time.Since(s.runtimeCache.at) < time.Minute {
		s.runtimeCache.mu.Unlock()
		return
	}
	s.runtimeCache.loading = true
	s.runtimeCache.at = time.Now()
	s.runtimeCache.mu.Unlock()
	defer func() { s.runtimeCache.mu.Lock(); s.runtimeCache.loading = false; s.runtimeCache.mu.Unlock() }()
	c, err := loadCloudDiagnosticsSettings()
	var client *http.Client
	if err == nil {
		// Native workerPools.get requires cloud-platform. IAM must separately
		// restrict this identity to resource reads and monitoring.timeSeries.list.
		credentials, e := google.FindDefaultCredentials(ctx, "https://www.googleapis.com/auth/cloud-platform")
		if e != nil {
			err = errors.New("Read-only native platform identity is unavailable")
		} else {
			client = &http.Client{Transport: &oauth2.Transport{Source: credentials.TokenSource, Base: http.DefaultTransport}, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		}
	}
	sources := map[string]RuntimeSource{}
	if err != nil {
		for _, key := range []string{"cloudRun", "cloudSQL", "cloudBackups", "cloudRecovery", "cloudMetrics"} {
			sources[key] = runtimeSource("google-native-read-only", err.Error())
		}
	} else {
		sources = collectCloudDiagnostics(ctx, client, c)
	}
	s.runtimeCache.mu.Lock()
	s.runtimeCache.sources = sources
	s.runtimeCache.mu.Unlock()
}
func cloudJSON(ctx context.Context, client *http.Client, endpoint string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errors.New("Native platform request is unavailable")
	}
	r.Header.Set("Accept", "application/json")
	response, err := client.Do(r)
	if err != nil {
		return errors.New("Native platform request failed or timed out")
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 {
		return errors.New("Native platform response exceeds the read bound")
	}
	if response.StatusCode != http.StatusOK {
		return cloudResponseError(response.StatusCode, raw)
	}
	if err = json.Unmarshal(raw, out); err != nil {
		return errors.New("Native platform response is not supported")
	}
	return nil
}

// cloudResponseError projects only fixed causes from the bounded native error
// envelope. Provider messages, metadata and arbitrary reason text stay private.
func cloudResponseError(status int, raw []byte) error {
	if status == http.StatusForbidden {
		var envelope struct {
			Error struct {
				Details []struct {
					Type   string `json:"@type"`
					Reason string `json:"reason"`
					Domain string `json:"domain"`
				} `json:"details"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &envelope) == nil {
			for _, detail := range envelope.Error.Details {
				if detail.Type == "type.googleapis.com/google.rpc.ErrorInfo" && detail.Domain == "googleapis.com" && detail.Reason == "BILLING_DISABLED" {
					return errors.New("Billing is disabled for this native source")
				}
			}
		}
		return errors.New("Native source access was denied; its cause is unavailable")
	}
	if status == http.StatusNotFound {
		return errors.New("The configured native resource was not found")
	}
	return errors.New("Native platform source returned an unavailable response")
}

func safeRevision(raw string) string {
	parts := strings.Split(raw, "/")
	name := parts[len(parts)-1]
	if cloudRevisionID.MatchString(name) {
		return name
	}
	return ""
}

type cloudRunResource struct {
	Name                  string `json:"name"`
	Generation            string `json:"generation"`
	ObservedGeneration    string `json:"observedGeneration"`
	Reconciling           *bool  `json:"reconciling"`
	LatestReadyRevision   string `json:"latestReadyRevision"`
	LatestCreatedRevision string `json:"latestCreatedRevision"`
	TerminalCondition     struct {
		State              string     `json:"state"`
		LastTransitionTime *time.Time `json:"lastTransitionTime"`
	} `json:"terminalCondition"`
	Scaling struct {
		MinInstanceCount    *int `json:"minInstanceCount"`
		MaxInstanceCount    *int `json:"maxInstanceCount"`
		ManualInstanceCount *int `json:"manualInstanceCount"`
	} `json:"scaling"`
	TrafficStatuses []struct {
		Revision string `json:"revision"`
		Percent  *int   `json:"percent"`
	} `json:"trafficStatuses"`
}

func collectCloudDiagnostics(ctx context.Context, client *http.Client, c cloudDiagnosticsSettings) map[string]RuntimeSource {
	out := map[string]RuntimeSource{}
	for _, key := range []string{"cloudRun", "cloudSQL", "cloudBackups", "cloudRecovery", "cloudMetrics"} {
		out[key] = runtimeSource("google-native-read-only", "The selected native resource is not configured")
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	put := func(key string, s RuntimeSource) { mu.Lock(); out[key] = s; mu.Unlock() }
	start := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
				fn()
			case <-ctx.Done():
			}
		}()
	}
	if len(c.Services) > 0 || c.WorkerPool != "" {
		start(func() {
			resources := []map[string]any{}
			state := "ok"
			reason := ""
			failedReads := 0
			failureReason := ""
			names := append([]string{}, c.Services...)
			if c.WorkerPool != "" {
				names = append(names, c.WorkerPool)
			}
			for i, name := range names {
				kind, path := "service", "services"
				if i >= len(c.Services) {
					kind, path = "worker pool", "workerPools"
				}
				expected := "projects/" + c.Project + "/locations/" + c.Region + "/" + path + "/" + name
				var resource cloudRunResource
				err := cloudJSON(ctx, client, "https://run.googleapis.com/v2/"+expected, &resource)
				if err != nil || resource.Name != expected {
					cause := "Native resource identity did not match the configured resource"
					if err != nil {
						cause = err.Error()
					}
					failedReads++
					if failureReason == "" {
						failureReason = cause
					} else if failureReason != cause {
						failureReason = "Configured Cloud Run resources returned different unavailable causes"
					}
					state = "partial"
					reason = "One or more configured Cloud Run resources could not be observed"
					resources = append(resources, map[string]any{"name": name, "kind": kind, "state": "unavailable", "reason": cause, "instances": nil})
					continue
				}
				ready := "unknown"
				switch resource.TerminalCondition.State {
				case "CONDITION_SUCCEEDED":
					ready = "ready"
				case "CONDITION_FAILED":
					ready = "failed"
				case "CONDITION_PENDING", "CONDITION_RECONCILING":
					ready = "reconciling"
				}
				// A successful older revision is not evidence that the requested
				// generation has finished reconciling.
				generation, generationErr := strconv.ParseUint(resource.Generation, 10, 64)
				observed, observedErr := strconv.ParseUint(resource.ObservedGeneration, 10, 64)
				if generationErr != nil || observedErr != nil || generation == 0 || resource.Reconciling == nil {
					ready = "unknown"
				} else if observed != generation || (resource.Reconciling != nil && *resource.Reconciling) {
					ready = "reconciling"
				}
				if ready != "ready" || resource.Reconciling == nil || *resource.Reconciling {
					state = "partial"
				}
				traffic := []map[string]any{}
				for _, t := range resource.TrafficStatuses {
					if revision := safeRevision(t.Revision); revision != "" {
						traffic = append(traffic, map[string]any{"revision": revision, "percent": t.Percent})
					}
				}
				resources = append(resources, map[string]any{"name": name, "kind": kind, "state": ready, "generation": resource.Generation, "observedGeneration": resource.ObservedGeneration, "reconciling": resource.Reconciling, "latestReadyRevision": safeRevision(resource.LatestReadyRevision), "latestCreatedRevision": safeRevision(resource.LatestCreatedRevision), "minInstances": resource.Scaling.MinInstanceCount, "maxInstances": resource.Scaling.MaxInstanceCount, "manualInstances": resource.Scaling.ManualInstanceCount, "traffic": traffic, "instances": nil, "instanceReason": "Actual counts require native Monitoring evidence"})
			}
			s := observedRuntime("cloud-run-v2", map[string]any{"resources": resources}, time.Now().UTC())
			s.Status = state
			s.Reason = reason
			if failedReads == len(names) {
				s.Status = "unavailable"
				s.SampledAt = nil
				s.Reason = failureReason
			}
			put("cloudRun", s)
		})
	}
	if c.Instance != "" {
		base := "https://sqladmin.googleapis.com/sql/v1beta4/projects/" + c.Project + "/instances/" + c.Instance
		start(func() {
			var instance struct {
				Name            string `json:"name"`
				Project         string `json:"project"`
				Region          string `json:"region"`
				State           string `json:"state"`
				DatabaseVersion string `json:"databaseVersion"`
				Settings        struct {
					Tier                   string `json:"tier"`
					Edition                string `json:"edition"`
					DataDiskSizeGB         string `json:"dataDiskSizeGb"`
					StorageAutoResize      *bool  `json:"storageAutoResize"`
					StorageAutoResizeLimit string `json:"storageAutoResizeLimit"`
					BackupConfiguration    struct {
						Enabled                     *bool `json:"enabled"`
						PointInTimeRecoveryEnabled  *bool `json:"pointInTimeRecoveryEnabled"`
						TransactionLogRetentionDays *int  `json:"transactionLogRetentionDays"`
					} `json:"backupConfiguration"`
				} `json:"settings"`
			}
			if err := cloudJSON(ctx, client, base, &instance); err != nil {
				put("cloudSQL", runtimeSource("cloud-sql-admin", err.Error()))
				return
			}
			if instance.Name != c.Instance || instance.Project != c.Project || instance.Region != c.Region {
				put("cloudSQL", runtimeSource("cloud-sql-admin", "Native SQL identity did not match the configured target"))
				return
			}
			s := observedRuntime("cloud-sql-admin", map[string]any{"instance": c.Instance, "state": instance.State, "databaseVersion": instance.DatabaseVersion, "tier": instance.Settings.Tier, "edition": instance.Settings.Edition, "diskSizeGiB": instance.Settings.DataDiskSizeGB, "storageAutoResize": instance.Settings.StorageAutoResize, "storageAutoResizeLimitGiB": instance.Settings.StorageAutoResizeLimit, "backupEnabled": instance.Settings.BackupConfiguration.Enabled, "pitrEnabled": instance.Settings.BackupConfiguration.PointInTimeRecoveryEnabled, "transactionLogRetentionDays": instance.Settings.BackupConfiguration.TransactionLogRetentionDays, "usedBytes": nil, "restoreVerified": nil, "recoveryReason": "Configuration is not a completed restore proof"}, time.Now().UTC())
			if instance.State != "RUNNABLE" {
				s.Status = "partial"
			}
			put("cloudSQL", s)
		})
		start(func() {
			var result struct {
				Items []struct {
					Status    string     `json:"status"`
					StartTime *time.Time `json:"startTime"`
					EndTime   *time.Time `json:"endTime"`
					Type      string     `json:"type"`
				} `json:"items"`
				NextPageToken string `json:"nextPageToken"`
			}
			if err := cloudJSON(ctx, client, base+"/backupRuns?maxResults=5", &result); err != nil {
				put("cloudBackups", runtimeSource("cloud-sql-backup-runs", err.Error()))
				return
			}
			items := []map[string]any{}
			failed := false
			for _, b := range result.Items {
				if len(items) >= 5 {
					break
				}
				status := "unknown"
				switch b.Status {
				case "SUCCESSFUL", "FAILED", "RUNNING", "ENQUEUED", "SKIPPED", "DELETION_PENDING", "DELETION_FAILED", "DELETED":
					status = b.Status
				}
				items = append(items, map[string]any{"state": status, "startedAt": b.StartTime, "completedAt": b.EndTime, "type": b.Type})
				if status == "FAILED" || status == "DELETION_FAILED" || status == "unknown" {
					failed = true
				}
			}
			s := observedRuntime("cloud-sql-backup-runs", map[string]any{"items": items, "truncated": result.NextPageToken != "", "restoreVerified": nil}, time.Now().UTC())
			if len(items) == 0 {
				s.Status = "partial"
				s.Reason = "No backup run is present in this bounded observation"
			} else if failed {
				s.Status = "partial"
				s.Reason = "Failed or unknown backup runs exist in the bounded observation"
			}
			put("cloudBackups", s)
		})
		start(func() {
			var recovery struct {
				EarliestRecoveryTime *time.Time `json:"earliestRecoveryTime"`
				LatestRecoveryTime   *time.Time `json:"latestRecoveryTime"`
			}
			if err := cloudJSON(ctx, client, base+"/getLatestRecoveryTime", &recovery); err != nil {
				put("cloudRecovery", runtimeSource("cloud-sql-recovery-window", err.Error()))
				return
			}
			s := observedRuntime("cloud-sql-recovery-window", map[string]any{"earliestRecoveryAt": recovery.EarliestRecoveryTime, "latestRecoveryAt": recovery.LatestRecoveryTime, "restoreVerified": nil}, time.Now().UTC())
			if recovery.EarliestRecoveryTime == nil || recovery.LatestRecoveryTime == nil {
				s.Status = "partial"
				s.Reason = "The native recovery window is incomplete"
			}
			put("cloudRecovery", s)
		})
	}
	start(func() { put("cloudMetrics", collectCloudMetrics(ctx, client, c)) })
	wg.Wait()
	return out
}
func collectCloudMetrics(ctx context.Context, client *http.Client, c cloudDiagnosticsSettings) RuntimeSource {
	items := []map[string]any{}
	var oldestSample time.Time
	status := "ok"
	reason := ""
	failedReads := 0
	failureReason := ""
	filters := []string{}
	if len(c.Services) > 0 || c.WorkerPool != "" {
		filters = append(filters, `metric.type="run.googleapis.com/container/instance_count" AND resource.labels.location="`+c.Region+`"`)
	}
	if c.Instance != "" {
		for _, metric := range []string{"bytes_used", "quota"} {
			filters = append(filters, `metric.type="cloudsql.googleapis.com/database/disk/`+metric+`" AND resource.type="cloudsql_database" AND resource.labels.database_id="`+c.Project+`:`+c.Instance+`"`)
		}
	}
	for _, filter := range filters {
		q := url.Values{"filter": {filter}, "interval.startTime": {time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)}, "interval.endTime": {time.Now().UTC().Format(time.RFC3339)}, "pageSize": {"100"}, "view": {"FULL"}}
		var result struct {
			TimeSeries []struct {
				Metric struct {
					Type   string            `json:"type"`
					Labels map[string]string `json:"labels"`
				} `json:"metric"`
				Resource struct {
					Type   string            `json:"type"`
					Labels map[string]string `json:"labels"`
				} `json:"resource"`
				Points []struct {
					Interval struct {
						EndTime time.Time `json:"endTime"`
					} `json:"interval"`
					Value struct {
						Int64Value  string   `json:"int64Value"`
						DoubleValue *float64 `json:"doubleValue"`
					} `json:"value"`
				} `json:"points"`
			} `json:"timeSeries"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := cloudJSON(ctx, client, "https://monitoring.googleapis.com/v3/projects/"+c.Project+"/timeSeries?"+q.Encode(), &result); err != nil {
			status = "partial"
			failedReads++
			if failureReason == "" {
				failureReason = err.Error()
			} else if failureReason != err.Error() {
				failureReason = "Multiple native metric reads are unavailable"
			}
			reason = "Some native metric evidence is unavailable"
			continue
		}
		if result.NextPageToken != "" {
			status = "partial"
			reason = "Native metric response exceeds the 100-series bound"
		}
		for _, series := range result.TimeSeries {
			if len(items) >= 100 {
				status = "partial"
				reason = "Native metric evidence is truncated"
				break
			}
			if len(series.Points) == 0 {
				continue
			}
			p := series.Points[0]
			if runtimeStale(p.Interval.EndTime, 5*time.Minute) {
				status = "partial"
				reason = "Native metric samples are stale or absent"
				continue
			}
			resource := ""
			metric := ""
			state := ""
			revision := ""
			switch series.Metric.Type {
			case "run.googleapis.com/container/instance_count":
				if series.Resource.Labels["location"] != c.Region || series.Resource.Labels["project_id"] != c.Project {
					continue
				}
				name := series.Resource.Labels["service_name"]
				for _, allowed := range c.Services {
					if series.Resource.Type == "cloud_run_revision" && name == allowed {
						resource = name
					}
				}
				if name = series.Resource.Labels["worker_pool_name"]; series.Resource.Type == "cloud_run_worker_pool" && c.WorkerPool != "" && name == c.WorkerPool {
					resource = name
				}
				metric = "instances"
				revision = safeRevision(series.Resource.Labels["revision_name"])
				if v := series.Metric.Labels["state"]; v == "active" || v == "idle" {
					state = v
				} else {
					continue
				}
			case "cloudsql.googleapis.com/database/disk/bytes_used", "cloudsql.googleapis.com/database/disk/quota":
				if series.Resource.Type != "cloudsql_database" || series.Resource.Labels["database_id"] != c.Project+":"+c.Instance {
					continue
				}
				resource = c.Instance
				metric = strings.TrimPrefix(series.Metric.Type, "cloudsql.googleapis.com/database/disk/")
			default:
				continue
			}
			value, err := strconv.ParseInt(p.Value.Int64Value, 10, 64)
			if err != nil || value < 0 || resource == "" {
				continue
			}
			if oldestSample.IsZero() || p.Interval.EndTime.Before(oldestSample) {
				oldestSample = p.Interval.EndTime
			}
			items = append(items, map[string]any{"resource": resource, "revision": revision, "metric": metric, "state": state, "value": value, "observedAt": p.Interval.EndTime})
		}
	}
	s := observedRuntime("google-native-monitoring", map[string]any{"items": items, "coverage": "Bounded built-in metric samples, including active/idle series; absent series are unknown, never zero"}, oldestSample)
	s.Status = status
	s.Reason = reason
	if len(items) == 0 {
		s.SampledAt = nil
		s.Status = "unavailable"
		s.Reason = "No fresh native metric sample is available"
		if failedReads > 0 && failedReads == len(filters) {
			s.Reason = failureReason
		}
	}
	return s
}
