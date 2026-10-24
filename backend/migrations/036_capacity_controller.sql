-- Durable, default-disarmed platform control. Only the schema/operator owner
-- may publish qualification/cost/signal evidence or change activation settings.
CREATE TABLE capacity_controls (
 target_hash text PRIMARY KEY CHECK(target_hash ~ '^[0-9a-f]{64}$'),
 version bigint NOT NULL DEFAULT 1 CHECK(version>0),
 armed boolean NOT NULL DEFAULT false,
 dry_run boolean NOT NULL DEFAULT true,
 evidence jsonb NOT NULL DEFAULT '{}'::jsonb CHECK(jsonb_typeof(evidence)='object' AND pg_column_size(evidence)<=1048576)
);
CREATE TABLE capacity_signal_evidence (
 target_hash text PRIMARY KEY REFERENCES capacity_controls(target_hash),
 observed_at timestamptz NOT NULL,
 receipt_sha256 text NOT NULL CHECK(receipt_sha256 ~ '^[0-9a-f]{64}$'),
 signals jsonb NOT NULL CHECK(jsonb_typeof(signals)='object' AND pg_column_size(signals)<=16384),
 provenance jsonb NOT NULL DEFAULT '{}'::jsonb CHECK(jsonb_typeof(provenance)='object' AND pg_column_size(provenance)<=4096)
);
CREATE FUNCTION capacity_control_version_check() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,public AS $$
BEGIN
 IF NEW.version<>OLD.version+1 THEN RAISE EXCEPTION 'capacity control version must advance exactly once'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER capacity_controls_version BEFORE UPDATE ON capacity_controls FOR EACH ROW EXECUTE FUNCTION capacity_control_version_check();
CREATE TABLE capacity_policy_state (
 target_hash text PRIMARY KEY REFERENCES capacity_controls(target_hash),
 state jsonb NOT NULL CHECK(jsonb_typeof(state)='object' AND pg_column_size(state)<=8192)
);
CREATE TABLE capacity_decisions (
 decision_id text PRIMARY KEY CHECK(decision_id ~ '^[0-9a-f]{64}$'),
 target_hash text NOT NULL,
 network text NOT NULL CHECK(network='mainnet'),
 observed_at timestamptz NOT NULL,
 decision jsonb NOT NULL CHECK(jsonb_typeof(decision)='object' AND pg_column_size(decision)<=16384)
);
CREATE INDEX capacity_decisions_observed ON capacity_decisions(observed_at DESC,decision_id);
CREATE TABLE capacity_intents (
 intent_id text PRIMARY KEY CHECK(intent_id ~ '^[0-9a-f]{32}$'),
 decision_id text NOT NULL UNIQUE REFERENCES capacity_decisions(decision_id),
 target_hash text NOT NULL,
 status text NOT NULL CHECK(status IN('prepared','submitted','ambiguous','succeeded','failed','cancelled')),
 intent jsonb NOT NULL CHECK(jsonb_typeof(intent)='object' AND pg_column_size(intent)<=65536),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE UNIQUE INDEX capacity_one_active_intent ON capacity_intents((true)) WHERE status IN('prepared','submitted','ambiguous');

-- This durable fence survives process/SQL interruption. The same session
-- advisory key as store.Migrate (1095191378) serializes the first intent and
-- maintenance admission. It is not an expiring lease.
CREATE TABLE platform_change_fence (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 kind text NOT NULL DEFAULT '' CHECK(kind IN('','migration','replay','repair','sql-resize')),
 owner text NOT NULL DEFAULT '',
 token bigint NOT NULL DEFAULT 0 CHECK(token>=0),
 started_at timestamptz,
 CHECK((kind='' AND owner='' AND started_at IS NULL) OR (kind<>'' AND owner<>'' AND started_at IS NOT NULL))
);
INSERT INTO platform_change_fence(singleton) VALUES(true);
CREATE TABLE platform_change_recoveries (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 recovered_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 kind text NOT NULL,
 owner text NOT NULL,
 token bigint NOT NULL,
 receipt_sha256 text NOT NULL CHECK(receipt_sha256 ~ '^[0-9a-f]{64}$')
);
CREATE TABLE capacity_operation_recoveries (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 recovered_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 intent_id text NOT NULL,
 target_hash text NOT NULL,
 previous_status text NOT NULL,
 operation text NOT NULL,
 receipt_sha256 text NOT NULL CHECK(receipt_sha256 ~ '^[0-9a-f]{64}$')
);

CREATE FUNCTION capacity_begin_resize(p_owner text) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
DECLARE next_token bigint;
BEGIN
 IF p_owner !~ '^[0-9a-f]{32}$' OR NOT pg_try_advisory_xact_lock(1095191378) THEN RAISE EXCEPTION 'platform change is busy'; END IF;
 UPDATE public.platform_change_fence SET kind='sql-resize',owner=p_owner,token=token+1,started_at=clock_timestamp() WHERE singleton AND kind='' RETURNING token INTO next_token;
 IF next_token IS NULL THEN RAISE EXCEPTION 'platform change is fenced'; END IF;
 RETURN next_token;
END $$;
CREATE FUNCTION capacity_finish_resize(p_owner text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
BEGIN
 IF NOT pg_try_advisory_xact_lock(1095191378) THEN RAISE EXCEPTION 'platform change is busy'; END IF;
 UPDATE public.platform_change_fence SET kind='',owner='',started_at=NULL WHERE singleton AND kind='sql-resize' AND owner=p_owner;
 IF NOT FOUND THEN RAISE EXCEPTION 'platform change owner differs'; END IF;
END $$;
REVOKE ALL ON FUNCTION capacity_begin_resize(text),capacity_finish_resize(text) FROM PUBLIC;
REVOKE ALL ON FUNCTION capacity_control_version_check() FROM PUBLIC;

-- Schema/operator owner only. The receipt must establish physical/API operation
-- termination and exact current target/profile. Neither time nor a dry-run
-- controller may fabricate it. Resolve intent and fence in one transaction.
CREATE FUNCTION capacity_resolve_intent(p_intent text,p_target text,p_operation text,p_receipt text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
DECLARE row_intent public.capacity_intents%ROWTYPE; row_fence public.platform_change_fence%ROWTYPE;
BEGIN
 IF p_receipt IS NULL OR p_receipt !~ '^[0-9a-f]{64}$' OR p_operation IS NULL OR NOT pg_try_advisory_xact_lock(1095191378) THEN RAISE EXCEPTION 'reviewed operation recovery is required'; END IF;
 SELECT * INTO row_intent FROM public.capacity_intents WHERE intent_id=p_intent AND target_hash=p_target AND status IN('prepared','submitted','ambiguous') FOR UPDATE;
 IF NOT FOUND OR COALESCE(row_intent.intent->>'operation','')<>p_operation THEN RAISE EXCEPTION 'operation recovery identity differs'; END IF;
 IF row_intent.intent->>'action'='sql' THEN
  SELECT * INTO row_fence FROM public.platform_change_fence WHERE singleton FOR UPDATE;
  IF row_fence.kind<>'sql-resize' OR row_fence.owner<>p_intent THEN RAISE EXCEPTION 'operation recovery fence differs'; END IF;
  INSERT INTO public.platform_change_recoveries(kind,owner,token,receipt_sha256) VALUES(row_fence.kind,row_fence.owner,row_fence.token,p_receipt);
  PERFORM public.capacity_finish_resize(p_intent);
 END IF;
 INSERT INTO public.capacity_operation_recoveries(intent_id,target_hash,previous_status,operation,receipt_sha256) VALUES(p_intent,p_target,row_intent.status,p_operation,p_receipt);
 UPDATE public.capacity_intents SET status='cancelled',intent=jsonb_set(intent,'{status}','"cancelled"'::jsonb),updated_at=clock_timestamp() WHERE intent_id=p_intent;
 UPDATE public.capacity_decisions SET decision=jsonb_set(jsonb_set(decision,'{status}','"cancelled"'::jsonb),'{reason}','"operator_receipted_resolution"'::jsonb) WHERE decision_id=row_intent.decision_id;
 UPDATE public.capacity_policy_state SET state=CASE WHEN row_intent.intent->>'action'='sql' THEN jsonb_build_object('lastSqlResize',clock_timestamp()) ELSE jsonb_build_object('lastSqlResize',state->'lastSqlResize') END WHERE target_hash=p_target;
END $$;
REVOKE ALL ON FUNCTION capacity_resolve_intent(text,text,text,text) FROM PUBLIC;

-- Reuse the worker's already-qualified Claim-equivalent queue classifier. No
-- raw jobs, payloads, source owners or provider credentials reach this role.
CREATE FUNCTION capacity_queue_age(p_network text) RETURNS TABLE(observed_at timestamptz,oldest_age_seconds double precision)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,public AS $$
 WITH latest AS (
  SELECT w.observed_at,w.metrics->'queues' AS queues FROM public.worker_processes w
  WHERE w.network=p_network AND p_network='mainnet' AND w.metrics->>'ready'='true'
  ORDER BY w.observed_at DESC,w.process_id LIMIT 1
 ), safe AS (
  SELECT l.observed_at,q->>'queue' AS queue,(q->>'oldestAgeSeconds')::double precision AS age
  FROM latest l CROSS JOIN LATERAL jsonb_array_elements(l.queues) q
  WHERE q->>'queue' IN('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item')
 ) SELECT min(s.observed_at),max(s.age) FROM safe s HAVING count(*)=5 AND count(DISTINCT s.queue)=5 AND min(s.age)>=0;
$$;
REVOKE ALL ON FUNCTION capacity_queue_age(text) FROM PUBLIC;

CREATE VIEW capacity_diagnostics AS SELECT
 decision_id,network,observed_at,
 decision->>'action' AS action,decision->>'reason' AS reason,decision->>'status' AS status,
 NULLIF((decision->'current'->>'workers')::integer,0) AS current_workers,
 NULLIF((decision->'desired'->>'workers')::integer,0) AS desired_workers,
 decision->'current'->>'tier' AS current_tier,decision->'desired'->>'tier' AS desired_tier,
 (decision->>'metricsAgeSeconds')::double precision AS metrics_age_seconds,
 (decision->>'costAgeSeconds')::double precision AS cost_age_seconds,
 (decision->>'forecastUsdMicros')::bigint AS forecast_usd_micros,
 ARRAY(SELECT jsonb_array_elements_text(COALESCE(decision->'alertsUsd','[]'::jsonb))::integer) AS alert_thresholds_usd,
 (decision->>'armed')::boolean AS armed,(decision->>'dryRun')::boolean AS dry_run,
 ARRAY(SELECT jsonb_array_elements_text(COALESCE(decision->'evidenceGaps','[]'::jsonb))) AS evidence_gaps,
 1 AS worker_min,2 AS worker_max,500 AS sql_storage_cap_gib
FROM capacity_decisions;
REVOKE ALL ON capacity_diagnostics FROM PUBLIC;

DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_capacity_controller') THEN
  GRANT USAGE ON SCHEMA public TO aggro_capacity_controller;
  GRANT SELECT ON capacity_controls,capacity_signal_evidence,platform_change_fence TO aggro_capacity_controller;
  GRANT SELECT,INSERT,UPDATE ON capacity_policy_state,capacity_decisions,capacity_intents TO aggro_capacity_controller;
  GRANT EXECUTE ON FUNCTION capacity_begin_resize(text),capacity_finish_resize(text),capacity_queue_age(text) TO aggro_capacity_controller;
 END IF;
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_console_collector') THEN GRANT SELECT ON capacity_diagnostics TO aggro_console_collector; END IF;
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_console_web') THEN GRANT SELECT ON capacity_diagnostics TO aggro_console_web; END IF;
END $$;
