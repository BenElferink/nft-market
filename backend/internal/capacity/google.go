package capacity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/api/googleapi"
	monitoring "google.golang.org/api/monitoring/v3"
	run "google.golang.org/api/run/v2"
	sqladmin "google.golang.org/api/sqladmin/v1beta4"
)

const intentAnnotation = "aggro.pro/capacity-intent"
const intentLabel = "aggro-capacity-intent"

// GooglePlatform uses only the pinned native Run/SQL/Monitoring APIs. It has no
// delete, storage, KMS, provider, scheduler or infrastructure creation method.
type GooglePlatform struct {
	run                *run.Service
	sql                *sqladmin.Service
	monitor            *monitoring.Service
	pool               *pgxpool.Pool
	controllerIdentity string
	allowMutations     bool
	now                func() time.Time
}

func NewGooglePlatform(ctx context.Context, pool *pgxpool.Pool, controllerIdentity string, allowMutations bool) (*GooglePlatform, error) {
	if pool == nil || !serviceAccountRE.MatchString(controllerIdentity) {
		return nil, errors.New("capacity platform requires a pinned controller identity and SQL pool")
	}
	r, err := run.NewService(ctx)
	if err != nil {
		return nil, errors.New("Cloud Run client unavailable")
	}
	s, err := sqladmin.NewService(ctx)
	if err != nil {
		return nil, errors.New("Cloud SQL client unavailable")
	}
	m, err := monitoring.NewService(ctx)
	if err != nil {
		return nil, errors.New("Cloud Monitoring client unavailable")
	}
	return &GooglePlatform{run: r, sql: s, monitor: m, pool: pool, controllerIdentity: controllerIdentity, allowMutations: allowMutations, now: time.Now}, nil
}

func (p *GooglePlatform) resources(ctx context.Context, t Target) (*run.GoogleCloudRunV2WorkerPool, *sqladmin.DatabaseInstance, error) {
	if err := t.Validate(); err != nil {
		return nil, nil, err
	}
	w, err := p.run.Projects.Locations.WorkerPools.Get(t.WorkerName()).Context(ctx).Do()
	if err != nil {
		return nil, nil, evidenceGap("worker_target_evidence_unavailable")
	}
	s, err := p.sql.Instances.Get(t.Project, t.SQLInstance).Context(ctx).Do()
	if err != nil {
		return nil, nil, evidenceGap("sql_target_evidence_unavailable")
	}
	if w.Name != t.WorkerName() || w.Uid != t.WorkerUID || w.LatestReadyRevision != t.WorkerRevision || w.LatestCreatedRevision != t.WorkerRevision || w.Template == nil || w.Scaling == nil || w.Etag == "" || w.Scaling.ManualInstanceCount < 1 || w.Scaling.ManualInstanceCount > 2 || w.DeleteTime != "" {
		return nil, nil, evidenceGap("worker_target_identity_or_profile_mismatch")
	}
	if !w.Reconciling && (w.TerminalCondition == nil || w.TerminalCondition.State != "CONDITION_SUCCEEDED" || w.Generation <= 0 || w.ObservedGeneration != w.Generation) {
		return nil, nil, evidenceGap("worker_readiness_evidence_missing")
	}
	if s.Name != t.SQLInstance || s.Project != t.Project || s.Region != t.Region || s.ConnectionName != t.SQLConnectionName || s.CreateTime != t.SQLCreateTime || s.DatabaseVersion != "POSTGRES_16" || s.Settings == nil || s.Settings.Edition != "ENTERPRISE" || s.Settings.AvailabilityType != "ZONAL" || s.Settings.SettingsVersion <= 0 || tierIndex(Tier(s.Settings.Tier)) < 0 || s.Settings.DataDiskSizeGb < 100 || s.Settings.DataDiskSizeGb > 500 || s.Settings.StorageAutoResize == nil || !*s.Settings.StorageAutoResize || s.Settings.StorageAutoResizeLimit != 500 || s.Settings.IpConfiguration == nil || s.Settings.IpConfiguration.Ipv4Enabled || s.Settings.IpConfiguration.PrivateNetwork == "" {
		return nil, nil, evidenceGap("sql_target_identity_or_profile_mismatch")
	}
	if s.State != "RUNNABLE" || s.Settings.ActivationPolicy != "ALWAYS" {
		return nil, nil, evidenceGap("sql_availability_evidence_missing")
	}
	return w, s, nil
}

func (p *GooglePlatform) sqlIdle(ctx context.Context, t Target) (bool, error) {
	// There is no status filter in the pinned/official API. Read all returned
	// history within ten bounded pages; completed history on page one is not an
	// active-operation signal, and an older PENDING row must not be overlooked.
	token := ""
	seen := map[string]bool{}
	for page := 0; page < 10; page++ {
		ops, err := p.sql.Operations.List(t.Project).Instance(t.SQLInstance).Location(t.Region).MaxResults(1000).PageToken(token).Context(ctx).Do()
		if err != nil {
			return false, evidenceGap("sql_operation_evidence_unavailable")
		}
		if len(ops.Items) > 1000 {
			return false, evidenceGap("sql_operation_scan_truncated")
		}
		for _, op := range ops.Items {
			if op.TargetProject != t.Project || op.TargetId != t.SQLInstance {
				return false, evidenceGap("sql_operation_target_mismatch")
			}
			switch op.Status {
			case "DONE":
			case "PENDING", "RUNNING":
				return false, nil
			default:
				return false, evidenceGap("sql_operation_status_unknown")
			}
		}
		if ops.NextPageToken == "" {
			return true, nil
		}
		if seen[ops.NextPageToken] || len(ops.NextPageToken) > 4096 {
			return false, evidenceGap("sql_operation_pagination_invalid")
		}
		seen[ops.NextPageToken] = true
		token = ops.NextPageToken
	}
	return false, evidenceGap("sql_operation_scan_truncated")
}

func (p *GooglePlatform) Observe(ctx context.Context, t Target) (Observation, error) {
	w, s, err := p.resources(ctx, t)
	if err != nil {
		return Observation{}, err
	}
	o := Observation{At: p.now().UTC(), TargetFingerprint: t.Fingerprint(), Profile: Profile{int(w.Scaling.ManualInstanceCount), Tier(s.Settings.Tier)}, WorkerETag: w.Etag, SQLSettingsVersion: s.Settings.SettingsVersion, WorkerReconciling: w.Reconciling, WorkerIntent: w.Annotations[intentAnnotation], SQLIntent: s.Settings.UserLabels[intentLabel]}
	idle, err := p.sqlIdle(ctx, t)
	if err != nil {
		return o, err
	}
	o.SQLOperationActive = !idle
	workerLabels := map[string]string{"project_id": t.Project, "location": t.Region, "worker_pool_name": t.WorkerPool, "revision_name": strings.TrimPrefix(t.WorkerRevision, t.WorkerName()+"/revisions/")}
	wcpu, wat, err := p.cpu(ctx, t.Project, "run.googleapis.com/container/cpu/utilizations", "cloud_run_worker_pool", workerLabels)
	if err != nil {
		return o, err
	}
	sqlLabels := map[string]string{"project_id": t.Project, "database_id": t.Project + ":" + t.SQLInstance, "region": t.Region}
	scpu, sat, err := p.cpu(ctx, t.Project, "cloudsql.googleapis.com/database/cpu/utilization", "cloudsql_database", sqlLabels)
	if err != nil {
		return o, err
	}
	var qat time.Time
	var age float64
	if p.pool == nil {
		return o, evidenceGap("queue_evidence_unavailable")
	}
	if err = p.pool.QueryRow(ctx, `SELECT observed_at,oldest_age_seconds FROM capacity_queue_age($1)`, t.Network).Scan(&qat, &age); err != nil {
		return o, evidenceGap("queue_evidence_unavailable")
	}
	at := wat
	if sat.Before(at) {
		at = sat
	}
	if qat.Before(at) {
		at = qat
	}
	o.Metrics = Metrics{At: at, WorkerCPU: &wcpu, SQLCPU: &scpu, RunnableAgeSeconds: &age}
	return o, nil
}

func (p *GooglePlatform) cpu(ctx context.Context, project, metricType, resourceType string, labels map[string]string) (float64, time.Time, error) {
	now := p.now().UTC()
	filter := fmt.Sprintf("metric.type=%q AND resource.type=%q", metricType, resourceType)
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		filter += fmt.Sprintf(" AND resource.labels.%s=%q", k, labels[k])
	}
	kind, valueType := "GAUGE", "DOUBLE"
	if resourceType == "cloud_run_worker_pool" {
		kind, valueType = "DELTA", "DISTRIBUTION"
	}
	// Raw FULL points preserve the worker DELTA/DISTRIBUTION mean. ALIGN_MEAN
	// accepts numeric inputs only and is not valid for this native descriptor.
	r, err := p.monitor.Projects.TimeSeries.List("projects/" + project).Filter(filter).IntervalStartTime(now.Add(-10 * time.Minute).Format(time.RFC3339Nano)).IntervalEndTime(now.Format(time.RFC3339Nano)).View("FULL").PageSize(1000).Context(ctx).Do()
	if err != nil || len(r.TimeSeries) == 0 || r.NextPageToken != "" {
		return 0, time.Time{}, evidenceGap("cpu_evidence_missing_or_truncated")
	}
	var maximum float64
	at := now
	for _, series := range r.TimeSeries {
		if series.Metric == nil || series.Metric.Type != metricType || series.Resource == nil || series.Resource.Type != resourceType || series.MetricKind != kind || series.ValueType != valueType {
			return 0, time.Time{}, evidenceGap("cpu_descriptor_or_target_mismatch")
		}
		for k, v := range labels {
			if series.Resource.Labels[k] != v {
				return 0, time.Time{}, evidenceGap("cpu_resource_identity_mismatch")
			}
		}
		if len(r.TimeSeries) > 20 || len(series.Points) == 0 || len(series.Points) > 1000 || series.Points[0].Interval == nil || series.Points[0].Value == nil {
			return 0, time.Time{}, evidenceGap("cpu_sample_missing")
		}
		point := series.Points[0]
		stamp, e := time.Parse(time.RFC3339Nano, point.Interval.EndTime)
		if e != nil {
			return 0, time.Time{}, evidenceGap("cpu_sample_time_invalid")
		}
		var v float64
		switch {
		case valueType == "DOUBLE" && point.Value.DoubleValue != nil:
			v = *point.Value.DoubleValue
		case valueType == "DISTRIBUTION" && point.Value.DistributionValue != nil && point.Value.DistributionValue.Count > 0:
			v = point.Value.DistributionValue.Mean
		default:
			return 0, time.Time{}, evidenceGap("cpu_value_unknown")
		}
		// Cloud SQL documents valid utilization above 1.0. Preserve overload as
		// pressure; only the worker descriptor uses the normalized upper bound.
		if v < 0 || (resourceType == "cloud_run_worker_pool" && v > 1) || math.IsNaN(v) || math.IsInf(v*100, 0) || stamp.After(now.Add(30*time.Second)) || now.Sub(stamp) > 10*time.Minute {
			return 0, time.Time{}, evidenceGap("cpu_sample_stale_or_invalid")
		}
		maximum = max(maximum, v*100)
		if stamp.Before(at) {
			at = stamp
		}
	}
	return maximum, at, nil
}

func (p *GooglePlatform) Apply(ctx context.Context, t Target, i Intent) (string, error) {
	if !p.allowMutations {
		return "", ErrRejected
	}
	if !sha256RE.MatchString(i.Before.TargetFingerprint) || i.Before.TargetFingerprint != t.Fingerprint() || len(i.ID) != 32 || !i.Desired.Valid() {
		return "", ErrRejected
	}
	w, s, err := p.resources(ctx, t)
	if err != nil {
		return "", fmt.Errorf("%w: target unavailable", ErrRejected)
	}
	current := Profile{int(w.Scaling.ManualInstanceCount), Tier(s.Settings.Tier)}
	if current != i.Before.Profile || w.Etag != i.Before.WorkerETag || s.Settings.SettingsVersion != i.Before.SQLSettingsVersion || w.Reconciling {
		return "", ErrConflict
	}
	if i.Action == "worker" {
		if i.Desired.Tier != current.Tier || abs(i.Desired.Workers-current.Workers) != 1 {
			return "", ErrRejected
		}
		annotations := copyMap(w.Annotations)
		annotations[intentAnnotation] = i.ID
		body := &run.GoogleCloudRunV2WorkerPool{Name: t.WorkerName(), Etag: w.Etag, Scaling: &run.GoogleCloudRunV2WorkerPoolScaling{ManualInstanceCount: int64(i.Desired.Workers)}, Annotations: annotations}
		op, e := p.run.Projects.Locations.WorkerPools.Patch(t.WorkerName(), body).UpdateMask("scaling.manualInstanceCount,annotations").Context(ctx).Do()
		if e != nil {
			return "", classifyMutation(e)
		}
		if !strings.HasPrefix(op.Name, "projects/"+t.Project+"/locations/"+t.Region+"/operations/") {
			return "", errors.New("worker operation identity unavailable")
		}
		return op.Name, nil
	}
	if i.Action != "sql" || i.Desired.Workers != current.Workers || abs(tierIndex(i.Desired.Tier)-tierIndex(current.Tier)) != 1 {
		return "", ErrRejected
	}
	idle, e := p.sqlIdle(ctx, t)
	if e != nil {
		return "", fmt.Errorf("%w: SQL operation observation unavailable", ErrRejected)
	}
	if !idle {
		return "", ErrConflict
	}
	labels := copyMap(s.Settings.UserLabels)
	labels[intentLabel] = i.ID
	body := &sqladmin.DatabaseInstance{Settings: &sqladmin.Settings{Tier: string(i.Desired.Tier), SettingsVersion: s.Settings.SettingsVersion, UserLabels: labels}}
	op, e := p.sql.Instances.Patch(t.Project, t.SQLInstance, body).Context(ctx).Do()
	if e != nil {
		return "", classifyMutation(e)
	}
	if op.Name == "" || op.TargetProject != t.Project || op.TargetId != t.SQLInstance {
		return "", errors.New("SQL operation identity unavailable")
	}
	return op.Name, nil
}

func (p *GooglePlatform) Reconcile(ctx context.Context, t Target, i Intent) (Operation, error) {
	if i.Before.TargetFingerprint != t.Fingerprint() || !i.Desired.Valid() {
		return Operation{Ambiguous: true}, nil
	}
	w, s, err := p.resources(ctx, t)
	if err != nil {
		return Operation{}, err
	}
	current := Profile{int(w.Scaling.ManualInstanceCount), Tier(s.Settings.Tier)}
	marker := s.Settings.UserLabels[intentLabel]
	if i.Action == "worker" {
		marker = w.Annotations[intentAnnotation]
	}
	if i.Operation == "" {
		if marker == i.ID && current == i.Desired && !w.Reconciling {
			if i.Action == "sql" {
				idle, e := p.sqlIdle(ctx, t)
				if e != nil {
					return Operation{}, e
				}
				if !idle {
					return Operation{}, nil
				}
			}
			return Operation{Done: true, Profile: &current}, nil
		}
		return Operation{Ambiguous: true}, nil
	}
	if i.Action == "worker" {
		prefix := "projects/" + t.Project + "/locations/" + t.Region + "/operations/"
		if !strings.HasPrefix(i.Operation, prefix) || strings.TrimPrefix(i.Operation, prefix) == "" || strings.Contains(strings.TrimPrefix(i.Operation, prefix), "/") {
			return Operation{Ambiguous: true}, nil
		}
		op, e := p.run.Projects.Locations.Operations.Get(i.Operation).Context(ctx).Do()
		if e != nil {
			return Operation{}, errors.New("worker operation observation unavailable")
		}
		// UpdateWorkerPool declares WorkerPool for both its Any metadata and
		// response. It does not use the generic {target} operation metadata.
		var metadata struct {
			Type string `json:"@type"`
			Name string `json:"name"`
			UID  string `json:"uid"`
		}
		if op.Name != i.Operation || json.Unmarshal(op.Metadata, &metadata) != nil || metadata.Type != "type.googleapis.com/google.cloud.run.v2.WorkerPool" || metadata.Name != t.WorkerName() || metadata.UID != t.WorkerUID {
			return Operation{Ambiguous: true}, nil
		}
		if !op.Done {
			return Operation{}, nil
		}
		if op.Error != nil {
			if !w.Reconciling && (current == i.Before.Profile || current == i.Desired) {
				return Operation{Done: true, Failed: true, Profile: &current}, nil
			}
			return Operation{Ambiguous: true}, nil
		}
		if marker != i.ID || current != i.Desired || w.Reconciling {
			return Operation{Ambiguous: true}, nil
		}
		return Operation{Done: true, Profile: &current}, nil
	}
	if i.Action != "sql" || strings.ContainsAny(i.Operation, "/ ?#") {
		return Operation{Ambiguous: true}, nil
	}
	op, e := p.sql.Operations.Get(t.Project, i.Operation).Context(ctx).Do()
	if e != nil {
		return Operation{}, errors.New("SQL operation observation unavailable")
	}
	if op.TargetProject != t.Project || op.TargetId != t.SQLInstance || op.OperationType != "UPDATE" || op.User != p.controllerIdentity {
		return Operation{Ambiguous: true}, nil
	}
	if op.Status != "DONE" {
		return Operation{}, nil
	}
	idle, e := p.sqlIdle(ctx, t)
	if e != nil {
		return Operation{}, e
	}
	if !idle {
		return Operation{}, nil
	}
	if op.Error != nil {
		if current == i.Before.Profile || current == i.Desired {
			return Operation{Done: true, Failed: true, Profile: &current}, nil
		}
		return Operation{Ambiguous: true}, nil
	}
	if marker != i.ID || current != i.Desired {
		return Operation{Ambiguous: true}, nil
	}
	return Operation{Done: true, Profile: &current}, nil
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
func copyMap(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	return out
}
func classifyMutation(err error) error {
	var e *googleapi.Error
	if errors.As(err, &e) {
		if e.Code == 409 || e.Code == 412 {
			return ErrConflict
		}
		if e.Code == 400 || e.Code == 401 || e.Code == 403 || e.Code == 404 {
			return ErrRejected
		}
	}
	return errors.New("capacity dispatch response uncertain")
}
