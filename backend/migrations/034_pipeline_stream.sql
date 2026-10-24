-- Kind-specific safe candidates retain ordered source paths before the bounded
-- identity page. Their seven columns are the existing stream candidate contract;
-- raw payloads and operational fields never cross the console read boundary.
CREATE VIEW console_observe.pipeline_stream_jobs(kind,key,aux,state,parent_kind,parent_key,parent_aux) AS
 SELECT 'job'::text,j.key,''::text,j.state,'stream'::text,j.address,j.stream||COALESCE(':'||j.policy_id,'')
 FROM console_observe.pipeline_jobs j
 WHERE j.work_kind='market-window'
 AND NOT EXISTS(SELECT FROM public.work_windows w WHERE w.id=j.window_id)
 AND (j.stage<>'catalog' OR NOT EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=j.policy_id))
 AND EXISTS(SELECT FROM console_observe.pipeline_streams s WHERE s.key=j.address AND s.aux=j.stream||COALESCE(':'||j.policy_id,''));

-- Apply the same validated native market/address/id subset as pipeline_windows.
-- Exposing the native equality here lets the planner use its actual selectivity
-- and the concurrent ordered partial index, rather than sorting every window at
-- a historical venue after a CASE projection estimates only one candidate.
CREATE VIEW console_observe.pipeline_stream_windows(kind,key,aux,state,parent_kind,parent_key,parent_aux) AS
 SELECT 'window'::text,w.id,''::text,CASE WHEN COALESCE(w.body->'superseded'='true'::jsonb,false) THEN 'superseded' WHEN w.completed_at IS NOT NULL THEN 'complete' ELSE 'active' END,'stream'::text,w.entity_key,(CASE WHEN w.body->>'stream' IN ('created','spent') THEN w.body->>'stream' END)||COALESCE(':'||(CASE WHEN w.pipeline='chain' AND w.entity_key ~ '^[0-9a-f]{56}$' THEN w.entity_key WHEN w.body->>'policy' ~ '^[0-9a-f]{56}$' THEN w.body->>'policy' END),'')
 FROM public.work_windows w WHERE w.pipeline='market' AND w.entity_key ~ '^addr(_test)?1[0-9a-z]{20,200}$' AND length(w.id) BETWEEN 1 AND 512
 AND EXISTS(SELECT FROM console_observe.pipeline_streams s WHERE s.key=w.entity_key AND s.aux=(CASE WHEN w.body->>'stream' IN ('created','spent') THEN w.body->>'stream' END)||COALESCE(':'||(CASE WHEN w.pipeline='chain' AND w.entity_key ~ '^[0-9a-f]{56}$' THEN w.entity_key WHEN w.body->>'policy' ~ '^[0-9a-f]{56}$' THEN w.body->>'policy' END),''));

CREATE OR REPLACE FUNCTION console_observe.reconcile_hierarchy_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 IF EXISTS(SELECT FROM pg_catalog.pg_roles WHERE rolname='aggro_console_web') THEN
  GRANT SELECT ON console_observe.pipeline_candidates,console_observe.pipeline_stream_candidates,console_observe.pipeline_history_candidates,console_observe.pipeline_stream_jobs,console_observe.pipeline_stream_windows TO aggro_console_web;
 END IF;
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_hierarchy_grants() FROM PUBLIC;
SELECT console_observe.reconcile_hierarchy_grants();
