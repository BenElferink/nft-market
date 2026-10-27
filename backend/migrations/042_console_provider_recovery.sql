-- Collector-only bounded recovery evidence. The web identity reads the existing
-- pipeline snapshot; it never executes this helper or reads provider/job tables.
CREATE FUNCTION console_observe.runtime_provider_recovery() RETURNS jsonb
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
 WITH sampled AS MATERIALIZED (
  SELECT id,CASE WHEN network IN('mainnet','preprod','preview') THEN network ELSE 'unknown' END AS network,
   state,attempts,next_retry_at,created_at,updated_at,escalated_at,resolved_at
  FROM public.provider_session_recovery_episodes
  ORDER BY (resolved_at IS NULL) DESC,updated_at DESC,id DESC LIMIT 101
 ), selected AS MATERIALIZED (
  SELECT * FROM sampled ORDER BY (resolved_at IS NULL) DESC,updated_at DESC,id DESC LIMIT 100
 ), summaries AS (
  SELECT network,count(*) FILTER(WHERE resolved_at IS NULL) AS open_episodes,
   count(*) FILTER(WHERE state='connecting') AS connecting,
   count(*) FILTER(WHERE state='retrying') AS retrying,
   count(*) FILTER(WHERE resolved_at IS NULL AND escalated_at IS NOT NULL) AS escalated,
   count(*) FILTER(WHERE resolved_at IS NOT NULL) AS resolved,
   sum(attempts)::text AS attempts
  FROM selected GROUP BY network
 ), detail AS MATERIALIZED (
  SELECT * FROM selected ORDER BY (resolved_at IS NULL) DESC,updated_at DESC,id DESC LIMIT 20
 ), documents AS (
  SELECT e.id,e.resolved_at,e.updated_at,
   jsonb_build_object('id',e.id::text,'network',e.network,'provider','ogmios','state',e.state,
    'attempts',e.attempts::text,'createdAt',e.created_at,'updatedAt',e.updated_at,
    'nextRetryAt',CASE WHEN e.resolved_at IS NULL AND e.state<>'connecting' AND e.next_retry_at>'epoch'::timestamptz THEN e.next_retry_at END,
    'escalatedAt',e.escalated_at,'resolvedAt',e.resolved_at,
    'lastFailureCode',a.last_failure,'attemptsTruncated',a.more OR e.attempts>a.retained,
    'recentAttempts',a.items) AS document,
   a.more OR e.attempts>a.retained AS attempts_truncated
  FROM detail e CROSS JOIN LATERAL (
   WITH candidates AS MATERIALIZED (
    SELECT token,started_at,finished_at,outcomes FROM public.provider_session_recovery_attempts
    WHERE episode_id=e.id ORDER BY token DESC LIMIT 6
   ), recent AS MATERIALIZED (SELECT * FROM candidates ORDER BY token DESC LIMIT 5)
   SELECT (SELECT count(*)>5 FROM candidates) AS more,(SELECT count(*) FROM recent) AS retained,
    coalesce((SELECT jsonb_agg(jsonb_build_object('startedAt',started_at,'finishedAt',finished_at,
      'outcomes',ARRAY(SELECT kind FROM unnest(outcomes) AS kind
       WHERE kind IN('ready','throttled','transport','auth','protocol','release_failed','close_failed','abandoned')))
      ORDER BY token DESC) FROM recent),'[]'::jsonb) AS items,
    (SELECT kind FROM recent CROSS JOIN LATERAL unnest(outcomes) WITH ORDINALITY AS outcome(kind,n)
     WHERE kind IN('throttled','transport','auth','protocol','release_failed','close_failed','abandoned')
     ORDER BY token DESC,n DESC LIMIT 1) AS last_failure
  ) a
 ), deferred AS MATERIALIZED (
  SELECT run_at FROM public.indexer_jobs
  WHERE finished_at IS NULL AND last_error='provider temporarily unavailable; retry scheduled'
  ORDER BY run_at,id LIMIT 101
 ), deferred_selected AS (SELECT run_at FROM deferred ORDER BY run_at LIMIT 100)
 SELECT jsonb_build_object('schemaVersion',1,'empty',NOT EXISTS(SELECT FROM selected),
  'scope','latest-100-episodes','episodeLimit',100,'episodeDetailsLimit',20,'attemptLimit',5,
  'truncated',(SELECT count(*)>20 FROM sampled) OR coalesce((SELECT bool_or(attempts_truncated) FROM documents),false)
   OR (SELECT count(*)>100 FROM deferred),
  'summary',coalesce((SELECT jsonb_agg(jsonb_build_object('network',network,'provider','ogmios',
   'openEpisodes',open_episodes,'connecting',connecting,'retrying',retrying,'escalated',escalated,
   'resolved',resolved,'attempts',attempts) ORDER BY network) FROM summaries),'[]'::jsonb),
  'episodes',coalesce((SELECT jsonb_agg(document ORDER BY (resolved_at IS NULL) DESC,updated_at DESC,id DESC) FROM documents),'[]'::jsonb),
  'providerDeferredJobs',jsonb_build_object('observed',(SELECT count(*) FROM deferred_selected),'limit',100,
   'truncated',(SELECT count(*)>100 FROM deferred),'nextRetryAt',(SELECT min(run_at) FROM deferred_selected)),
  'physicalClosureProved',false,'billingKnown',false)
$$;
REVOKE ALL ON FUNCTION console_observe.runtime_provider_recovery() FROM PUBLIC;

-- Preserve every prior grant reconciliation step, including late-created roles.
ALTER FUNCTION console_observe.reconcile_grants() RENAME TO reconcile_pre_provider_recovery_grants;
CREATE FUNCTION console_observe.reconcile_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 PERFORM console_observe.reconcile_pre_provider_recovery_grants();
 IF EXISTS(SELECT FROM pg_catalog.pg_roles WHERE rolname='aggro_console_collector') THEN
  GRANT EXECUTE ON FUNCTION console_observe.runtime_provider_recovery() TO aggro_console_collector;
 END IF;
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_grants() FROM PUBLIC;
SELECT console_observe.reconcile_grants();
