package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func recoveryBool(value bool) *bool       { return &value }
func recoveryInt(value int) *int          { return &value }
func recoveryString(value string) *string { return &value }

func recoveryFixture(t *testing.T, state string) providerRecoveryObservation {
	t.Helper()
	at := time.Now().UTC().Add(-2 * time.Second)
	data := &providerRecoveryData{SchemaVersion: 1, Empty: recoveryBool(state == "empty"), Scope: "latest-100-episodes",
		Summary: []providerRecoverySummary{}, EpisodeLimit: 100, Truncated: recoveryBool(false), EpisodeDetailsLimit: 20, AttemptLimit: 5,
		Episodes: []providerRecoveryEpisode{}, ProviderDeferredJobs: providerDeferredJobs{Observed: recoveryInt(0), Limit: 100, Truncated: recoveryBool(false)},
		PhysicalClosureProved: recoveryBool(false), BillingKnown: recoveryBool(false)}
	if state != "empty" {
		summary := providerRecoverySummary{Network: "mainnet", Provider: "ogmios", OpenEpisodes: recoveryInt(1), Connecting: recoveryInt(0),
			Retrying: recoveryInt(0), Escalated: recoveryInt(0), Resolved: recoveryInt(0), Attempts: "2"}
		episode := providerRecoveryEpisode{ID: "11", Network: "mainnet", Provider: "ogmios", State: state, Attempts: "2",
			CreatedAt: at.Add(-30 * time.Second), UpdatedAt: at.Add(-time.Second), LastFailureCode: recoveryString("transport"),
			AttemptsTruncated: recoveryBool(false), RecentAttempts: []providerRecoveryAttempt{}}
		finished := at.Add(-2 * time.Second)
		episode.RecentAttempts = append(episode.RecentAttempts, providerRecoveryAttempt{StartedAt: at.Add(-5 * time.Second), FinishedAt: &finished, Outcomes: []string{"transport"}},
			providerRecoveryAttempt{StartedAt: at.Add(-10 * time.Second), FinishedAt: &finished, Outcomes: []string{"transport"}})
		switch state {
		case "connecting":
			*summary.Connecting = 1
		case "retrying", "escalated":
			retry := at.Add(time.Minute)
			episode.NextRetryAt = &retry
			if state == "retrying" {
				*summary.Retrying = 1
			} else {
				*summary.Escalated = 1
				episode.EscalatedAt = &finished
			}
		case "resolved":
			*summary.OpenEpisodes, *summary.Resolved = 0, 1
			episode.ResolvedAt = &finished
		}
		data.Summary, data.Episodes = append(data.Summary, summary), append(data.Episodes, episode)
	}
	status, reason := providerRecoveryState(data)
	return providerRecoveryObservation{SchemaVersion: 1, Source: recoverySource, Status: status, ReasonCode: reason,
		SampledAt: &at, CheckedAt: at.Add(time.Second), Data: data}
}

func recoveryParent(t *testing.T, observation providerRecoveryObservation) Observation {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"providerRecovery": observation})
	if err != nil {
		t.Fatal(err)
	}
	at := observation.CheckedAt.Add(time.Millisecond)
	return Observation{Source: "postgresql", Status: "partial", Reason: "Database observed; live tip requires a fresh admitted worker observation",
		SampledAt: at, LastSuccessAt: &at, IntervalSeconds: 15, Data: raw}
}

func TestProviderRecoveryCachedStatesAndIndependentClocks(t *testing.T) {
	for _, state := range []string{"empty", "connecting", "retrying", "escalated", "resolved"} {
		t.Run(state, func(t *testing.T) {
			observation := recoveryFixture(t, state)
			got := projectProviderRecoveryRuntime(recoveryParent(t, observation), nil)
			want := "partial"
			if state == "empty" || state == "resolved" {
				want = "ok"
			}
			if got.Status != want || got.SampledAt == nil || !got.SampledAt.Equal(*observation.SampledAt) || !got.CheckedAt.Equal(observation.CheckedAt) {
				t.Fatal("cache state/clock changed", got)
			}
			if !strings.Contains(string(got.Data), `"physicalClosureProved":false`) || !strings.Contains(string(got.Data), `"billingKnown":false`) {
				t.Fatal("logical observation became closure/billing proof", string(got.Data))
			}
			if state == "escalated" && (!strings.Contains(got.Reason, "retries continue") || strings.Contains(got.Reason, "manual")) {
				t.Fatal("escalation became permanent manual mode", got.Reason)
			}
		})
	}
}

func TestProviderRecoveryFirstAdmissionClockMayPrecedeEpisodeInsert(t *testing.T) {
	for _, state := range []string{"connecting", "retrying", "resolved"} {
		t.Run(state, func(t *testing.T) {
			observation := recoveryFixture(t, state)
			episode := &observation.Data.Episodes[0]
			episode.Attempts, observation.Data.Summary[0].Attempts = "1", "1"
			episode.RecentAttempts = episode.RecentAttempts[:1]
			started := episode.CreatedAt.Add(-315 * time.Microsecond)
			episode.RecentAttempts[0].StartedAt = started
			if state == "connecting" {
				episode.RecentAttempts[0].FinishedAt = nil
				episode.RecentAttempts[0].Outcomes = []string{}
				episode.LastFailureCode = nil
			}
			got := projectProviderRecoveryRuntime(recoveryParent(t, observation), nil)
			if got.Status == "unavailable" {
				t.Fatal("valid first admission clock discarded all recovery evidence", got)
			}
			var data providerRecoveryData
			if err := json.Unmarshal(got.Data, &data); err != nil {
				t.Fatal(err)
			}
			if !data.Episodes[0].CreatedAt.Equal(episode.CreatedAt) || !data.Episodes[0].RecentAttempts[0].StartedAt.Equal(started) {
				t.Fatal("original producer clocks changed", data)
			}
		})
	}
	complete := recoveryFixture(t, "retrying")
	complete.Data.Episodes[0].RecentAttempts[1].StartedAt = complete.Data.Episodes[0].CreatedAt.Add(-315 * time.Microsecond)
	if got := projectProviderRecoveryRuntime(recoveryParent(t, complete), nil); got.Status != "partial" {
		t.Fatal("complete history did not identify its oldest attempt", got)
	}
	for _, mode := range []string{"later-attempt", "truncated-first", "future-first"} {
		observation := recoveryFixture(t, "retrying")
		episode := &observation.Data.Episodes[0]
		episode.RecentAttempts[0].StartedAt = episode.CreatedAt.Add(-time.Microsecond)
		if mode == "truncated-first" {
			episode.Attempts, observation.Data.Summary[0].Attempts = "3", "3"
			episode.AttemptsTruncated, observation.Data.Truncated = recoveryBool(true), recoveryBool(true)
			episode.RecentAttempts[0].StartedAt = episode.CreatedAt
			episode.RecentAttempts[1].StartedAt = episode.CreatedAt.Add(-time.Microsecond)
		}
		if mode == "future-first" {
			episode.RecentAttempts[0].StartedAt = episode.CreatedAt
			episode.RecentAttempts[1].StartedAt = observation.CheckedAt.Add(2 * time.Minute)
		}
		if got := projectProviderRecoveryRuntime(recoveryParent(t, observation), nil); got.Status != "unavailable" {
			t.Fatal(mode, "accepted incompatible attempt chronology", got)
		}
	}
}

func TestProviderRecoveryUnavailableNeverBecomesEmptyOrRefreshesClock(t *testing.T) {
	for _, reason := range []string{"not-configured", "permission-denied", "query-failed", "invalid-evidence"} {
		observation := providerRecoveryObservation{SchemaVersion: 1, Source: recoverySource, Status: "unavailable", ReasonCode: reason, CheckedAt: time.Now().UTC().Add(-time.Second)}
		got := projectProviderRecoveryRuntime(recoveryParent(t, observation), nil)
		if got.Status != "unavailable" || got.SampledAt != nil || string(got.Data) != "null" || !got.CheckedAt.Equal(observation.CheckedAt) {
			t.Fatal("unknown became known empty", reason, got)
		}
	}
}

func TestProviderRecoveryCachedSecretFieldsAreStripped(t *testing.T) {
	parent := recoveryParent(t, recoveryFixture(t, "retrying"))
	var value map[string]any
	if err := json.Unmarshal(parent.Data, &value); err != nil {
		t.Fatal(err)
	}
	observation := value["providerRecovery"].(map[string]any)
	observation["rawError"], observation["endpoint"] = "PRIVATE_RAW_ERROR", "PRIVATE_ENDPOINT"
	data := observation["data"].(map[string]any)
	data["token"], data["payload"] = "PRIVATE_TOKEN", "PRIVATE_PAYLOAD"
	for _, raw := range data["episodes"].([]any) {
		episode := raw.(map[string]any)
		episode["owner"], episode["port_id"], episode["candidate_token"] = "PRIVATE_OWNER", "PRIVATE_PORT", "PRIVATE_FENCE"
	}
	parent.Data, _ = json.Marshal(value)
	got := projectProviderRecoveryRuntime(parent, nil)
	raw, _ := json.Marshal(got)
	if got.Status != "partial" || strings.Contains(string(raw), "PRIVATE_") || strings.Contains(string(raw), "candidate_token") {
		t.Fatal("unsupported cache metadata escaped typed boundary", string(raw))
	}
}

func TestProviderRecoveryMalformedCacheFailsClosedWithoutLeaking(t *testing.T) {
	changes := map[string]func(*providerRecoveryObservation){
		"missing sample":   func(o *providerRecoveryObservation) { o.SampledAt = nil },
		"missing checked":  func(o *providerRecoveryObservation) { o.CheckedAt = time.Time{} },
		"future checked":   func(o *providerRecoveryObservation) { o.CheckedAt = time.Now().Add(2 * time.Minute) },
		"future sample":    func(o *providerRecoveryObservation) { at := o.CheckedAt.Add(2 * time.Minute); o.SampledAt = &at },
		"false source":     func(o *providerRecoveryObservation) { o.Source = "PRIVATE_ENDPOINT" },
		"arbitrary reason": func(o *providerRecoveryObservation) { o.ReasonCode = "PRIVATE_ERROR" },
		"status mismatch":  func(o *providerRecoveryObservation) { o.Status = "ok" },
		"absent count":     func(o *providerRecoveryObservation) { o.Data.Summary[0].OpenEpisodes = nil },
		"negative count":   func(o *providerRecoveryObservation) { o.Data.Summary[0].Retrying = recoveryInt(-1) },
		"oversized count":  func(o *providerRecoveryObservation) { o.Data.Summary[0].Retrying = recoveryInt(101) },
		"false empty":      func(o *providerRecoveryObservation) { o.Data.Empty = recoveryBool(true) },
		"missing bool":     func(o *providerRecoveryObservation) { o.Data.PhysicalClosureProved = nil },
		"physical claim":   func(o *providerRecoveryObservation) { o.Data.PhysicalClosureProved = recoveryBool(true) },
		"billing claim":    func(o *providerRecoveryObservation) { o.Data.BillingKnown = recoveryBool(true) },
		"unsafe network":   func(o *providerRecoveryObservation) { o.Data.Summary[0].Network = "PRIVATE_ENDPOINT" },
		"unsafe outcome": func(o *providerRecoveryObservation) {
			o.Data.Episodes[0].RecentAttempts[0].Outcomes = []string{"PRIVATE_ERROR"}
		},
		"unsafe failure": func(o *providerRecoveryObservation) {
			o.Data.Episodes[0].LastFailureCode = recoveryString("PRIVATE_ERROR")
		},
		"missing lifecycle":         func(o *providerRecoveryObservation) { o.Data.Episodes[0].CreatedAt = time.Time{} },
		"missing attempt lifecycle": func(o *providerRecoveryObservation) { o.Data.Episodes[0].RecentAttempts[0].StartedAt = time.Time{} },
		"unsafe id":                 func(o *providerRecoveryObservation) { o.Data.Episodes[0].ID = "PRIVATE_OWNER" },
		"bad bigint":                func(o *providerRecoveryObservation) { o.Data.Episodes[0].Attempts = "1e3" },
		"missing outcomes":          func(o *providerRecoveryObservation) { o.Data.Episodes[0].RecentAttempts[0].Outcomes = nil },
		"duplicate summary":         func(o *providerRecoveryObservation) { o.Data.Summary = append(o.Data.Summary, o.Data.Summary[0]) },
		"duplicate episode":         func(o *providerRecoveryObservation) { o.Data.Episodes = append(o.Data.Episodes, o.Data.Episodes[0]) },
		"false resolved":            func(o *providerRecoveryObservation) { o.Data.Episodes[0].State = "resolved" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			observation := recoveryFixture(t, "retrying")
			change(&observation)
			got := projectProviderRecoveryRuntime(recoveryParent(t, observation), nil)
			raw, _ := json.Marshal(got)
			if got.Status != "unavailable" || got.SampledAt != nil || string(got.Data) != "null" || strings.Contains(string(raw), "PRIVATE_") {
				t.Fatal("invalid cache became observation or leaked", string(raw))
			}
		})
	}
}

func TestProviderRecoveryStaleAndParentFailurePreserveHistoricalClocks(t *testing.T) {
	for _, cause := range []string{"parent stale", "parent failure", "old checked", "old sample"} {
		t.Run(cause, func(t *testing.T) {
			observation := recoveryFixture(t, "empty")
			if cause == "old checked" {
				observation.CheckedAt = observation.CheckedAt.Add(-3 * time.Minute)
				observation.SampledAt = &observation.CheckedAt
			}
			if cause == "old sample" {
				at := observation.SampledAt.Add(-3 * time.Minute)
				observation.SampledAt = &at
			}
			parent := recoveryParent(t, observation)
			if cause == "parent stale" {
				parent.Status = "stale"
			}
			if cause == "parent failure" {
				parent.Reason = "Database pipeline observation failed"
			}
			got := projectProviderRecoveryRuntime(parent, nil)
			want := "stale"
			if cause == "parent failure" {
				want = "partial"
			}
			if got.Status != want || got.SampledAt == nil || !got.SampledAt.Equal(*observation.SampledAt) || !got.CheckedAt.Equal(observation.CheckedAt) {
				t.Fatal("historical source promoted or clock rewritten", got)
			}
		})
	}
}

func TestProviderRecoveryMissingAndUnreadablePipelineRemainUnknown(t *testing.T) {
	for _, parent := range []Observation{{}, {Data: json.RawMessage(`{}`)}, {Data: json.RawMessage(`null`)}, recoveryParent(t, recoveryFixture(t, "empty"))} {
		if parent.LastSuccessAt != nil {
			parent.LastSuccessAt = nil
		}
		got := projectProviderRecoveryRuntime(parent, nil)
		if got.Status != "unavailable" || got.SampledAt != nil || string(got.Data) != "null" {
			t.Fatal(got)
		}
	}
	got := projectProviderRecoveryRuntime(recoveryParent(t, recoveryFixture(t, "empty")), errors.New("PRIVATE_SQL_ERROR"))
	if strings.Contains(got.Reason, "PRIVATE_") || got.Status != "unavailable" {
		t.Fatal(got)
	}
}

func TestProviderRecoveryBigintsAndCoverageRemainExact(t *testing.T) {
	observation := recoveryFixture(t, "resolved")
	observation.Data.Summary[0].Attempts = "9007199254740993"
	observation.Data.Episodes[0].Attempts = "9007199254740993"
	observation.Data.Episodes[0].ID = "9007199254740993"
	observation.Data.Episodes[0].AttemptsTruncated = recoveryBool(true)
	observation.Data.Truncated = recoveryBool(true)
	observation.Status, observation.ReasonCode = providerRecoveryState(observation.Data)
	got := projectProviderRecoveryRuntime(recoveryParent(t, observation), nil)
	if got.Status != "partial" || !strings.Contains(string(got.Data), `"attempts":"9007199254740993"`) || !strings.Contains(string(got.Data), `"id":"9007199254740993"`) {
		t.Fatal("bigint rounded or coverage promoted", string(got.Data), got.Status)
	}
}

func TestProviderRecoveryZeroAttemptRetryPreservesExactEarlierDeadline(t *testing.T) {
	observation := recoveryFixture(t, "retrying")
	episode := &observation.Data.Episodes[0]
	episode.Attempts, episode.RecentAttempts, episode.LastFailureCode = "0", []providerRecoveryAttempt{}, nil
	observation.Data.Summary[0].Attempts = "0"
	due := episode.CreatedAt.Add(-time.Nanosecond)
	episode.NextRetryAt = &due
	got := projectProviderRecoveryRuntime(recoveryParent(t, observation), nil)
	if got.Status != "partial" {
		t.Fatal("legitimate initial retry rejected", got)
	}
	var data providerRecoveryData
	if err := json.Unmarshal(got.Data, &data); err != nil {
		t.Fatal(err)
	}
	if !data.Episodes[0].CreatedAt.Equal(episode.CreatedAt) || !data.Episodes[0].NextRetryAt.Equal(due) {
		t.Fatal("stored producer clocks rebased", data.Episodes[0])
	}
	// The exemption must not make an attempted or escalated pre-creation retry
	// acceptable, nor permit malformed zero-attempt lifecycle metadata.
	original := *episode
	for _, change := range []func(*providerRecoveryEpisode){
		func(e *providerRecoveryEpisode) { e.Attempts = "1" },
		func(e *providerRecoveryEpisode) { e.LastFailureCode = recoveryString("transport") },
		func(e *providerRecoveryEpisode) {
			e.RecentAttempts = []providerRecoveryAttempt{{StartedAt: e.CreatedAt, Outcomes: []string{}}}
		},
	} {
		copy := original
		change(&copy)
		observation.Data.Episodes[0] = copy
		if invalid := projectProviderRecoveryRuntime(recoveryParent(t, observation), nil); invalid.Status != "unavailable" {
			t.Fatal("zero-attempt exception accepted incompatible state", invalid)
		}
	}
}

func TestProviderRecoveryLifecycleAndVisibleSummaryRejectContradictions(t *testing.T) {
	cases := map[string]func(*providerRecoveryObservation){
		"resolution predates creation": func(o *providerRecoveryObservation) {
			e := &o.Data.Episodes[0]
			at := e.CreatedAt.Add(-time.Nanosecond)
			e.ResolvedAt = &at
		},
		"escalation predates creation": func(o *providerRecoveryObservation) {
			e := &o.Data.Episodes[0]
			at := e.CreatedAt.Add(-time.Nanosecond)
			e.EscalatedAt = &at
		},
		"escalation follows resolution": func(o *providerRecoveryObservation) {
			e := &o.Data.Episodes[0]
			at := e.ResolvedAt.Add(time.Nanosecond)
			e.EscalatedAt = &at
		},
		"attempt starts after update": func(o *providerRecoveryObservation) {
			e := &o.Data.Episodes[0]
			e.RecentAttempts[0].StartedAt = e.UpdatedAt.Add(time.Nanosecond)
		},
		"attempt finishes after update": func(o *providerRecoveryObservation) {
			e := &o.Data.Episodes[0]
			at := e.UpdatedAt.Add(time.Nanosecond)
			e.RecentAttempts[0].FinishedAt = &at
		},
		"attempt finishes after resolution": func(o *providerRecoveryObservation) {
			e := &o.Data.Episodes[0]
			at := e.ResolvedAt.Add(time.Nanosecond)
			e.RecentAttempts[0].FinishedAt = &at
		},
		"resolution contains pending attempt": func(o *providerRecoveryObservation) { o.Data.Episodes[0].RecentAttempts[0].FinishedAt = nil },
		"summary denies visible retry": func(o *providerRecoveryObservation) {
			e := &o.Data.Episodes[0]
			e.State = "retrying"
			e.ResolvedAt = nil
		},
		"summary attempts below details":          func(o *providerRecoveryObservation) { o.Data.Summary[0].Attempts = "1" },
		"complete summary attempts above details": func(o *providerRecoveryObservation) { o.Data.Summary[0].Attempts = "3" },
		"attempt count below retained rows": func(o *providerRecoveryObservation) {
			o.Data.Episodes[0].Attempts = "1"
			o.Data.Summary[0].Attempts = "1"
		},
		"attempt history missing truncation": func(o *providerRecoveryObservation) {
			o.Data.Episodes[0].Attempts = "3"
			o.Data.Summary[0].Attempts = "3"
		},
		"complete attempts falsely truncated": func(o *providerRecoveryObservation) {
			o.Data.Episodes[0].AttemptsTruncated = recoveryBool(true)
			o.Data.Truncated = recoveryBool(true)
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			o := recoveryFixture(t, "resolved")
			change(&o)
			o.Status, o.ReasonCode = providerRecoveryState(o.Data)
			got := projectProviderRecoveryRuntime(recoveryParent(t, o), nil)
			if got.Status != "unavailable" || got.SampledAt != nil || string(got.Data) != "null" {
				t.Fatal("incoherent cache was accepted", got)
			}
		})
	}
}

func TestProviderRecoveryReadyPreservesSeparateResolutionAndUpdateClocks(t *testing.T) {
	o := recoveryFixture(t, "resolved")
	e := &o.Data.Episodes[0]
	resolved := e.UpdatedAt.Add(time.Nanosecond)
	e.ResolvedAt = &resolved
	got := projectProviderRecoveryRuntime(recoveryParent(t, o), nil)
	var projected providerRecoveryData
	if got.Status != "ok" || json.Unmarshal(got.Data, &projected) != nil || len(projected.Episodes) != 1 ||
		!projected.Episodes[0].UpdatedAt.Equal(e.UpdatedAt) || !projected.Episodes[0].ResolvedAt.Equal(resolved) {
		t.Fatal("041 ready clocks were rejected or rebased", got)
	}
}

func TestProviderRecoveryTruncatedPerNetworkCountsAndEscalationOverlap(t *testing.T) {
	o := recoveryFixture(t, "empty")
	*o.Data.Empty = false
	*o.Data.Truncated = true
	o.Data.Summary = []providerRecoverySummary{
		{Network: "mainnet", Provider: "ogmios", OpenEpisodes: recoveryInt(1), Connecting: recoveryInt(1), Retrying: recoveryInt(0), Escalated: recoveryInt(1), Resolved: recoveryInt(98), Attempts: "198"},
		{Network: "preprod", Provider: "ogmios", OpenEpisodes: recoveryInt(0), Connecting: recoveryInt(0), Retrying: recoveryInt(0), Escalated: recoveryInt(0), Resolved: recoveryInt(1), Attempts: "2"},
	}
	for i := 0; i < 20; i++ {
		state := "resolved"
		if i == 0 {
			state = "connecting"
		}
		e := recoveryFixture(t, state).Data.Episodes[0]
		e.ID = fmt.Sprint(i + 1)
		if i == 0 {
			at := e.CreatedAt.Add(time.Second)
			e.EscalatedAt = &at
		}
		if i == 19 {
			e.Network = "preprod"
		}
		o.Data.Episodes = append(o.Data.Episodes, e)
	}
	o.Status, o.ReasonCode = providerRecoveryState(o.Data)
	if got := projectProviderRecoveryRuntime(recoveryParent(t, o), nil); got.Status != "partial" {
		t.Fatal("valid20of100sample or escalation overlap rejected", got)
	}
	// Truncated mainnet totals may exceed visible totals but cannot undercount.
	o.Data.Summary[0].Attempts = "38"
	if got := projectProviderRecoveryRuntime(recoveryParent(t, o), nil); got.Status != "partial" {
		t.Fatal("known lower-bound total rejected", got)
	}
	o.Data.Summary[0].Attempts = "37"
	if got := projectProviderRecoveryRuntime(recoveryParent(t, o), nil); got.Status != "unavailable" {
		t.Fatal("truncated summary undercount accepted", got)
	}
	o.Data.Summary[0].Attempts = "198"
	// Preprod is fully visible even though another network is truncated.
	o.Data.Summary[1].Attempts = "3"
	if got := projectProviderRecoveryRuntime(recoveryParent(t, o), nil); got.Status != "unavailable" {
		t.Fatal("complete network total accepted inexact attempts", got)
	}
	o.Data.Summary[1].Attempts = "2"
	*o.Data.Summary[0].Connecting = 0
	*o.Data.Summary[0].Retrying = 1
	if got := projectProviderRecoveryRuntime(recoveryParent(t, o), nil); got.Status != "unavailable" {
		t.Fatal("visible connecting episode contradicted by counters", got)
	}
}
