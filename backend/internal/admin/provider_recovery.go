package admin

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"strconv"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const recoverySource = "postgresql-provider-recovery"

// Pointers distinguish an observed false/zero from an absent cache field. Only
// these typed fields survive the collector and HTTP projection boundaries.
type providerRecoverySummary struct {
	Network      string `json:"network"`
	Provider     string `json:"provider"`
	OpenEpisodes *int   `json:"openEpisodes"`
	Connecting   *int   `json:"connecting"`
	Retrying     *int   `json:"retrying"`
	Escalated    *int   `json:"escalated"`
	Resolved     *int   `json:"resolved"`
	Attempts     string `json:"attempts"`
}
type providerRecoveryAttempt struct {
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	Outcomes   []string   `json:"outcomes"`
}
type providerRecoveryEpisode struct {
	ID                string                    `json:"id"`
	Network           string                    `json:"network"`
	Provider          string                    `json:"provider"`
	State             string                    `json:"state"`
	Attempts          string                    `json:"attempts"`
	CreatedAt         time.Time                 `json:"createdAt"`
	UpdatedAt         time.Time                 `json:"updatedAt"`
	NextRetryAt       *time.Time                `json:"nextRetryAt"`
	EscalatedAt       *time.Time                `json:"escalatedAt"`
	ResolvedAt        *time.Time                `json:"resolvedAt"`
	LastFailureCode   *string                   `json:"lastFailureCode"`
	AttemptsTruncated *bool                     `json:"attemptsTruncated"`
	RecentAttempts    []providerRecoveryAttempt `json:"recentAttempts"`
}
type providerDeferredJobs struct {
	Observed    *int       `json:"observed"`
	Limit       int        `json:"limit"`
	Truncated   *bool      `json:"truncated"`
	NextRetryAt *time.Time `json:"nextRetryAt"`
}
type providerRecoveryData struct {
	SchemaVersion         int                       `json:"schemaVersion"`
	Empty                 *bool                     `json:"empty"`
	Scope                 string                    `json:"scope"`
	Summary               []providerRecoverySummary `json:"summary"`
	EpisodeLimit          int                       `json:"episodeLimit"`
	Truncated             *bool                     `json:"truncated"`
	EpisodeDetailsLimit   int                       `json:"episodeDetailsLimit"`
	AttemptLimit          int                       `json:"attemptLimit"`
	Episodes              []providerRecoveryEpisode `json:"episodes"`
	ProviderDeferredJobs  providerDeferredJobs      `json:"providerDeferredJobs"`
	PhysicalClosureProved *bool                     `json:"physicalClosureProved"`
	BillingKnown          *bool                     `json:"billingKnown"`
}
type providerRecoveryObservation struct {
	SchemaVersion int                   `json:"schemaVersion"`
	Source        string                `json:"source"`
	Status        string                `json:"status"`
	ReasonCode    string                `json:"reasonCode"`
	SampledAt     *time.Time            `json:"sampledAt"`
	CheckedAt     time.Time             `json:"checkedAt"`
	Data          *providerRecoveryData `json:"data"`
}

var recoveryDecimal = regexp.MustCompile(`^(0|[1-9][0-9]{0,23})$`)

func recoveryNetwork(network string) bool {
	return network == "mainnet" || network == "preprod" || network == "preview" || network == "unknown"
}
func recoveryCategory(category string, ready bool) bool {
	switch category {
	case "throttled", "transport", "auth", "protocol", "release_failed", "close_failed", "abandoned":
		return true
	case "ready":
		return ready
	}
	return false
}
func recoveryCount(value *int) bool { return value != nil && *value >= 0 && *value <= 100 }
func recoveryTime(value time.Time, sampledAt time.Time) bool {
	return !value.IsZero() && value.Year() >= 2000 && !value.After(sampledAt.Add(time.Minute))
}
func recoveryNullableTime(value *time.Time, sampledAt time.Time) bool {
	return value == nil || recoveryTime(*value, sampledAt)
}

type recoveryVisibleCounts struct {
	count, open, connecting, retrying, escalated, resolved int
	attempts                                               *big.Int
}

func validateProviderRecoveryData(data *providerRecoveryData, at time.Time) bool {
	if data == nil || data.SchemaVersion != 1 || data.Empty == nil || data.Truncated == nil ||
		data.PhysicalClosureProved == nil || *data.PhysicalClosureProved || data.BillingKnown == nil || *data.BillingKnown ||
		data.Scope != "latest-100-episodes" || data.EpisodeLimit != 100 || data.EpisodeDetailsLimit != 20 || data.AttemptLimit != 5 ||
		data.Summary == nil || len(data.Summary) > 4 || data.Episodes == nil || len(data.Episodes) > 20 {
		return false
	}
	summaries, total := map[string]bool{}, 0
	visible := map[string]*recoveryVisibleCounts{}
	for _, summary := range data.Summary {
		if !recoveryNetwork(summary.Network) || summary.Provider != "ogmios" || summaries[summary.Network] ||
			!recoveryCount(summary.OpenEpisodes) || !recoveryCount(summary.Connecting) || !recoveryCount(summary.Retrying) ||
			!recoveryCount(summary.Escalated) || !recoveryCount(summary.Resolved) || !recoveryDecimal.MatchString(summary.Attempts) {
			return false
		}
		if *summary.Connecting+*summary.Retrying > *summary.OpenEpisodes || *summary.Escalated > *summary.OpenEpisodes ||
			*summary.Connecting+*summary.Retrying+*summary.Escalated < *summary.OpenEpisodes {
			return false
		}
		summaries[summary.Network] = true
		visible[summary.Network] = &recoveryVisibleCounts{attempts: new(big.Int)}
		total += *summary.OpenEpisodes + *summary.Resolved
	}
	if total > 100 || *data.Empty != (total == 0) || (total > len(data.Episodes) && !*data.Truncated) ||
		len(data.Episodes) != min(total, 20) {
		return false
	}
	ids := map[string]bool{}
	for _, episode := range data.Episodes {
		id, err := strconv.ParseInt(episode.ID, 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != episode.ID || ids[episode.ID] ||
			!summaries[episode.Network] || episode.Provider != "ogmios" || !recoveryDecimal.MatchString(episode.Attempts) ||
			!recoveryTime(episode.CreatedAt, at) || !recoveryTime(episode.UpdatedAt, at) || episode.UpdatedAt.Before(episode.CreatedAt) ||
			!recoveryNullableTime(episode.EscalatedAt, at) || !recoveryNullableTime(episode.ResolvedAt, at) ||
			episode.AttemptsTruncated == nil || episode.RecentAttempts == nil || len(episode.RecentAttempts) > 5 {
			return false
		}
		ids[episode.ID] = true
		// 041 writes updated_at and resolved_at with separate clock_timestamp()
		// expressions in one UPDATE. PostgreSQL may evaluate updated_at first;
		// preserve both exact clocks without inventing an ordering or tolerance.
		if (episode.EscalatedAt != nil && (episode.EscalatedAt.Before(episode.CreatedAt) || episode.EscalatedAt.After(episode.UpdatedAt))) ||
			(episode.ResolvedAt != nil && episode.ResolvedAt.Before(episode.CreatedAt)) ||
			(episode.EscalatedAt != nil && episode.ResolvedAt != nil && episode.EscalatedAt.After(*episode.ResolvedAt)) {
			return false
		}
		switch episode.State {
		case "connecting", "retrying", "escalated":
			if episode.ResolvedAt != nil || (episode.State == "escalated" && episode.EscalatedAt == nil) {
				return false
			}
		case "resolved":
			if episode.ResolvedAt == nil || episode.NextRetryAt != nil {
				return false
			}
		default:
			return false
		}
		// 041 can persist its earlier admission clock after a second-grant
		// rejection creates an episode using a later column default. This exact
		// zero-attempt retry state is due already; preserve both clocks as stored.
		zeroAttemptRetry := episode.State == "retrying" && episode.Attempts == "0" && len(episode.RecentAttempts) == 0 &&
			episode.LastFailureCode == nil && episode.EscalatedAt == nil && !*episode.AttemptsTruncated
		if episode.Attempts == "0" && !zeroAttemptRetry {
			return false
		}
		if episode.NextRetryAt != nil && (episode.NextRetryAt.Year() < 2000 ||
			(episode.NextRetryAt.Before(episode.CreatedAt) && !zeroAttemptRetry) || episode.NextRetryAt.After(at.Add(10*time.Minute))) {
			return false
		}
		if episode.LastFailureCode != nil && !recoveryCategory(*episode.LastFailureCode, false) {
			return false
		}
		if *episode.AttemptsTruncated && !*data.Truncated {
			return false
		}
		attempts, _ := new(big.Int).SetString(episode.Attempts, 10)
		retained := big.NewInt(int64(len(episode.RecentAttempts)))
		if attempts.Cmp(retained) < 0 || *episode.AttemptsTruncated != (attempts.Cmp(retained) > 0) {
			return false
		}
		for index, attempt := range episode.RecentAttempts {
			// Admission can capture its clock before INSERT creates the episode,
			// then persist that clock on its first candidate. Only a complete
			// retained attempt list identifies that first attempt; preserve its
			// exact timestamp rather than imposing an invented clock tolerance.
			firstAttempt := !*episode.AttemptsTruncated && index == len(episode.RecentAttempts)-1
			if !recoveryTime(attempt.StartedAt, at) || (attempt.StartedAt.Before(episode.CreatedAt) && !firstAttempt) ||
				attempt.StartedAt.After(episode.UpdatedAt) ||
				!recoveryNullableTime(attempt.FinishedAt, at) || (attempt.FinishedAt != nil && attempt.FinishedAt.Before(attempt.StartedAt)) ||
				(attempt.FinishedAt != nil && attempt.FinishedAt.After(episode.UpdatedAt)) ||
				(episode.ResolvedAt != nil && (attempt.FinishedAt == nil || attempt.FinishedAt.After(*episode.ResolvedAt))) ||
				attempt.Outcomes == nil || len(attempt.Outcomes) > 8 {
				return false
			}
			seen := map[string]bool{}
			for _, outcome := range attempt.Outcomes {
				if !recoveryCategory(outcome, true) || seen[outcome] {
					return false
				}
				seen[outcome] = true
			}
		}
		counts := visible[episode.Network]
		counts.count++
		counts.attempts.Add(counts.attempts, attempts)
		if episode.ResolvedAt == nil {
			counts.open++
			if episode.EscalatedAt != nil {
				counts.escalated++
			}
		} else {
			counts.resolved++
		}
		if episode.State == "connecting" {
			counts.connecting++
		} else if episode.State == "retrying" {
			counts.retrying++
		}
	}
	for _, summary := range data.Summary {
		counts := visible[summary.Network]
		pairs := [][2]int{{*summary.OpenEpisodes, counts.open}, {*summary.Connecting, counts.connecting}, {*summary.Retrying, counts.retrying},
			{*summary.Escalated, counts.escalated}, {*summary.Resolved, counts.resolved}}
		complete := *summary.OpenEpisodes+*summary.Resolved == counts.count
		for _, pair := range pairs {
			if pair[0] < pair[1] || (complete && pair[0] != pair[1]) {
				return false
			}
		}
		attempts, _ := new(big.Int).SetString(summary.Attempts, 10)
		comparison := attempts.Cmp(counts.attempts)
		if comparison < 0 || (complete && comparison != 0) {
			return false
		}
	}
	jobs := data.ProviderDeferredJobs
	if !recoveryCount(jobs.Observed) || jobs.Limit != 100 || jobs.Truncated == nil || (*jobs.Truncated && !*data.Truncated) ||
		(*jobs.Observed == 0 && jobs.NextRetryAt != nil) || (*jobs.Observed > 0 && jobs.NextRetryAt == nil) {
		return false
	}
	if jobs.NextRetryAt != nil && (jobs.NextRetryAt.Year() < 2000 || jobs.NextRetryAt.After(at.Add(10*time.Minute))) {
		return false
	}
	return true
}

func providerRecoveryState(data *providerRecoveryData) (string, string) {
	for _, summary := range data.Summary {
		if *summary.Escalated > 0 {
			return "partial", "recovery-escalated"
		}
	}
	for _, summary := range data.Summary {
		if *summary.OpenEpisodes > 0 {
			return "partial", "recovery-in-progress"
		}
	}
	if *data.ProviderDeferredJobs.Observed > 0 {
		return "partial", "provider-jobs-deferred"
	}
	if *data.Truncated {
		return "partial", "sample-truncated"
	}
	return "ok", "none"
}

func recoveryReason(code string) string {
	switch code {
	case "none":
		return "Bounded recovery history observed; logical resolution does not prove physical closure or billing"
	case "recovery-in-progress":
		return "Automatic provider recovery is connecting or waiting for a bounded retry"
	case "recovery-escalated":
		return "Recovery needs attention; bounded automatic retries continue"
	case "provider-jobs-deferred":
		return "Unfinished jobs have recorded provider deferral; deterministic failure retries are separate"
	case "sample-truncated":
		return "Recovery evidence is bounded; older episodes, attempts or deferred jobs remain outside this sample"
	case "not-configured":
		return "The safe recovery observation contract is not configured"
	case "permission-denied":
		return "The collector cannot read the safe recovery observation"
	case "query-failed":
		return "The safe recovery observation is unavailable"
	case "invalid-evidence":
		return "The cached recovery observation is missing or invalid"
	}
	return "The safe recovery observation is unavailable"
}

// This optional read has its own transaction. A denied/missing helper must not
// abort the valid pipeline read or interfere with ingestion/persistence reserves.
func collectProviderRecovery(ctx context.Context, db *store.DB) providerRecoveryObservation {
	out := providerRecoveryObservation{SchemaVersion: 1, Source: recoverySource, Status: "unavailable", ReasonCode: "query-failed"}
	read, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var sampledAt time.Time
	var raw []byte
	err := readOnly(read, db, func(tx pgx.Tx) error {
		return tx.QueryRow(read, `SELECT statement_timestamp(),console_observe.runtime_provider_recovery()`).Scan(&sampledAt, &raw)
	})
	out.CheckedAt = time.Now().UTC()
	if err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			switch pg.Code {
			case "42883", "42P01", "3F000":
				out.ReasonCode = "not-configured"
			case "42501":
				out.ReasonCode = "permission-denied"
			}
		}
		return out
	}
	var data providerRecoveryData
	if len(raw) > 128<<10 || json.Unmarshal(raw, &data) != nil || !recoveryTime(sampledAt, out.CheckedAt) || !validateProviderRecoveryData(&data, sampledAt) {
		out.ReasonCode = "invalid-evidence"
		return out
	}
	sampledAt = sampledAt.UTC()
	out.SampledAt, out.Data = &sampledAt, &data
	out.Status, out.ReasonCode = providerRecoveryState(&data)
	return out
}

// Project only collector-cached SQL evidence. This never invokes the privileged
// helper or a native/provider client on the request identity.
func readProviderRecoveryRuntime(ctx context.Context, db *store.DB) RuntimeSource {
	parent, err := ReadObservation(ctx, db, "pipeline")
	return projectProviderRecoveryRuntime(parent, err)
}

func projectProviderRecoveryRuntime(parent Observation, err error) RuntimeSource {
	out := runtimeSource(recoverySource, recoveryReason("invalid-evidence"))
	if err != nil || parent.LastSuccessAt == nil || len(parent.Data) > 2<<20 {
		return out
	}
	var pipeline struct {
		ProviderRecovery json.RawMessage `json:"providerRecovery"`
	}
	if json.Unmarshal(parent.Data, &pipeline) != nil || len(pipeline.ProviderRecovery) == 0 || len(pipeline.ProviderRecovery) > 128<<10 {
		return out
	}
	var cached providerRecoveryObservation
	if json.Unmarshal(pipeline.ProviderRecovery, &cached) != nil || cached.SchemaVersion != 1 || cached.Source != recoverySource ||
		!recoveryTime(cached.CheckedAt, time.Now().UTC()) || cached.CheckedAt.After(parent.SampledAt.Add(time.Minute)) {
		return out
	}
	out.CheckedAt = cached.CheckedAt.UTC()
	if cached.Status == "unavailable" {
		if cached.Data != nil || cached.SampledAt != nil || (cached.ReasonCode != "not-configured" && cached.ReasonCode != "permission-denied" &&
			cached.ReasonCode != "query-failed" && cached.ReasonCode != "invalid-evidence") {
			return runtimeSource(recoverySource, recoveryReason("invalid-evidence"))
		}
		out.Reason = recoveryReason(cached.ReasonCode)
		return out
	}
	if cached.SampledAt == nil || !recoveryTime(*cached.SampledAt, cached.CheckedAt) || !validateProviderRecoveryData(cached.Data, *cached.SampledAt) {
		return runtimeSource(recoverySource, recoveryReason("invalid-evidence"))
	}
	status, code := providerRecoveryState(cached.Data)
	if cached.Status != status || cached.ReasonCode != code {
		return runtimeSource(recoverySource, recoveryReason("invalid-evidence"))
	}
	out.Status, out.Reason = status, recoveryReason(code)
	at := cached.SampledAt.UTC()
	out.SampledAt = &at
	out.Data, err = json.Marshal(cached.Data)
	if err != nil {
		return runtimeSource(recoverySource, recoveryReason("invalid-evidence"))
	}
	if parent.Status == "stale" || runtimeStale(at, 2*time.Minute) || runtimeStale(cached.CheckedAt, 2*time.Minute) {
		out.Status, out.Reason = "stale", "The collector recovery sample is older than two minutes or has an invalid future clock"
	} else if parent.Status == "unavailable" || parent.Status == "unsupported" || parent.Reason == "Database pipeline observation failed" {
		out.Status, out.Reason = "partial", "The latest pipeline observation failed; recovery values below are historical"
	}
	return out
}
