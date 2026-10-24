// Package capacity implements the deliberately small, fail-closed platform
// controller. It has no signing, provider-enrollment, storage or deletion API.
package capacity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

type Tier string

const (
	Launch Tier = "db-custom-1-3840"
	Medium Tier = "db-custom-2-8192"
	Large  Tier = "db-custom-4-16384"
)

var tiers = []Tier{Launch, Medium, Large}
var ErrConflict = errors.New("capacity settings conflict")
var ErrRejected = errors.New("capacity request rejected before acceptance")

type EvidenceError struct{ Code string }

func (e *EvidenceError) Error() string { return e.Code }
func evidenceGap(code string) error    { return &EvidenceError{Code: code} }

type Target struct {
	Network           string `json:"network"`
	Project           string `json:"project"`
	Region            string `json:"region"`
	WorkerPool        string `json:"workerPool"`
	WorkerUID         string `json:"workerUid"`
	WorkerRevision    string `json:"workerRevision"`
	SQLInstance       string `json:"sqlInstance"`
	SQLConnectionName string `json:"sqlConnectionName"`
	SQLCreateTime     string `json:"sqlCreateTime"`
	SourceRevision    string `json:"sourceRevision"`
}

func (t Target) WorkerName() string {
	return fmt.Sprintf("projects/%s/locations/%s/workerPools/%s", t.Project, t.Region, t.WorkerPool)
}

var resourceID = regexp.MustCompile(`^[a-z][a-z0-9-]{3,62}$`)
var sha256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)
var commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

func (t Target) Validate() error {
	if t.Network != "mainnet" || t.Region != "us-central1" || !resourceID.MatchString(t.Project) || !resourceID.MatchString(t.WorkerPool) || !resourceID.MatchString(t.SQLInstance) || t.WorkerUID == "" || len(t.WorkerUID) > 128 || t.WorkerRevision == "" || !commitRE.MatchString(t.SourceRevision) {
		return errors.New("capacity target must pin the approved network, region, resource identities and source revision")
	}
	if t.SQLConnectionName != t.Project+":"+t.Region+":"+t.SQLInstance {
		return errors.New("capacity SQL connection identity differs from target")
	}
	if _, err := time.Parse(time.RFC3339Nano, t.SQLCreateTime); err != nil {
		return errors.New("capacity SQL creation identity is required")
	}
	prefix := t.WorkerName() + "/revisions/"
	if !strings.HasPrefix(t.WorkerRevision, prefix) || !resourceID.MatchString(strings.TrimPrefix(t.WorkerRevision, prefix)) {
		return errors.New("capacity worker revision differs from target")
	}
	return nil
}

func (t Target) Fingerprint() string {
	b, _ := json.Marshal(t)
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

type Profile struct {
	Workers int  `json:"workers"`
	Tier    Tier `json:"tier"`
}

func (p Profile) Key() string { return fmt.Sprintf("workers=%d/sql=%s", p.Workers, p.Tier) }
func (p Profile) Valid() bool { return p.Workers >= 1 && p.Workers <= 2 && tierIndex(p.Tier) >= 0 }
func tierIndex(t Tier) int {
	for i, v := range tiers {
		if v == t {
			return i
		}
	}
	return -1
}

type Observation struct {
	At                 time.Time `json:"at"`
	TargetFingerprint  string    `json:"targetFingerprint"`
	Profile            Profile   `json:"profile"`
	WorkerETag         string    `json:"workerEtag"`
	SQLSettingsVersion int64     `json:"sqlSettingsVersion"`
	WorkerReconciling  bool      `json:"workerReconciling"`
	SQLOperationActive bool      `json:"sqlOperationActive"`
	WorkerIntent       string    `json:"workerIntent"`
	SQLIntent          string    `json:"sqlIntent"`
	Metrics            Metrics   `json:"metrics"`
}

// Nil is unknown, never a zero or a false assertion. Attribution and saturation
// are separately evidenced by the private SQL diagnostic producer.
type Metrics struct {
	At                 time.Time `json:"at"`
	WorkerCPU          *float64  `json:"workerCpu"`
	RunnableAgeSeconds *float64  `json:"runnableAgeSeconds"`
	SQLCPU             *float64  `json:"sqlCpu"`
	SQLAttributedDelay *bool     `json:"sqlAttributedDelay"`
	SQLBottleneck      *bool     `json:"sqlBottleneck"`
	ProviderBottleneck *bool     `json:"providerBottleneck"`
	Saturated          *bool     `json:"saturated"`
	LowerTierHeadroom  *bool     `json:"lowerTierHeadroom"`
}

func (m Metrics) Valid(now time.Time) bool {
	if m.At.IsZero() || m.At.After(now.Add(30*time.Second)) || now.Sub(m.At) > 10*time.Minute || m.SQLAttributedDelay == nil || m.SQLBottleneck == nil || m.ProviderBottleneck == nil || m.Saturated == nil || m.LowerTierHeadroom == nil {
		return false
	}
	for _, v := range []*float64{m.WorkerCPU, m.RunnableAgeSeconds, m.SQLCPU} {
		if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) || *v < 0 {
			return false
		}
	}
	// Cloud SQL can report more than 100% of reserved CPU; a finite overload
	// must remain eligible for the high-pressure policy.
	return *m.WorkerCPU <= 100
}

// Gross H730/USD forecast inputs, including explicit known-zero components.
// Credits/unknown shared allowances cannot silently make a forecast fit.
var CostComponents = []string{"sqlCompute", "sqlStorage", "backupRetained", "walPitr", "archiveStorage", "archiveVersions", "archiveOperations", "worker", "api", "console", "authorizer", "gateway", "egress", "provider", "controllerScheduler", "collectorRegistry", "observability", "dnsSecrets", "stackOverlap"}

type CostEvidence struct {
	Profile            Profile                     `json:"profile"`
	At                 time.Time                   `json:"at"`
	ReceiptSHA256      string                      `json:"receiptSha256"`
	Currency           string                      `json:"currency"`
	Hours              int                         `json:"hours"`
	Gross              bool                        `json:"gross"`
	FreeProvider       bool                        `json:"freeProvider"`
	ProviderEligible   *bool                       `json:"providerEligible"`
	ProviderMeterKnown bool                        `json:"providerMeterKnown"`
	Components         map[string]int64            `json:"componentsUsdMicros"`
	ProfileDeltas      map[string]map[string]int64 `json:"profileDeltasUsdMicros"`
}

func (c CostEvidence) Forecast(now time.Time, current, desired Profile) (int64, bool) {
	if c.Profile != current || c.At.IsZero() || c.At.After(now.Add(30*time.Second)) || now.Sub(c.At) > 48*time.Hour || !sha256RE.MatchString(c.ReceiptSHA256) || c.Currency != "USD" || c.Hours != 730 || !c.Gross || !c.FreeProvider || c.ProviderEligible == nil || !*c.ProviderEligible || !c.ProviderMeterKnown {
		return 0, false
	}
	delta := c.ProfileDeltas[desired.Key()]
	var total int64
	for _, k := range CostComponents {
		v, ok := c.Components[k]
		if !ok || v < 0 || v > 1_000_000_000_000 {
			return 0, false
		}
		if current != desired {
			d, known := delta[k]
			if !known || d < -v || d > 1_000_000_000_000 {
				return 0, false
			}
			v += d
		}
		total += v
	}
	return total, true
}

type Qualification struct {
	Profile             Profile   `json:"profile"`
	TargetFingerprint   string    `json:"targetFingerprint"`
	SourceRevision      string    `json:"sourceRevision"`
	ReceiptSHA256       string    `json:"receiptSha256"`
	QualifiedAt         time.Time `json:"qualifiedAt"`
	ExpiresAt           time.Time `json:"expiresAt"`
	MaxConnections      int64     `json:"maxConnections"`
	ConnectionBudgetOK  bool      `json:"connectionBudgetOk"`
	LowerHeadroomTested bool      `json:"lowerHeadroomTested"`
}

type Controls struct {
	Version        int64           `json:"version"`
	TargetHash     string          `json:"targetHash"`
	Armed          bool            `json:"armed"`
	DryRun         bool            `json:"dryRun"`
	Cost           CostEvidence    `json:"cost"`
	Qualifications []Qualification `json:"qualifications"`
}

type Stability struct {
	LastSample    time.Time `json:"lastSample"`
	LastMetricAt  time.Time `json:"lastMetricAt"`
	Profile       Profile   `json:"profile"`
	WorkerUp      time.Time `json:"workerUp"`
	WorkerDown    time.Time `json:"workerDown"`
	SQLUp         time.Time `json:"sqlUp"`
	SQLQuiet      time.Time `json:"sqlQuiet"`
	LastSQLResize time.Time `json:"lastSqlResize"`
}

type Decision struct {
	ID                string    `json:"id"`
	At                time.Time `json:"at"`
	Action            string    `json:"action"`
	Reason            string    `json:"reason"`
	Status            string    `json:"status"`
	Current           Profile   `json:"current"`
	Desired           Profile   `json:"desired"`
	MetricsAgeSeconds *float64  `json:"metricsAgeSeconds"`
	CostAgeSeconds    *float64  `json:"costAgeSeconds"`
	ForecastUSDMicros *int64    `json:"forecastUsdMicros"`
	AlertsUSD         []int     `json:"alertsUsd"`
	EvidenceGaps      []string  `json:"evidenceGaps"`
	Armed             bool      `json:"armed"`
	DryRun            bool      `json:"dryRun"`
}

type Intent struct {
	ID             string      `json:"id"`
	DecisionID     string      `json:"decisionId"`
	CreatedAt      time.Time   `json:"createdAt"`
	ControlVersion int64       `json:"controlVersion"`
	Action         string      `json:"action"`
	Before         Observation `json:"before"`
	Desired        Profile     `json:"desired"`
	Operation      string      `json:"operation"`
	Status         string      `json:"status"`
}

type Operation struct {
	Done      bool
	Failed    bool
	Ambiguous bool
	Profile   *Profile
}

// A mutation may be submitted only once. An uncertain response is reconciled,
// never replayed. All reads and writes must validate the exact pinned target.
type Platform interface {
	Observe(context.Context, Target) (Observation, error)
	Apply(context.Context, Target, Intent) (string, error)
	Reconcile(context.Context, Target, Intent) (Operation, error)
}
