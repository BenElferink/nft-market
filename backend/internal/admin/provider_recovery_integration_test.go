package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func seedConsoleRecovery(t *testing.T, db *store.DB, ordinal int, state string, attempts int) int64 {
	t.Helper()
	ctx := context.Background()
	port := fmt.Sprintf("%064x", ordinal)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO provider_admission_ports(network,provider,port_id,lease_owner,lease_token)
 VALUES('mainnet','ogmios',$1,repeat('d',32),99123456789)`, port); err != nil {
		t.Fatal(err)
	}
	var id int64
	err := db.Pool.QueryRow(ctx, `INSERT INTO provider_session_recovery_episodes(network,provider,port_id,predecessor_owner,predecessor_token,state,attempts,
 candidate_owner,candidate_token,created_at,updated_at,next_retry_at,escalated_at,resolved_at)
 VALUES('mainnet','ogmios',$1,repeat('a',32),99123456788,$2,$3,repeat('d',32),99123456789,
 clock_timestamp()-interval '30 seconds',clock_timestamp(),clock_timestamp()+interval '30 seconds',
 CASE WHEN $2='escalated' THEN clock_timestamp()-interval '1 second' END,
 CASE WHEN $2='resolved' THEN clock_timestamp() END) RETURNING id`, port, state, attempts).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	for index := 0; index < attempts; index++ {
		outcomes := []string{"transport"}
		if state == "resolved" && index == attempts-1 {
			outcomes = []string{"ready"}
		}
		if state == "escalated" && index == attempts-1 {
			outcomes = []string{"auth"}
		}
		_, err = db.Pool.Exec(ctx, `INSERT INTO provider_session_recovery_attempts(episode_id,token,owner,started_at,finished_at,outcomes)
 VALUES($1,$2,repeat('d',32),clock_timestamp()-interval '5 seconds',clock_timestamp()-interval '1 second',$3)`, id, int64(99123456000+index), outcomes)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE provider_session_recovery_episodes
 SET resolved_at=CASE WHEN state='resolved' THEN statement_timestamp() END,updated_at=statement_timestamp() WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestProviderRecoverySQLSafeRolesAndCachedRuntime(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	for index, state := range []string{"connecting", "retrying", "escalated", "resolved"} {
		seedConsoleRecovery(t, db, index+1, state, 2)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,last_error,run_at,locked_until,finished_at) VALUES
 ('PRIVATE_QUEUE','{"token":"PRIVATE_PAYLOAD"}','provider temporarily unavailable; retry scheduled',clock_timestamp()+interval '1 minute',NULL,NULL),
 ('PRIVATE_QUEUE','{"token":"PRIVATE_PAYLOAD"}','provider temporarily unavailable; retry scheduled',clock_timestamp()-interval '1 second',NULL,NULL),
 ('PRIVATE_QUEUE','{"token":"PRIVATE_PAYLOAD"}','provider temporarily unavailable; retry scheduled',clock_timestamp(),clock_timestamp()+interval '1 minute',NULL),
 ('PRIVATE_QUEUE','{"token":"PRIVATE_PAYLOAD"}','PRIVATE_RAW_ERROR',clock_timestamp()+interval '1 minute',NULL,NULL),
 ('PRIVATE_QUEUE','{"token":"PRIVATE_PAYLOAD"}','provider temporarily unavailable; retry scheduled',clock_timestamp(),NULL,clock_timestamp())`); err != nil {
		t.Fatal(err)
	}
	collector := diagnosticRoleDB(t, db, "aggro_render_broker")
	web := diagnosticRoleDB(t, db, "aggro_render_console")
	for _, role := range []*store.DB{web} {
		for _, query := range []string{`SELECT * FROM operations.provider_session_recovery_episodes`, `SELECT * FROM operations.provider_session_recovery_attempts`,
			`SELECT * FROM operations.indexer_jobs`, `UPDATE operations.provider_session_recovery_episodes SET state='retrying'`} {
			diagnosticDenied(t, role, query)
		}
	}
	diagnosticDenied(t, web, `SELECT * FROM operations.provider_session_recovery_metrics()`)
	data, _, _, err := collectPipeline(ctx, collector)
	if err != nil {
		t.Fatal(err)
	}
	observation, ok := data["providerRecovery"].(providerRecoveryObservation)
	if !ok || observation.Status != "partial" || observation.ReasonCode != "recovery-escalated" || observation.SampledAt == nil || observation.Data == nil {
		t.Fatalf("recovery collector unavailable: %+v", observation)
	}
	counts := observation.Data.Summary[0]
	if *counts.OpenEpisodes != 3 || *counts.Connecting != 1 || *counts.Retrying != 1 || *counts.Escalated != 1 || *counts.Resolved != 1 || counts.Attempts != "8" || *observation.Data.ProviderDeferredJobs.Observed != 3 {
		t.Fatalf("bounded summary or deferrals incorrect: %+v", observation.Data)
	}
	if err = saveObservation(ctx, collector, "pipeline", "postgresql", "partial", "Database observed; live tip requires a fresh admitted worker observation", data); err != nil {
		t.Fatal(err)
	}
	got := readRuntimeSQL(ctx, web)["providerRecovery"]
	raw, _ := json.Marshal(got)
	for _, forbidden := range []string{"PRIVATE_", strings.Repeat("a", 32), strings.Repeat("d", 32), "99123456789", `"port_id"`, `"owner"`, `"token"`, `"payload"`, `"last_error"`} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatal("private SQL/cache metadata escaped", forbidden, string(raw))
		}
	}
	if got.Status != "partial" || got.SampledAt == nil || !got.SampledAt.Equal(*observation.SampledAt) || !got.CheckedAt.Equal(observation.CheckedAt) {
		t.Fatal("web could not read cached collector projection", got)
	}
	// Request-side projection must still work when the collector helper is gone:
	// the web path has no helper/native/provider dependency and preserves clocks.
	if _, err = db.Pool.Exec(ctx, `ALTER FUNCTION console_observe.runtime_provider_recovery() RENAME TO held_runtime_provider_recovery`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Pool.Exec(context.Background(), `ALTER FUNCTION console_observe.held_runtime_provider_recovery() RENAME TO runtime_provider_recovery`)
	})
	got = readRuntimeSQL(ctx, web)["providerRecovery"]
	if got.Status != "partial" || got.SampledAt == nil || !got.SampledAt.Equal(*observation.SampledAt) {
		t.Fatal("web attempted optional privileged collection", got)
	}
}

func TestProviderRecoverySQLEmptyMissingDeniedAndBaselineIsolation(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	collector := diagnosticRoleDB(t, db, "aggro_render_broker")
	web := diagnosticRoleDB(t, db, "aggro_render_console")
	if got := readRuntimeSQL(ctx, web)["providerRecovery"]; got.Status != "unavailable" || got.SampledAt != nil || string(got.Data) != "null" {
		t.Fatal("no sample became empty", got)
	}
	empty := collectProviderRecovery(ctx, collector)
	if empty.Status != "ok" || empty.Data == nil || !*empty.Data.Empty || len(empty.Data.Summary) != 0 || *empty.Data.ProviderDeferredJobs.Observed != 0 {
		t.Fatalf("observed empty unavailable: %+v", empty)
	}
	for _, missing := range []bool{false, true} {
		if missing {
			if _, err := db.Pool.Exec(ctx, `ALTER FUNCTION console_observe.runtime_provider_recovery() RENAME TO held_runtime_provider_recovery`); err != nil {
				t.Fatal(err)
			}
		} else if _, err := db.Pool.Exec(ctx, `REVOKE EXECUTE ON FUNCTION console_observe.runtime_provider_recovery() FROM aggro_render_broker`); err != nil {
			t.Fatal(err)
		}
		data, status, _, err := collectPipeline(ctx, collector)
		if err != nil || status != "partial" || data["cursors"] == nil || data["queues"] == nil || data["topology"] == nil || data["providerAdmissionStatus"] != "ok" {
			t.Fatal("optional recovery failure discarded valid pipeline", status, err, data)
		}
		observation := data["providerRecovery"].(providerRecoveryObservation)
		want := "permission-denied"
		if missing {
			want = "not-configured"
		}
		if observation.Status != "unavailable" || observation.ReasonCode != want || observation.Data != nil || observation.SampledAt != nil || observation.CheckedAt.IsZero() {
			t.Fatal("optional recovery failure promoted or leaked", observation)
		}
		if err = saveObservation(ctx, collector, "pipeline", "postgresql", status, "Database observed; live tip requires a fresh admitted worker observation", data); err != nil {
			t.Fatal(err)
		}
		got := readRuntimeSQL(ctx, web)["providerRecovery"]
		if got.Status != "unavailable" || got.SampledAt != nil || string(got.Data) != "null" || !got.CheckedAt.Equal(observation.CheckedAt) {
			t.Fatal(got)
		}
		if missing {
			if _, err = db.Pool.Exec(ctx, `ALTER FUNCTION console_observe.held_runtime_provider_recovery() RENAME TO runtime_provider_recovery`); err != nil {
				t.Fatal(err)
			}
		}
		if _, err = db.Pool.Exec(ctx, `GRANT EXECUTE ON FUNCTION console_observe.runtime_provider_recovery() TO aggro_render_broker`); err != nil {
			t.Fatal(err)
		}
	}
	if got := collectProviderRecovery(ctx, collector); got.Status != "ok" {
		t.Fatal("helper grant did not recover", got)
	}
}

func TestProviderRecoverySQLBoundedActiveFirstAndExactAttemptCounters(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	for index := 1; index <= 102; index++ {
		seedConsoleRecovery(t, db, index, "resolved", 1)
	}
	id := seedConsoleRecovery(t, db, 103, "escalated", 7)
	if _, err := db.Pool.Exec(ctx, `UPDATE provider_session_recovery_episodes SET created_at=clock_timestamp()-interval '1 day',updated_at=clock_timestamp()-interval '1 hour',attempts=9007199254740993 WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE provider_session_recovery_attempts SET started_at=clock_timestamp()-interval '2 hours',finished_at=clock_timestamp()-interval '2 hours' WHERE episode_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE provider_session_recovery_episodes SET escalated_at=clock_timestamp()-interval '2 hours' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,last_error,run_at) SELECT 'PRIVATE_QUEUE','{"token":"PRIVATE_PAYLOAD"}',
 'provider temporarily unavailable; retry scheduled',clock_timestamp()+interval '1 minute' FROM generate_series(1,105)`); err != nil {
		t.Fatal(err)
	}
	collector := diagnosticRoleDB(t, db, "aggro_render_broker")
	got := collectProviderRecovery(ctx, collector)
	if got.Status != "partial" || got.Data == nil || !*got.Data.Truncated || len(got.Data.Episodes) != 20 {
		t.Fatalf("bounds unavailable: %+v", got)
	}
	if len(got.Data.Summary) != 1 || *got.Data.Summary[0].OpenEpisodes != 1 || *got.Data.Summary[0].Resolved != 99 {
		t.Fatal("summary not latest100 active-first", got.Data.Summary)
	}
	first := got.Data.Episodes[0]
	if first.State != "escalated" || first.Attempts != "9007199254740993" || len(first.RecentAttempts) != 5 || !*first.AttemptsTruncated || first.LastFailureCode == nil || *first.LastFailureCode != "auth" {
		t.Fatalf("active episode/attempt truncation or bigint changed: %+v", first)
	}
	if *got.Data.ProviderDeferredJobs.Observed != 100 || !*got.Data.ProviderDeferredJobs.Truncated {
		t.Fatal("deferred jobs unbounded", got.Data.ProviderDeferredJobs)
	}
	var indexes int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid WHERE c.relname IN('console_provider_recovery_recent','console_provider_deferred_jobs') AND i.indisvalid AND i.indisready`).Scan(&indexes); err != nil || indexes != 2 {
		t.Fatal("concurrent observation indexes missing", indexes, err)
	}
}

func TestProviderRecoverySQLFixedSearchPath(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	seedConsoleRecovery(t, db, 1, "resolved", 1)
	if _, err := db.Pool.Exec(ctx, `CREATE SCHEMA recovery_shadow;CREATE TABLE recovery_shadow.provider_session_recovery_episodes(secret text);
 INSERT INTO recovery_shadow.provider_session_recovery_episodes VALUES('PRIVATE_SHADOW_SECRET');
 GRANT USAGE ON SCHEMA recovery_shadow TO aggro_render_broker;
 ALTER ROLE aggro_render_broker SET search_path=recovery_shadow,public`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Pool.Exec(context.Background(), `ALTER ROLE aggro_render_broker RESET search_path;DROP SCHEMA IF EXISTS recovery_shadow CASCADE`)
	})
	collector := diagnosticRoleDB(t, db, "aggro_render_broker")
	web := diagnosticRoleDB(t, db, "aggro_render_console")
	if _, err := collector.Pool.Exec(ctx, `SET search_path=recovery_shadow,public`); err != nil {
		t.Fatal(err)
	}
	got := collectProviderRecovery(ctx, collector)
	raw, _ := json.Marshal(got)
	if got.Status != "ok" || got.Data == nil || *got.Data.Empty || strings.Contains(string(raw), "PRIVATE_") {
		t.Fatalf("late role or qualified helper failed: %+v", got)
	}
	for _, role := range []*store.DB{web} {
		for _, query := range []string{`SELECT * FROM operations.provider_session_recovery_episodes`, `SELECT * FROM operations.provider_session_recovery_attempts`,
			`SELECT operations.provider_session_recovery_failure(1::bigint,1::bigint,'transport')`} {
			diagnosticDenied(t, role, query)
		}
	}
}

func TestProviderRecoverySQLLatestCollectorFailureDoesNotRefreshOldSample(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	seedConsoleRecovery(t, db, 1, "resolved", 1)
	collector := diagnosticRoleDB(t, db, "aggro_render_broker")
	web := diagnosticRoleDB(t, db, "aggro_render_console")
	data, status, reason, err := collectPipeline(ctx, collector)
	if err != nil {
		t.Fatal(err)
	}
	if err = saveObservation(ctx, collector, "pipeline", "postgresql", status, reason, data); err != nil {
		t.Fatal(err)
	}
	before := readRuntimeSQL(ctx, web)["providerRecovery"]
	if before.Status != "ok" {
		t.Fatal(before)
	}
	if err = saveObservation(ctx, collector, "pipeline", "postgresql", "unavailable", "Database pipeline observation failed", nil); err != nil {
		t.Fatal(err)
	}
	after := readRuntimeSQL(ctx, web)["providerRecovery"]
	if after.Status != "partial" || after.SampledAt == nil || !after.SampledAt.Equal(*before.SampledAt) || !after.CheckedAt.Equal(before.CheckedAt) || string(after.Data) != string(before.Data) {
		t.Fatal("failed latest pass refreshed historical recovery", before, after)
	}
	stale := recoveryFixture(t, "empty")
	stale.CheckedAt = stale.CheckedAt.Add(-3 * time.Minute)
	at := stale.SampledAt.Add(-3 * time.Minute)
	stale.SampledAt = &at
	parent := recoveryParent(t, stale)
	if _, err = db.Pool.Exec(ctx, `UPDATE console_observe.snapshots SET sampled_at=$1,last_success_at=$1,data=$2 WHERE section='pipeline'`, parent.SampledAt, parent.Data); err != nil {
		t.Fatal(err)
	}
	if after = readRuntimeSQL(ctx, web)["providerRecovery"]; after.Status != "stale" || !after.CheckedAt.Equal(stale.CheckedAt) {
		t.Fatal("parent stale became healthy", after)
	}
	deadline, cancel := context.WithTimeout(ctx, time.Second)
	cancel()
	if failed := collectProviderRecovery(deadline, collector); failed.Status != "unavailable" || failed.SampledAt != nil || failed.Data != nil {
		t.Fatal("cancelled read became empty", failed)
	}
}

func TestProviderRecoverySQLLockedPrefixHasBoundedIndexedWork(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,last_error,run_at,locked_until)
 SELECT 'PRIVATE_QUEUE','{}','provider temporarily unavailable; retry scheduled',
 statement_timestamp()-interval '1 day'+g*interval '1 millisecond',statement_timestamp()+interval '1 day'
 FROM generate_series(1,20000) g;
 INSERT INTO indexer_jobs(queue,payload,last_error,run_at)
 SELECT 'PRIVATE_QUEUE','{}','provider temporarily unavailable; retry scheduled',statement_timestamp()+interval '1 minute'
 FROM generate_series(1,120);ANALYZE indexer_jobs`); err != nil {
		t.Fatal(err)
	}
	collector := diagnosticRoleDB(t, db, "aggro_render_broker")
	got := collectProviderRecovery(ctx, collector)
	if got.Status != "partial" || got.Data == nil || *got.Data.ProviderDeferredJobs.Observed != 100 || !*got.Data.ProviderDeferredJobs.Truncated ||
		got.Data.ProviderDeferredJobs.NextRetryAt == nil || !got.Data.ProviderDeferredJobs.NextRetryAt.Before(time.Now().Add(-time.Hour)) {
		t.Fatal("locked jobs were scanned away or became a waiting/health claim", got)
	}
	var raw []byte
	if err := db.Pool.QueryRow(ctx, `EXPLAIN(ANALYZE,BUFFERS,FORMAT JSON)
 SELECT run_at FROM operations.indexer_jobs
 WHERE finished_at IS NULL AND last_error='provider temporarily unavailable; retry scheduled'
 ORDER BY run_at,id LIMIT 101`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var plans []struct {
		Plan map[string]any `json:"Plan"`
	}
	if err := json.Unmarshal(raw, &plans); err != nil || len(plans) != 1 {
		t.Fatal("EXPLAIN shape", err)
	}
	var indexed bool
	var visit func(map[string]any)
	visit = func(node map[string]any) {
		if node["Index Name"] == "console_provider_deferred_jobs" {
			indexed = true
			if node["Actual Rows"] != float64(101) || node["Actual Loops"] != float64(1) || (node["Rows Removed by Filter"] != nil && node["Rows Removed by Filter"] != float64(0)) {
				t.Fatal("indexed work exceeded101lookahead", string(raw))
			}
		}
		if children, ok := node["Plans"].([]any); ok {
			for _, child := range children {
				visit(child.(map[string]any))
			}
		}
	}
	visit(plans[0].Plan)
	if !indexed {
		t.Fatal("bounded partial index not used", string(raw))
	}
	t.Logf("20000locked-prefix rows; exact recorded-marker query visits101indexed rows and removes0byfilter")
}

func TestProviderRecoverySQLZeroAttemptPrecreationDeadlineSurvivesCache(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	var id int64
	var created, due time.Time
	if _, err := db.Pool.Exec(ctx, `INSERT INTO provider_admission_ports(network,provider,port_id)VALUES('mainnet','ogmios',repeat('a',64))`); err != nil {
		t.Fatal(err)
	}
	if err := db.Pool.QueryRow(ctx, `WITH admission AS MATERIALIZED(SELECT clock_timestamp()-interval '1 millisecond' AS at)
 INSERT INTO provider_session_recovery_episodes(network,provider,port_id,predecessor_owner,predecessor_token,state,next_retry_at)
 SELECT 'mainnet','ogmios',repeat('a',64),repeat('d',32),17,'retrying',at FROM admission
 RETURNING id,created_at,next_retry_at`).Scan(&id, &created, &due); err != nil {
		t.Fatal(err)
	}
	if !due.Before(created) {
		t.Fatal("fixture must match041second-grant producer clock order", created, due)
	}
	collector := diagnosticRoleDB(t, db, "aggro_render_broker")
	web := diagnosticRoleDB(t, db, "aggro_render_console")
	data, status, reason, err := collectPipeline(ctx, collector)
	if err != nil {
		t.Fatal(err)
	}
	observation := data["providerRecovery"].(providerRecoveryObservation)
	if observation.Status != "partial" || observation.Data == nil || len(observation.Data.Episodes) != 1 {
		t.Fatal("legitimate durable retry dropped", observation)
	}
	episode := observation.Data.Episodes[0]
	if episode.ID != fmt.Sprint(id) || episode.Attempts != "0" || len(episode.RecentAttempts) != 0 || episode.LastFailureCode != nil ||
		!episode.CreatedAt.Equal(created) || episode.NextRetryAt == nil || !episode.NextRetryAt.Equal(due) {
		t.Fatal("initial retry state was rebased", episode)
	}
	if err = saveObservation(ctx, collector, "pipeline", "postgresql", status, reason, data); err != nil {
		t.Fatal(err)
	}
	result := readRuntimeSQL(ctx, web)["providerRecovery"]
	var cached providerRecoveryData
	if result.Status != "partial" || json.Unmarshal(result.Data, &cached) != nil || len(cached.Episodes) != 1 ||
		!cached.Episodes[0].CreatedAt.Equal(created) || !cached.Episodes[0].NextRetryAt.Equal(due) {
		t.Fatal("cache did not preserve exact due producer clocks", result)
	}
}

func TestProviderRecoverySQLLifecycleAndSummaryCacheContradictionsRemainUnknown(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	seedConsoleRecovery(t, db, 1, "resolved", 2)
	collector := diagnosticRoleDB(t, db, "aggro_render_broker")
	web := diagnosticRoleDB(t, db, "aggro_render_console")
	data, status, reason, err := collectPipeline(ctx, collector)
	if err != nil {
		t.Fatal(err)
	}
	baseline := data["providerRecovery"].(providerRecoveryObservation)
	if baseline.Status != "ok" || baseline.Data == nil || len(baseline.Data.Episodes) != 1 {
		t.Fatal("coherent native lifecycle was rejected", baseline)
	}
	if err = saveObservation(ctx, collector, "pipeline", "postgresql", status, reason, data); err != nil {
		t.Fatal(err)
	}
	if got := readRuntimeSQL(ctx, web)["providerRecovery"]; got.Status != "ok" || got.SampledAt == nil || !got.SampledAt.Equal(*baseline.SampledAt) {
		t.Fatal("native lifecycle did not survive collector/cache/web boundary", got)
	}
	raw, err := json.Marshal(baseline)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*providerRecoveryObservation){
		"resolution predates creation": func(o *providerRecoveryObservation) {
			at := o.Data.Episodes[0].CreatedAt.Add(-time.Microsecond)
			o.Data.Episodes[0].ResolvedAt = &at
		},
		"attempt finishes after resolution": func(o *providerRecoveryObservation) {
			o.Data.Episodes[0].ResolvedAt = &o.Data.Episodes[0].CreatedAt
		},
		"summary denies visible retry": func(o *providerRecoveryObservation) {
			o.Data.Episodes[0].State, o.Data.Episodes[0].ResolvedAt = "retrying", nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			var changed providerRecoveryObservation
			if err := json.Unmarshal(raw, &changed); err != nil {
				t.Fatal(err)
			}
			change(&changed)
			changed.Status, changed.ReasonCode = providerRecoveryState(changed.Data)
			data["providerRecovery"] = changed
			if err := saveObservation(ctx, collector, "pipeline", "postgresql", status, reason, data); err != nil {
				t.Fatal(err)
			}
			if got := readRuntimeSQL(ctx, web)["providerRecovery"]; got.Status != "unavailable" || got.SampledAt != nil || string(got.Data) != "null" {
				t.Fatal("inconsistent cached evidence became a qualified recovery observation", got)
			}
		})
	}
	// Cached evidence cannot alter the source tables. The collector still obtains
	// the original coherent SQL projection with a fresh bounded observation.
	if got := collectProviderRecovery(ctx, collector); got.Status != "ok" || got.Data == nil || got.Data.Episodes[0].State != "resolved" {
		t.Fatal("cache rejection changed the underlying recovery lifecycle", got)
	}
}

func TestProviderRecoverySQLConnectingEscalationOverlapSurvivesCache(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	id := seedConsoleRecovery(t, db, 1, "connecting", 2)
	if _, err := db.Pool.Exec(ctx, `UPDATE provider_session_recovery_episodes
 SET escalated_at=created_at+interval '1 second',updated_at=clock_timestamp() WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	collector := diagnosticRoleDB(t, db, "aggro_render_broker")
	web := diagnosticRoleDB(t, db, "aggro_render_console")
	data, status, reason, err := collectPipeline(ctx, collector)
	if err != nil {
		t.Fatal(err)
	}
	observation := data["providerRecovery"].(providerRecoveryObservation)
	if observation.Status != "partial" || observation.ReasonCode != "recovery-escalated" || observation.Data == nil || len(observation.Data.Summary) != 1 {
		t.Fatal("legitimate connecting episode lost its persistent escalation flag", observation)
	}
	counts := observation.Data.Summary[0]
	if *counts.OpenEpisodes != 1 || *counts.Connecting != 1 || *counts.Escalated != 1 || *counts.Retrying != 0 || counts.Attempts != "2" {
		t.Fatal("connecting and escalated counters must be allowed to overlap", counts)
	}
	if err = saveObservation(ctx, collector, "pipeline", "postgresql", status, reason, data); err != nil {
		t.Fatal(err)
	}
	if got := readRuntimeSQL(ctx, web)["providerRecovery"]; got.Status != "partial" || got.SampledAt == nil || !got.SampledAt.Equal(*observation.SampledAt) {
		t.Fatal("legitimate overlapping counters were rejected at the web boundary", got)
	}
}

func TestProviderRecoverySQLNativeReadyProducerClocksSurviveCache(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	id := seedConsoleRecovery(t, db, 1, "connecting", 1)
	// Give the candidate its real fenced token and unfinished attempt. Only the
	// already-installed 041 ready function performs the logical resolution.
	if _, err := db.Pool.Exec(ctx, `UPDATE provider_session_recovery_attempts
 SET token=99123456789,outcomes='{}',finished_at=NULL WHERE episode_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE provider_admission_ports SET usable_until=clock_timestamp()+interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	// The first budget-v1 replacement can carry an admission clock captured
	// just before the episode INSERT evaluates its created_at default.
	if _, err := db.Pool.Exec(ctx, `UPDATE provider_session_recovery_attempts a SET started_at=e.created_at-interval '315 microseconds'
 FROM provider_session_recovery_episodes e WHERE a.episode_id=e.id AND e.id=$1`, id); err != nil {
		t.Fatal(err)
	}
	var accepted bool
	if err := db.Pool.QueryRow(ctx, `SELECT operations.provider_ogmios_session_outcome('mainnet','ogmios',$1,$2,99123456789,'ready')`,
		fmt.Sprintf("%064x", 1), strings.Repeat("d", 32)).Scan(&accepted); err != nil || !accepted {
		t.Fatal("native ready transition failed", accepted, err)
	}
	var updated, resolved, finished, created, started time.Time
	if err := db.Pool.QueryRow(ctx, `SELECT e.updated_at,e.resolved_at,a.finished_at,e.created_at,a.started_at
 FROM provider_session_recovery_episodes e JOIN provider_session_recovery_attempts a ON a.episode_id=e.id
 WHERE e.id=$1`, id).Scan(&updated, &resolved, &finished, &created, &started); err != nil {
		t.Fatal(err)
	}
	if finished.After(updated) || finished.After(resolved) {
		t.Fatal("041 ready transition violated its separate-statement ordering", finished, updated, resolved)
	}
	collector := diagnosticRoleDB(t, db, "aggro_render_broker")
	web := diagnosticRoleDB(t, db, "aggro_render_console")
	data, status, reason, err := collectPipeline(ctx, collector)
	if err != nil {
		t.Fatal(err)
	}
	observation := data["providerRecovery"].(providerRecoveryObservation)
	if observation.Status != "ok" || observation.Data == nil || len(observation.Data.Episodes) != 1 ||
		!observation.Data.Episodes[0].UpdatedAt.Equal(updated) || !observation.Data.Episodes[0].ResolvedAt.Equal(resolved) {
		t.Fatal("exact native ready clocks were rejected or rebased", observation)
	}
	if err = saveObservation(ctx, collector, "pipeline", "postgresql", status, reason, data); err != nil {
		t.Fatal(err)
	}
	got := readRuntimeSQL(ctx, web)["providerRecovery"]
	var projected providerRecoveryData
	if got.Status != "ok" || json.Unmarshal(got.Data, &projected) != nil || len(projected.Episodes) != 1 ||
		!projected.Episodes[0].UpdatedAt.Equal(updated) || !projected.Episodes[0].ResolvedAt.Equal(resolved) ||
		!projected.Episodes[0].CreatedAt.Equal(created) || !projected.Episodes[0].RecentAttempts[0].StartedAt.Equal(started) ||
		!projected.Episodes[0].RecentAttempts[0].FinishedAt.Equal(finished) {
		t.Fatal("web projection changed native lifecycle clocks", got)
	}
	t.Logf("native041 ready clocks preserved: finished=%s updated=%s resolved=%s", finished.Format(time.RFC3339Nano), updated.Format(time.RFC3339Nano), resolved.Format(time.RFC3339Nano))
}
