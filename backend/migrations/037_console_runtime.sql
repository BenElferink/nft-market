-- Fixed, read-only runtime projections. No raw metrics, lease tokens, endpoint
-- configuration, object locators, manifest bodies or arbitrary errors are exposed.
CREATE VIEW console_observe.runtime_workers AS
 SELECT w.network,w.observed_at,
 jsonb_build_object('schemaVersion',w.metrics->'schemaVersion',
 'chainReady',w.metrics->'chainReady','marketReady',w.metrics->'marketReady',
 'ready',w.metrics->'ready','cpuPercent',w.metrics->'cpuPercent',
 'goMemoryBytes',w.metrics->'goMemoryBytes','sqlConnections',w.metrics->'sqlConnections',
 'sqlMaxConnections',w.metrics->'sqlMaxConnections',
 'sourceLeaseLive',(SELECT l.lease_until>clock_timestamp() FROM public.worker_leases l WHERE l.name='chain-source:'||w.network),
 'sourceLeaseUntil',(SELECT l.lease_until FROM public.worker_leases l WHERE l.name='chain-source:'||w.network),
 'thisSourceOwner',(SELECT l.owner=w.process_id FROM public.worker_leases l WHERE l.name='chain-source:'||w.network),
 'archive',jsonb_build_object('enabled',w.metrics->'archive'->'enabled',
 'healthy',w.metrics->'archive'->'healthy','failures',w.metrics->'archive'->'failures',
 'lastSuccess',w.metrics->'archive'->'lastSuccess')) AS data
 FROM public.worker_processes w;

CREATE VIEW console_observe.runtime_archive_batches AS
 SELECT network,state,attempts,created_at,verified_at,
 CASE WHEN state='failed' THEN 'archive_operation_failed' END AS failure_code
 FROM public.evidence_archive_batches;

-- The console roles intentionally cannot resolve arbitrary public objects.
-- Preserve that boundary while projecting the controller's already safe view.
CREATE VIEW console_observe.runtime_capacity AS
 SELECT decision_id,network,observed_at,action,reason,status,current_workers,
 desired_workers,current_tier,desired_tier,metrics_age_seconds,cost_age_seconds,
 forecast_usd_micros,alert_thresholds_usd,armed,dry_run,evidence_gaps,
 worker_min,worker_max,sql_storage_cap_gib
 FROM public.capacity_diagnostics;

CREATE FUNCTION console_observe.runtime_provider_metrics() RETURNS SETOF jsonb
 LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT to_jsonb(m) FROM public.provider_admission_metrics() m
$$;
CREATE FUNCTION console_observe.runtime_archive_pending() RETURNS jsonb
 LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT jsonb_build_object('pendingObserved',count(*),'truncated',count(*)>100,
 'coverage','First 101 pending records; no complete archive count is inferred')
 FROM(SELECT 1 FROM public.evidence_archive_outbox WHERE state='pending' ORDER BY record_id LIMIT 101)p
$$;
REVOKE ALL ON FUNCTION console_observe.runtime_provider_metrics(),console_observe.runtime_archive_pending() FROM PUBLIC;
CREATE FUNCTION console_observe.reconcile_runtime_grants() RETURNS void
 LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ DECLARE role_name text; BEGIN
 FOREACH role_name IN ARRAY ARRAY['aggro_console_web','aggro_console_collector'] LOOP
  IF EXISTS(SELECT FROM pg_catalog.pg_roles WHERE rolname=role_name) THEN
   EXECUTE format('GRANT SELECT ON console_observe.runtime_workers,console_observe.runtime_archive_batches,console_observe.runtime_capacity TO %I',role_name);
   EXECUTE format('GRANT EXECUTE ON FUNCTION console_observe.runtime_provider_metrics(),console_observe.runtime_archive_pending() TO %I',role_name);
  END IF;
 END LOOP;
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_runtime_grants() FROM PUBLIC;
-- Preserve every previous reconciliation step and its existing permissions.
ALTER FUNCTION console_observe.reconcile_grants() RENAME TO reconcile_pre_runtime_grants;
CREATE FUNCTION console_observe.reconcile_grants() RETURNS void
 LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 PERFORM console_observe.reconcile_pre_runtime_grants();
 PERFORM console_observe.reconcile_runtime_grants();
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_grants() FROM PUBLIC;
SELECT console_observe.reconcile_grants();
