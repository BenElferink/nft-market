package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// RuntimeSource keeps a successful observation's clock separate from the time
// we checked it. Unavailable and stale evidence never become a healthy zero.
type RuntimeSource struct {
	Source    string          `json:"source"`
	Status    string          `json:"status"`
	Reason    string          `json:"reason"`
	SampledAt *time.Time      `json:"sampledAt"`
	CheckedAt time.Time       `json:"checkedAt"`
	Data      json.RawMessage `json:"data"`
}
type RuntimeDiagnostics struct {
	SchemaVersion int                      `json:"schemaVersion"`
	Platform      string                   `json:"platform"`
	ReadOnly      bool                     `json:"readOnly"`
	Sources       map[string]RuntimeSource `json:"sources"`
}
type runtimeCache struct {
	mu      sync.Mutex
	at      time.Time
	loading bool
	sources map[string]RuntimeSource
}

func legacyRuntimeObservation(o Observation, section, platform string) Observation {
	if platform == "cloud-run" {
		switch sectionName(section) {
		case "kubernetes", "exporter", "backups":
			o.Status = "historical"
			o.Reason = "Kubernetes, PVC and CNPG evidence is historical; it does not describe the selected Cloud Run runtime"
		}
	}
	return o
}

func runtimeSource(source, reason string) RuntimeSource {
	return RuntimeSource{Source: source, Status: "unavailable", Reason: reason, CheckedAt: time.Now().UTC(), Data: json.RawMessage(`null`)}
}
func observedRuntime(source string, data any, at time.Time) RuntimeSource {
	raw, err := json.Marshal(data)
	if err != nil {
		return runtimeSource(source, "Source evidence is not readable")
	}
	return RuntimeSource{Source: source, Status: "ok", SampledAt: &at, CheckedAt: time.Now().UTC(), Data: raw}
}
func runtimeStale(at time.Time, age time.Duration) bool {
	return at.IsZero() || time.Since(at) > age || at.After(time.Now().Add(time.Minute))
}
func runtimeRows(ctx context.Context, db *store.DB, query string) ([]json.RawMessage, error) {
	items := []json.RawMessage{}
	err := readOnly(ctx, db, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, query)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var raw json.RawMessage
			if err = rows.Scan(&raw); err != nil {
				return err
			}
			items = append(items, raw)
		}
		return rows.Err()
	})
	return items, err
}

func readRuntimeSQL(ctx context.Context, db *store.DB) map[string]RuntimeSource {
	out := map[string]RuntimeSource{}
	for key, source := range map[string]string{"workers": "postgresql-worker-snapshots", "provider": "postgresql-shared-admission", "providerRecovery": recoverySource, "archive": "postgresql-archive-outbox", "capacity": "postgresql-capacity-decisions"} {
		out[key] = runtimeSource(source, "Bounded SQL observation is unavailable")
	}
	if db == nil || db.Pool == nil {
		return out
	}
	out["providerRecovery"] = readProviderRecoveryRuntime(ctx, db)
	var workers []struct {
		Network    string    `json:"network"`
		ObservedAt time.Time `json:"observedAt"`
		State      string    `json:"state"`
		Data       struct {
			SchemaVersion     *int       `json:"schemaVersion"`
			Ready             *bool      `json:"ready"`
			ChainReady        *bool      `json:"chainReady"`
			MarketReady       *bool      `json:"marketReady"`
			CPUPercent        *float64   `json:"cpuPercent"`
			GoMemoryBytes     *uint64    `json:"goMemoryBytes"`
			SQLConnections    *int32     `json:"sqlConnections"`
			SQLMaxConnections *int32     `json:"sqlMaxConnections"`
			SourceLeaseLive   *bool      `json:"sourceLeaseLive"`
			SourceLeaseUntil  *time.Time `json:"sourceLeaseUntil"`
			ThisSourceOwner   *bool      `json:"thisSourceOwner"`
			Archive           struct {
				Enabled     *bool      `json:"enabled"`
				Healthy     *bool      `json:"healthy"`
				Failures    *uint64    `json:"failures"`
				LastSuccess *time.Time `json:"lastSuccess"`
			} `json:"archive"`
		} `json:"data"`
	}
	items, err := runtimeRows(ctx, db, `SELECT jsonb_build_object('network',network,'observedAt',observed_at,'data',data) FROM console_observe.runtime_workers ORDER BY observed_at DESC LIMIT 5`)
	if err == nil {
		raw, _ := json.Marshal(items)
		if json.Unmarshal(raw, &workers) == nil {
			var newest time.Time
			state := "ok"
			for i := range workers {
				w := &workers[i]
				w.State = "ok"
				if w.ObservedAt.After(newest) {
					newest = w.ObservedAt
				}
				if runtimeStale(w.ObservedAt, 45*time.Second) {
					w.State = "stale"
				} else if w.Data.SchemaVersion == nil || *w.Data.SchemaVersion != 1 || w.Data.Ready == nil || !*w.Data.Ready || w.Data.SourceLeaseLive == nil || !*w.Data.SourceLeaseLive {
					w.State = "partial"
				}
				if w.State != "ok" {
					state = "partial"
				}
			}
			if len(workers) > 0 {
				s := observedRuntime(out["workers"].Source, map[string]any{"items": workers, "limit": 5, "truncated": len(workers) == 5}, newest)
				s.Status = state
				if runtimeStale(newest, 45*time.Second) {
					s.Status = "stale"
					s.Reason = "Worker observations are older than 45 seconds"
				}
				out["workers"] = s
			} else {
				out["workers"] = runtimeSource(out["workers"].Source, "No continuous worker observation is available")
			}
		}
	}
	items, err = runtimeRows(ctx, db, `SELECT m FROM console_observe.runtime_provider_metrics() m LIMIT 10`)
	if err == nil && len(items) > 0 {
		out["provider"] = observedRuntime(out["provider"].Source, map[string]any{"items": items, "billingKnown": false}, time.Now().UTC())
	}
	items, err = runtimeRows(ctx, db, `SELECT jsonb_build_object('pending',(SELECT console_observe.runtime_archive_pending()),'batches',COALESCE((SELECT jsonb_agg(to_jsonb(b)) FROM(SELECT network,state,attempts,created_at,verified_at,failure_code FROM console_observe.runtime_archive_batches ORDER BY created_at DESC LIMIT 20)b),'[]'::jsonb),'coverage','Latest 20 batches; manifest/object availability and complete archive totals are not inferred')`)
	if err == nil && len(items) == 1 {
		s := observedRuntime(out["archive"].Source, items[0], time.Now().UTC())
		var archive struct {
			Batches []struct {
				State string `json:"state"`
			} `json:"batches"`
		}
		if json.Unmarshal(items[0], &archive) == nil {
			for _, b := range archive.Batches {
				if b.State == "failed" {
					s.Status = "partial"
					s.Reason = "Archive failures exist in the bounded batch observation"
				}
			}
		}
		out["archive"] = s
	}
	items, err = runtimeRows(ctx, db, `SELECT to_jsonb(d) FROM(SELECT * FROM console_observe.runtime_capacity ORDER BY observed_at DESC,decision_id DESC LIMIT 20)d`)
	if err == nil && len(items) > 0 {
		var head struct {
			ObservedAt time.Time `json:"observed_at"`
		}
		if json.Unmarshal(items[0], &head) == nil {
			s := observedRuntime(out["capacity"].Source, map[string]any{"items": items, "coverage": "Latest 20 bounded decisions; no resize authority"}, head.ObservedAt)
			if runtimeStale(head.ObservedAt, 10*time.Minute) {
				s.Status = "stale"
				s.Reason = "Capacity evidence is older than ten minutes"
			}
			out["capacity"] = s
		}
	} else if err == nil {
		out["capacity"] = runtimeSource(out["capacity"].Source, "No capacity decision has been observed")
	}
	return out
}

func (s *Server) runtime(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	refresh := r.URL.Query().Get("refresh")
	if refresh != "" && refresh != "platform" {
		reply(w, 400, map[string]string{"error": "Invalid diagnostic request."})
		return
	}
	d := RuntimeDiagnostics{SchemaVersion: 1, Platform: s.Settings.RuntimePlatform, ReadOnly: true, Sources: readRuntimeSQL(r.Context(), s.DB)}
	if d.Platform == "" {
		d.Platform = "legacy"
	}
	for _, key := range []string{"cloudRun", "cloudSQL", "cloudBackups", "cloudRecovery", "cloudMetrics"} {
		d.Sources[key] = runtimeSource(key, "Native platform evidence has not been requested or configured")
	}
	if d.Platform == "cloud-run" {
		if refresh == "platform" {
			s.refreshCloud(r.Context())
		}
		s.runtimeCache.mu.Lock()
		for key, source := range s.runtimeCache.sources {
			if source.SampledAt != nil && runtimeStale(*source.SampledAt, 5*time.Minute) {
				source.Status = "stale"
				source.Reason = "Native platform observation is older than five minutes"
			}
			d.Sources[key] = source
		}
		s.runtimeCache.mu.Unlock()
		d.Sources["kubernetes"] = runtimeSource("historical-kubernetes", "Kubernetes, PVC and CNPG evidence is historical and not applicable to the selected Cloud Run runtime")
		x := d.Sources["kubernetes"]
		x.Status = "not-applicable"
		d.Sources["kubernetes"] = x
	} else {
		for _, key := range []string{"cloudRun", "cloudSQL", "cloudBackups", "cloudRecovery", "cloudMetrics"} {
			x := d.Sources[key]
			x.Status = "not-applicable"
			x.Reason = "Cloud Run is not the selected runtime"
			d.Sources[key] = x
		}
	}
	reply(w, 200, d)
}
