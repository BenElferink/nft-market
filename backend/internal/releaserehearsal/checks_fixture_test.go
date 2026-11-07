package releaserehearsal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"io"
	"net/http"
	"strconv"
	"strings"

	"time"

	"github.com/benelferink/nft-market/backend/internal/admin"
)

type recoveryAttempt struct {
	token       string
	started     time.Time
	finished    *time.Time
	outcomes    []string
	fingerprint string
}
type recoveryState struct {
	id, state, attempts, predecessor, predecessorToken string
	retry                                              time.Time
	resolved                                           *time.Time
	history                                            []recoveryAttempt
}
type jobState struct {
	id, queue, payload, key string
	maxAttempts, attempts   int
	claim                   int64
}
type observation struct {
	cohort                                                                        cohort
	height, slot                                                                  int64
	hash, watch, quantity                                                         string
	mintRows, transactionRows                                                     int
	apiStatus, apiItems                                                           int
	apiShapeKnown                                                                 bool
	sourceOwner                                                                   string
	sourceFence                                                                   int64
	sourceUntil                                                                   *time.Time
	workerReady                                                                   bool
	workerAt                                                                      *time.Time
	marketFinished                                                                bool
	portOwner, portToken                                                          string
	portUsable                                                                    *time.Time
	recovery                                                                      recoveryState
	jobs                                                                          []jobState
	apiReady, apiExact, apiDisarmed, consoleReady, authenticated, collectorActual bool
	collectorSample, collectorChecked                                             *time.Time
	collectorRecoveryState                                                        string
	observerLive                                                                  bool
	disconnected                                                                  bool
}
type backendIdentity struct {
	pid               int32
	start             time.Time
	role, application string
}

type controller struct {
	fixture             *fixture
	peer                *fixturePeer
	client              *http.Client
	cookie              *http.Cookie
	anonymousDenied     bool
	cachedEpisode       string
	apiStatus, apiItems int
	apiShapeKnown       bool
	initial             *observation
	failed              *recoveryState
	restarted           bool
	crashed             bool
	initialCollector    *time.Time
	disconnectAt        *time.Time
	targets             []backendIdentity
	terminated          int
}

// The caller holds the controller lock. Separating evidence assessment permits
// malformed/stale/ordering regressions without a live database or containers.
func (c *controller) assess(phase string, sample observation) Receipt {
	out := receipt(phase, "not-ready")
	out.Facts = c.facts(sample)
	out.Checks = []Check{
		{"preserved-whole-row-cohort", sample.cohort == c.fixture.baseline},
		{"exact-checkpoint-and-single-mint-effect", sample.height == 2 && sample.slot == fixtureSlot+1 && sample.hash == mintedHash && sample.watch == c.fixture.watchHash && sample.quantity == "1" && sample.mintRows == 1},
		{"unwatched-mint-transaction-not-retained", sample.transactionRows == 0},
		{"api-readiness", sample.apiReady}, {"api-exact-economic-selector", sample.apiExact && sample.apiStatus == 200 && sample.apiShapeKnown && sample.apiItems == 1}, {"api-signing-and-trading-disarmed", sample.apiDisarmed},
		{"console-readiness-and-served-assets", sample.consoleReady}, {"actual-console-authentication", sample.authenticated},
		{"actual-collector-cache-clocks", sample.collectorActual && sample.observerLive},
		{"local-provider-session-cap", c.peer.peak.Load() <= 1},
	}
	if c.initial != nil {
		out.Checks = append(out.Checks, Check{"original-job-identities-and-budgets-retained", originalJobsRetained(c.initial.jobs, sample.jobs)})
	}
	switch phase {
	case "initial":
		out.Checks = append(out.Checks, Check{"real-worker-and-market-progress", workerLive(sample) && sample.marketFinished},
			Check{"no-failure-injection-before-baseline", c.peer.injected.Load() == 0 && !c.peer.armed.Load()})
		if finish(out).Passed {
			c.peer.gatePermitted.Store(true)
		}
		out.Checks = append(out.Checks, Check{"live-gated-provider-turn-before-hard-crash", c.peer.gating.Load() && c.peer.active.Load() == 1 && sample.portOwner != "" && sample.portUsable != nil && time.Until(*sample.portUsable) >= 3*time.Second})
		out = finish(out)
		if out.Passed {
			out.Facts = c.facts(sample)
			if out.Facts.ActiveSessions != 1 || !out.Facts.SyntheticInitialGate {
				out.Passed = false
				out.Code = "not-ready"
			}
		}
		if out.Passed && c.initial == nil {
			copy := sample
			c.initial = &copy
			c.initialCollector = sample.collectorSample
		}
	case "crashed":
		out.Checks = append(out.Checks, Check{"initial-baseline-established", c.initial != nil}, Check{"old-physical-fixture-socket-gone", c.peer.active.Load() == 0})
		if c.initial != nil {
			out.Checks = append(out.Checks, Check{"exact-unreleased-predecessor-retained", sample.portOwner == c.initial.portOwner && sample.portToken == c.initial.portToken && sample.portOwner != ""}, Check{"old-source-owner-not-replaced", sample.sourceOwner == c.initial.sourceOwner && sample.sourceFence == c.initial.sourceFence})
		}
		out = finish(out)
		if out.Passed && !c.crashed {
			if !c.peer.armOnce() {
				out.Passed = false
				out.Code = "failure-injection-unavailable"
			} else {
				c.crashed = true
			}
		}
	case "failed":
		failure, hasFailure := transportFailure(sample.recovery)
		matches := c.initial != nil && sample.recovery.predecessor == c.initial.portOwner && sample.recovery.predecessorToken == c.initial.portToken
		out.Checks = append(out.Checks, Check{"one-journaled-upgrade-failure", c.crashed && c.peer.injected.Load() == 1}, Check{"native-durable-transport-failure", hasFailure && matches && sample.recovery.resolved == nil && sample.recovery.state == "retrying"},
			Check{"native-one-second-backoff-preserved", hasFailure && failure.finished != nil && !sample.recovery.retry.Before(failure.finished.Add(time.Second))},
			Check{"collector-observed-unresolved-recovery", sample.collectorRecoveryState == "retrying" && later(sample.collectorSample, c.initialCollector)})
		out = finish(out)
		if out.Passed && c.failed == nil {
			copy := sample.recovery
			c.failed = &copy
		}
	case "restarted":
		out.Checks = append(out.Checks, Check{"native-source-fence-takeover", c.initial != nil && workerLive(sample) && sample.sourceOwner != c.initial.sourceOwner && sample.sourceFence > c.initial.sourceFence},
			Check{"same-recovery-lineage-and-deadline", recoveryContinued(c.failed, sample.recovery)}, Check{"collector-observed-resolution", sample.collectorRecoveryState == "resolved" && later(sample.collectorSample, c.initialCollector)})
		out = finish(out)
		if out.Passed {
			c.restarted = true
		}
	case "sql-disconnected", "final":
		out.Checks = append(out.Checks, Check{"one-owned-connection-loss-operation", c.restarted && c.disconnectAt != nil && len(c.targets) >= 4 && c.terminated > 0},
			Check{"exact-old-backend-identities-gone", sample.disconnected}, Check{"worker-reconnected-or-journaled-replacement-ready", workerLive(sample) && later(sample.workerAt, c.disconnectAt)},
			Check{"collector-resampled-after-connection-loss", sample.collectorActual && later(sample.collectorSample, c.disconnectAt)}, Check{"first-recovery-history-and-deadline-retained", recoveryContinued(c.failed, sample.recovery)})
		out = finish(out)
	default:
		out.Code = "invalid-phase"
	}
	return out
}

func finish(out Receipt) Receipt {
	out.Passed = len(out.Checks) > 0
	for _, check := range out.Checks {
		if !check.Passed {
			out.Passed = false
		}
	}
	if out.Passed {
		out.Code = "none"
	}
	return out
}
func later(value, baseline *time.Time) bool {
	return value != nil && baseline != nil && value.After(*baseline)
}
func workerLive(sample observation) bool {
	return sample.workerReady && freshClock(sample.workerAt) && sample.sourceUntil != nil && sample.sourceUntil.After(time.Now()) && sample.sourceOwner != ""
}

func freshClock(value *time.Time) bool {
	now := time.Now()
	return value != nil && value.Year() >= 2000 && !value.After(now) && now.Sub(*value) < 35*time.Second
}
func originalJobsRetained(original, current []jobState) bool {
	if len(original) == 0 || len(original) > 64 || len(current) > 64 {
		return false
	}
	byID := map[string]jobState{}
	for _, job := range current {
		byID[job.id] = job
	}
	for _, old := range original {
		job, ok := byID[old.id]
		if !ok || job.queue != old.queue || job.payload != old.payload || job.key != old.key || job.maxAttempts != old.maxAttempts || job.claim < old.claim || job.attempts < 0 || job.attempts > job.maxAttempts {
			return false
		}
	}
	return true
}
func transportFailure(recovery recoveryState) (recoveryAttempt, bool) {
	for _, attempt := range recovery.history {
		for _, kind := range attempt.outcomes {
			if kind == "transport" && attempt.finished != nil {
				return attempt, true
			}
		}
	}
	return recoveryAttempt{}, false
}
func recoveryContinued(before *recoveryState, after recoveryState) bool {
	if before == nil || after.id != before.id || after.predecessor != before.predecessor || after.predecessorToken != before.predecessorToken || after.resolved == nil || after.state != "resolved" || !after.retry.Equal(before.retry) {
		return false
	}
	afterCount, err := strconv.ParseInt(after.attempts, 10, 64)
	beforeCount, e := strconv.ParseInt(before.attempts, 10, 64)
	if err != nil || e != nil || afterCount <= beforeCount {
		return false
	}
	failure, ok := transportFailure(*before)
	if !ok {
		return false
	}
	retained, ready := false, false
	for _, attempt := range after.history {
		if attempt.token == failure.token && attempt.fingerprint == failure.fingerprint {
			retained = true
		}
		for _, kind := range attempt.outcomes {
			if kind == "ready" && !attempt.started.Before(after.retry) && attempt.finished != nil && !attempt.finished.Before(attempt.started) && !attempt.finished.After(*after.resolved) {
				ready = true
			}
		}
	}
	return retained && ready
}

func (c *controller) facts(sample observation) Facts {
	f := Facts{BaselineIdentity: c.fixture.baselineID, PreservedRows: sample.cohort.rows, CohortSHA256: sample.cohort.hash, CheckpointHeight: sample.height, CheckpointSlot: sample.slot, CheckpointHash: sample.hash, WatchHash: sample.watch, MintQuantity: sample.quantity, MintRows: sample.mintRows, TransactionRows: sample.transactionRows, APIListingStatus: sample.apiStatus, APIListingItems: sample.apiItems, APIListingShapeKnown: sample.apiShapeKnown,
		SourceOwnerSHA256: digest(sample.sourceOwner), SourceFenceSHA256: digest(fmt.Sprint(sample.sourceFence)), SourceLeaseUntil: sample.sourceUntil, WorkerReady: sample.workerReady, WorkerObservedAt: sample.workerAt,
		RecoveryEpisodeID: sample.recovery.id, RecoveryState: sample.recovery.state, RecoveryAttempts: sample.recovery.attempts,
		ActiveSessions: c.peer.active.Load(), PeakSessions: c.peer.peak.Load(), InjectedUpgradeFailures: c.peer.injected.Load(), SyntheticInitialGate: c.peer.gating.Load(), SyntheticOverlapRejections: c.peer.overlapRejections.Load(), CollectorSampledAt: sample.collectorSample, CollectorCheckedAt: sample.collectorChecked, ObserverLeaseLive: sample.observerLive,
		DisconnectedTargets: len(c.targets), DisconnectionProved: sample.disconnected}
	if sample.recovery.id != "" {
		f.RecoveryRetryAt = &sample.recovery.retry
		f.RecoveryRetryDue = !sample.recovery.retry.After(time.Now())
	}
	for _, a := range sample.recovery.history {
		for _, kind := range a.outcomes {
			if kind == "transport" {
				f.RecoveryFailures++
			}
			if kind == "ready" {
				f.RecoveryReady++
			}
		}
	}
	return f
}

func (c *controller) request(ctx context.Context, method, url string, body []byte, cookie *http.Cookie) (int, []byte, *http.Cookie) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://"+consoleAddress)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	response, err := c.client.Do(req)
	if err != nil {
		return 0, nil, nil
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse {
		return 0, nil, nil
	}
	var session *http.Cookie
	for _, candidate := range response.Cookies() {
		if candidate.Name == "console_dev_session" && len(candidate.Value) == 64 {
			session = candidate
		}
	}
	return response.StatusCode, raw, session
}

func exactListingPage(raw []byte) (bool, int, bool) {
	var page struct {
		Items []struct {
			ID     string  `json:"id"`
			Chain  string  `json:"chain"`
			Venue  string  `json:"venue"`
			Policy string  `json:"collectionPolicyId"`
			Price  string  `json:"priceLovelace"`
			Seller string  `json:"seller"`
			Name   string  `json:"name"`
			Image  *string `json:"image"`
			Asset  struct {
				Unit     string `json:"unit"`
				Policy   string `json:"policyId"`
				Name     string `json:"assetName"`
				Quantity string `json:"quantity"`
			} `json:"asset"`
			UTxO struct {
				Hash  string  `json:"txHash"`
				Index *uint32 `json:"index"`
			} `json:"utxo"`
		} `json:"items"`
	}
	if json.Unmarshal(raw, &page) != nil || page.Items == nil || len(page.Items) > 100 {
		return false, 0, false
	}
	if len(page.Items) != 1 {
		return false, len(page.Items), true
	}
	item := page.Items[0]
	return item.ID == "nft321-preserved-listing" && item.Chain == "cardano" && item.Venue == "aggro" && item.Policy == fixturePolicy && item.Price == "9007199254740993" && item.Seller == "nft321-synthetic-seller" && item.Name == fixtureListingName && item.Image != nil && *item.Image == "" &&
		item.Asset.Unit == fixturePolicy+"01" && item.Asset.Policy == fixturePolicy && item.Asset.Name == "01" && item.Asset.Quantity == "1" && item.UTxO.Hash == strings.Repeat("4", 64) && item.UTxO.Index != nil && *item.UTxO.Index == 1, 1, true
}

func disarmedAPIConfig(raw []byte) bool {
	var config struct {
		Network string          `json:"network"`
		Magic   uint32          `json:"networkMagic"`
		Trading *bool           `json:"tradingAvailable"`
		Release json.RawMessage `json:"release"`
	}
	return json.Unmarshal(raw, &config) == nil && config.Network == "mainnet" && config.Magic == 764824073 && config.Trading != nil && !*config.Trading && bytes.Equal(bytes.TrimSpace(config.Release), []byte("null"))
}

func (c *controller) consoleChecks(ctx context.Context) (bool, bool, bool, *time.Time, *time.Time, string) {
	c.cachedEpisode = ""
	status, raw, _ := c.request(ctx, http.MethodGet, "http://"+consoleAddress+"/health/ready", nil, nil)
	var health struct {
		OK bool `json:"ok"`
	}
	ready := status == 200 && json.Unmarshal(raw, &health) == nil && health.OK
	ready = ready && c.consoleAssets(ctx)
	if c.cookie == nil {
		status, _, _ = c.request(ctx, http.MethodGet, "http://"+consoleAddress+"/api/v1/runtime", nil, nil)
		if status != http.StatusUnauthorized {
			return ready, false, false, nil, nil, ""
		}
		c.anonymousDenied = true
		status, _, cookie := c.request(ctx, http.MethodPost, "http://"+consoleAddress+"/api/v1/session", []byte(`{"password":"`+fixturePassword+`"}`), nil)
		if status == 200 {
			c.cookie = cookie
		}
	}
	if c.cookie == nil || !c.anonymousDenied {
		return ready, false, false, nil, nil, ""
	}
	status, raw, _ = c.request(ctx, http.MethodGet, "http://"+consoleAddress+"/api/v1/runtime", nil, c.cookie)
	var runtime admin.RuntimeDiagnostics
	if status != 200 || json.Unmarshal(raw, &runtime) != nil || !runtime.ReadOnly || runtime.SchemaVersion != 1 || runtime.Platform != "render" {
		return ready, false, false, nil, nil, ""
	}
	source, ok := runtime.Sources["providerRecovery"]
	if !ok || !freshClock(source.SampledAt) || !freshClock(&source.CheckedAt) || (source.SampledAt != nil && source.CheckedAt.Before(*source.SampledAt)) || (source.Status != "ok" && source.Status != "partial") {
		return ready, true, false, source.SampledAt, &source.CheckedAt, ""
	}
	var cached struct {
		SampledAt *time.Time      `json:"sampledAt"`
		CheckedAt time.Time       `json:"checkedAt"`
		Status    string          `json:"status"`
		Data      json.RawMessage `json:"data"`
	}
	var cache []byte
	if c.fixture.pool.QueryRow(ctx, `SELECT data->'providerRecovery' FROM console_observe.snapshots WHERE section='pipeline'`).Scan(&cache) != nil || json.Unmarshal(cache, &cached) != nil {
		return ready, true, false, source.SampledAt, &source.CheckedAt, ""
	}
	actual := cached.SampledAt != nil && source.SampledAt.Equal(*cached.SampledAt) && source.CheckedAt.Equal(cached.CheckedAt) && source.Status == cached.Status
	selectedID, state, safe := safeRecoveryProjection(source.Data, c.failed)
	if !safe {
		actual = false
	} else {
		c.cachedEpisode = selectedID
	}
	return ready, true, actual, source.SampledAt, &source.CheckedAt, state
}

func safeRecoveryProjection(raw json.RawMessage, selected *recoveryState) (string, string, bool) {
	var payload struct {
		Episodes []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"episodes"`
		Physical *bool `json:"physicalClosureProved"`
		Billing  *bool `json:"billingKnown"`
	}
	if json.Unmarshal(raw, &payload) != nil || payload.Physical == nil || *payload.Physical || payload.Billing == nil || *payload.Billing || payload.Episodes == nil || len(payload.Episodes) > 20 {
		return "", "", false
	}
	for _, episode := range payload.Episodes {
		if selected == nil || episode.ID == selected.id {
			return episode.ID, episode.State, true
		}
	}
	return "", "", selected == nil
}
