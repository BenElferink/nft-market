// Package loadqualification executes a small local SQL/API smoke. Its evidence
// is intentionally incompatible with an armed controller qualification receipt.
package loadqualification

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"time"

	"github.com/benelferink/nft-market/backend/internal/api"
	"github.com/benelferink/nft-market/backend/internal/capacity"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/rehearsal"
)

const MaxRequests = 160
const Concurrency = 2
const ResponseBytes = 256 * 1024
const RequestBytes = 4096
const QueueJobs = 8
const TotalTimeout = 85 * time.Second
const HTTPTimeout = 30 * time.Second
const RequestTimeout = 3 * time.Second

type Limits struct {
	TotalSeconds  int   `json:"totalSeconds"`
	HTTPSeconds   int   `json:"httpSeconds"`
	Requests      int   `json:"requests"`
	Concurrency   int   `json:"concurrency"`
	RequestBytes  int   `json:"requestBodyBytes"`
	ResponseBytes int   `json:"responseBodyBytes"`
	PerRequestMS  int64 `json:"perRequestMs"`
	QueueJobs     int   `json:"queueJobs"`
}

func HardLimits() Limits {
	return Limits{85, 30, MaxRequests, Concurrency, RequestBytes, ResponseBytes, RequestTimeout.Milliseconds(), QueueJobs}
}

type Build struct {
	Revision     *string `json:"revision"`
	Modified     *bool   `json:"worktreeModified"`
	GoVersion    string  `json:"goVersion"`
	OS           string  `json:"os"`
	Arch         string  `json:"arch"`
	LogicalCPUs  int     `json:"logicalCpus"`
	GOMAXPROCS   int     `json:"gomaxprocs"`
	APIPlacement string  `json:"apiPlacement"`
}

func BuildInfo() Build {
	b := Build{GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH, LogicalCPUs: runtime.NumCPU(), GOMAXPROCS: runtime.GOMAXPROCS(0), APIPlacement: "host process; not a Cloud Run resource profile"}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				v := s.Value
				b.Revision = &v
			}
			if s.Key == "vcs.modified" {
				v := s.Value == "true"
				b.Modified = &v
			}
		}
	}
	return b
}

type FutureWorkload struct {
	ID                 string `json:"id"`
	Sessions           int    `json:"simultaneousBrowserSessions"`
	RequestsPerSecond  int    `json:"requestsPerSecond"`
	WorkflowsPerSecond int    `json:"transactionWorkflowsPerSecond"`
	Seconds            int    `json:"seconds"`
	Executed           bool   `json:"executed"`
}
type Plan struct {
	Kind                      string             `json:"kind"`
	LowTrafficViewersPerDay   []int              `json:"lowTrafficViewersPerDay"`
	FutureDailyUsers          int                `json:"futureDailyUsers"`
	ModeledDailySubmissions   int                `json:"modeledDailySubmissions"`
	Workloads                 []FutureWorkload   `json:"futureWorkloads"`
	SLO                       map[string]float64 `json:"targetSlo"`
	Limits                    Limits             `json:"localSmokeLimits"`
	TargetExecutionAuthorized bool               `json:"targetExecutionAuthorized"`
}

func Planned() Plan {
	return Plan{"load-plan-only", []int{10, 100}, 10000, 1000, []FutureWorkload{
		{"browsing-steady", 1000, 200, 0, 3600, false}, {"popular-burst", 1000, 500, 0, 300, false}, {"transaction-workflows", 0, 0, 2, 300, false},
	}, map[string]float64{"cachedP95Ms": 300, "uncachedP95Ms": 1000, "preparationP95Ms": 5000, "popularCacheHitFraction": 0.95}, HardLimits(), false}
}

type Phase struct {
	Name               string                   `json:"name"`
	Planned            int                      `json:"plannedRequests"`
	Attempted          int                      `json:"attemptedRequests"`
	Status             map[int]int              `json:"statusCounts"`
	Errors             int                      `json:"transportOrValidationErrors"`
	ResponseBytes      int64                    `json:"responseBytes"`
	DistinctKeys       int                      `json:"distinctRequestKeys"`
	P50MS              *float64                 `json:"p50Ms"`
	P95MS              *float64                 `json:"p95Ms"`
	CachedOnlyP95MS    *float64                 `json:"cachedOnlyP95Ms"`
	UncachedOnlyP95MS  *float64                 `json:"uncachedOnlyP95Ms"`
	Cache              api.PublicReadCacheStats `json:"originCacheDelta"`
	PopularHitFraction *float64                 `json:"popularHitFraction"`
	ElapsedMS          float64                  `json:"elapsedMs"`
}
type QueueEvidence struct {
	Scope                     string          `json:"scope"`
	Enqueued                  int             `json:"enqueued"`
	PendingDuplicatesRejected int             `json:"pendingDuplicatesRejected"`
	Completed                 int             `json:"completed"`
	Before                    []queue.Metrics `json:"before"`
	After                     []queue.Metrics `json:"after"`
}
type PoolEvidence struct {
	MaxConnections     int32   `json:"maxConnections"`
	Acquisitions       int64   `json:"acquisitions"`
	WaitedAcquisitions int64   `json:"waitedAcquisitions"`
	AcquireMS          float64 `json:"acquireMs"`
	Scope              string  `json:"scope"`
}
type Report struct {
	SchemaVersion               int                   `json:"schemaVersion"`
	Kind                        string                `json:"kind"`
	StartedAt                   time.Time             `json:"startedAt"`
	CompletedAt                 time.Time             `json:"completedAt"`
	LocalExecutionPassed        bool                  `json:"localExecutionPassed"`
	FailureCode                 string                `json:"failureCode,omitempty"`
	Build                       Build                 `json:"build"`
	Limits                      Limits                `json:"limits"`
	FixtureName                 Fixture               `json:"fixtureName"`
	Dataset                     DatasetEvidence       `json:"dataset"`
	LocalSQL                    LocalSQLEvidence      `json:"localSqlEvidence"`
	ActualAPISQLProfile         QueryProfileEvidence  `json:"actualApiSqlProfile"`
	Mixed                       *MixedEvidence        `json:"mixed"`
	PostgreSQLVersion           string                `json:"postgresqlVersion,omitempty"`
	SQLMaxConnections           int                   `json:"localSqlMaxConnections"`
	FixtureSHA256               string                `json:"fixtureSha256,omitempty"`
	FixtureRows                 map[string]int64      `json:"fixtureRows,omitempty"`
	FixtureScope                string                `json:"fixtureScope"`
	Migrations                  []rehearsal.Migration `json:"migrations,omitempty"`
	Phases                      []Phase               `json:"phases"`
	Queue                       QueueEvidence         `json:"queue"`
	Pool                        PoolEvidence          `json:"apiPool"`
	OriginalClaimGuardsTested   bool                  `json:"originalClaimGuardsTested"`
	EconomicInvariantsUnchanged bool                  `json:"economicInvariantsUnchanged"`
	LocalSLO                    map[string]string     `json:"localSloObservations"`
	TargetProfilesQualified     bool                  `json:"targetProfilesQualified"`
	MissingMetrics              map[string]any        `json:"unmeasuredTargetMetrics"`
}

var missing = []string{"providerSessionsAndRequests", "providerEligibilityAndMeter", "sqlWaitAttribution", "queueFreshnessAndChainEvidenceUnderRealIngestion", "cloudRunColdStartDistribution", "requestServicesScaleToZeroWithContinuousWorker", "revisionOverlapAndReconnection", "targetMaxConnectionsAndDiskHeadroom", "transactionPreparationAndSubmissionCapacity", "nativeSevenDayPitrRpoRto", "skuUsageAndBackupWalArchiveChurn", "singleZoneOutageRecovery"}

func MissingMetrics() map[string]any {
	m := map[string]any{}
	for _, k := range missing {
		m[k] = nil
	}
	return m
}

type ProfileEvidence struct {
	Profile                   capacity.Profile `json:"profile"`
	AutomaticSelectionAllowed bool             `json:"automaticSelectionAllowed"`
	Status                    string           `json:"status"`
	TargetFingerprint         *string          `json:"targetFingerprint"`
	QualifiedAt               *time.Time       `json:"qualifiedAt"`
	Missing                   []string         `json:"missingEvidence"`
}
type EvidenceMap struct {
	SchemaVersion           int               `json:"schemaVersion"`
	Kind                    string            `json:"kind"`
	GeneratedAt             time.Time         `json:"generatedAt"`
	Build                   Build             `json:"build"`
	Plan                    Plan              `json:"plan"`
	LocalFixtureName        Fixture           `json:"localFixtureName"`
	Profiles                []ProfileEvidence `json:"profiles"`
	LocalSmokeReceiptSHA256 *string           `json:"localSmokeReceiptSha256"`
	LocalSmokeExecuted      bool              `json:"localSmokeExecuted"`
	TargetGates             map[string]string `json:"targetGates"`
	CostComponents          map[string]*int64 `json:"measuredMonthlyUsdMicros"`
	ControllerPublication   any               `json:"controllerPublication"`
}

func ProfileMap(receipt *string, executed bool) EvidenceMap {
	m, _ := ProfileMapForFixture(receipt, executed, SmokeFixture)
	return m
}

// ProfileMapForFixture binds only local evidence. Every target profile remains
// unqualified, regardless of the chosen synthetic dataset or local result.
func ProfileMapForFixture(receipt *string, executed bool, fixture Fixture) (EvidenceMap, error) {
	limits, err := LimitsForFixture(fixture)
	if err != nil {
		return EvidenceMap{}, err
	}
	plan := Planned()
	plan.Limits = limits
	m := EvidenceMap{SchemaVersion: 1, Kind: "local-profile-evidence-map", GeneratedAt: time.Now().UTC(), Build: BuildInfo(), Plan: plan, LocalFixtureName: fixture,
		LocalSmokeReceiptSHA256: receipt, LocalSmokeExecuted: executed,
		TargetGates: map[string]string{"NFT-196": "requires separate combined QA/security acceptance", "NFT-192": "local logical recovery accepted; target PITR/privileges/headroom still required", "NFT-197": "requires authorized exact-target load/cost/profile proof"}, CostComponents: map[string]*int64{}}
	for _, tier := range []capacity.Tier{capacity.Launch, capacity.Medium, capacity.Large} {
		for workers := 1; workers <= 2; workers++ {
			m.Profiles = append(m.Profiles, ProfileEvidence{capacity.Profile{Workers: workers, Tier: tier}, false, "unqualified", nil, nil, append([]string(nil), missing...)})
		}
	}
	for _, k := range capacity.CostComponents {
		m.CostComponents[k] = nil
	}
	return m, nil
}
func percentile(values []float64, quantile float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	v := append([]float64(nil), values...)
	sort.Float64s(v)
	i := int(float64(len(v)) * quantile)
	if float64(i) < float64(len(v))*quantile {
		i++
	}
	i--
	if i < 0 {
		i = 0
	}
	if i >= len(v) {
		i = len(v) - 1
	}
	return &v[i]
}
func WriteJSON(dir, name string, value any) ([]byte, error) {
	p, err := rehearsal.ArtifactPath(dir, name)
	if err != nil {
		return nil, err
	}
	if filepath.Base(name) != name {
		return nil, os.ErrInvalid
	}
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	b = append(b, '\n')
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err = f.Write(b); err != nil {
		return nil, err
	}
	if err = f.Sync(); err != nil {
		return nil, err
	}
	return b, nil
}
