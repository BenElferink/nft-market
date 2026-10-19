-- Operators prebuild this ordered safe-stage index concurrently before applying
-- the migration to populated databases. Earlier applied migrations stay immutable.
CREATE INDEX IF NOT EXISTS console_jobs_stage_key ON public.indexer_jobs ((CASE WHEN (CASE WHEN payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN payload->>'kind' ELSE 'other' END)='chain-discover' THEN 'history' WHEN (CASE WHEN payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN payload->>'kind' ELSE 'other' END)='chain-metadata-repair' THEN 'repair' WHEN queue LIKE 'market-%' THEN 'market' ELSE 'catalog' END),(id::text));
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relname='console_jobs_stage_key' AND (NOT i.indisvalid OR NOT i.indisready)) THEN
  RAISE EXCEPTION 'Console unlinked stage index must be valid and ready';
 END IF;
END $$;
-- Structural complements of the existing parent precedence expose safe identity
-- and state only. Legacy work remains observable even without a valid parent.
-- Keep kind projections separate so their ordered index paths survive paging.
CREATE VIEW console_observe.pipeline_unlinked_jobs(kind,key,aux,state,parent_kind,parent_key,parent_aux,stage,unfinished) AS
SELECT 'job'::text AS kind,j.id::text AS key,''::text AS aux,CASE WHEN j.finished_at IS NULL AND j.locked_until>now() THEN 'leased'
 WHEN j.finished_at IS NULL AND j.attempts>=j.max_attempts THEN 'exhausted'
 WHEN j.finished_at IS NULL AND j.run_at>now() THEN 'delayed'
 WHEN j.finished_at IS NULL THEN 'ready'
 WHEN f.job_id IS NOT NULL AND f.resolved_at IS NULL AND (f.parked_at IS NOT NULL OR j.recovery_attempt>=3) THEN 'parked'
 WHEN f.job_id IS NOT NULL AND f.resolved_at IS NULL THEN 'retryable'
 WHEN f.job_id IS NOT NULL THEN 'resolved' ELSE 'complete' END AS state,'unlinked'::text AS parent_kind,(CASE WHEN (CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END)='chain-discover' THEN 'history' WHEN (CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END)='chain-metadata-repair' THEN 'repair' WHEN j.queue LIKE 'market-%' THEN 'market' ELSE 'catalog' END) AS parent_key,''::text AS parent_aux,(CASE WHEN (CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END)='chain-discover' THEN 'history' WHEN (CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END)='chain-metadata-repair' THEN 'repair' WHEN j.queue LIKE 'market-%' THEN 'market' ELSE 'catalog' END) AS stage,j.finished_at IS NULL AS unfinished
 FROM public.indexer_jobs j LEFT JOIN LATERAL(SELECT job_id,resolved_at,parked_at FROM public.queue_failures WHERE job_id=j.id OFFSET 0) f ON true
 WHERE j.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item') AND j.payload->>'kind' IS DISTINCT FROM 'chain-discover' AND j.payload->>'kind' IS DISTINCT FROM 'chain-metadata-repair'
 AND NOT EXISTS(SELECT FROM public.work_windows w WHERE w.id=(CASE WHEN length(j.payload->>'window') BETWEEN 1 AND 512 THEN j.payload->>'window' END) OFFSET 0)
 AND ((CASE WHEN (CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END)='chain-discover' THEN 'history' WHEN (CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END)='chain-metadata-repair' THEN 'repair' WHEN j.queue LIKE 'market-%' THEN 'market' ELSE 'catalog' END)<>'catalog' OR NOT EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=(CASE WHEN j.payload->>'policy' ~ '^[0-9a-f]{56}$' THEN j.payload->>'policy' END)))
 AND(j.payload->>'kind' IS DISTINCT FROM 'market-window' OR NOT EXISTS(SELECT FROM console_observe.pipeline_streams st WHERE st.key=(CASE WHEN j.payload->>'address' ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN j.payload->>'address' END) AND st.aux=(CASE WHEN j.payload->>'stream' IN ('created','spent') THEN j.payload->>'stream' END)||COALESCE(':'||(CASE WHEN j.payload->>'policy' ~ '^[0-9a-f]{56}$' THEN j.payload->>'policy' END),'')));
CREATE VIEW console_observe.pipeline_unlinked_failures(kind,key,aux,state,parent_kind,parent_key,parent_aux,stage,unfinished) AS
SELECT 'job'::text AS kind,f.job_id::text AS key,''::text AS aux,CASE WHEN j.finished_at IS NULL AND j.locked_until>now() THEN 'leased'
 WHEN j.finished_at IS NULL AND j.attempts>=j.max_attempts THEN 'exhausted'
 WHEN j.finished_at IS NULL AND j.run_at>now() THEN 'delayed'
 WHEN j.finished_at IS NULL THEN 'ready'
 WHEN f.job_id IS NOT NULL AND f.resolved_at IS NULL AND (f.parked_at IS NOT NULL OR j.recovery_attempt>=3) THEN 'parked'
 WHEN f.job_id IS NOT NULL AND f.resolved_at IS NULL THEN 'retryable'
 WHEN f.job_id IS NOT NULL THEN 'resolved' ELSE 'complete' END AS state,'unlinked'::text AS parent_kind,(CASE WHEN (CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END)='chain-discover' THEN 'history' WHEN (CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END)='chain-metadata-repair' THEN 'repair' WHEN j.queue LIKE 'market-%' THEN 'market' ELSE 'catalog' END) AS parent_key,''::text AS parent_aux,(CASE WHEN (CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END)='chain-discover' THEN 'history' WHEN (CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END)='chain-metadata-repair' THEN 'repair' WHEN j.queue LIKE 'market-%' THEN 'market' ELSE 'catalog' END) AS stage,j.finished_at IS NULL AS unfinished
 FROM public.queue_failures f JOIN LATERAL(SELECT * FROM public.indexer_jobs WHERE id=f.job_id OFFSET 0) j ON true
 WHERE j.finished_at IS NOT NULL AND j.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item') AND j.payload->>'kind' IS DISTINCT FROM 'chain-discover' AND j.payload->>'kind' IS DISTINCT FROM 'chain-metadata-repair'
 AND NOT EXISTS(SELECT FROM public.work_windows w WHERE w.id=(CASE WHEN length(j.payload->>'window') BETWEEN 1 AND 512 THEN j.payload->>'window' END) OFFSET 0)
 AND ((CASE WHEN (CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END)='chain-discover' THEN 'history' WHEN (CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END)='chain-metadata-repair' THEN 'repair' WHEN j.queue LIKE 'market-%' THEN 'market' ELSE 'catalog' END)<>'catalog' OR NOT EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=(CASE WHEN j.payload->>'policy' ~ '^[0-9a-f]{56}$' THEN j.payload->>'policy' END)))
 AND(j.payload->>'kind' IS DISTINCT FROM 'market-window' OR NOT EXISTS(SELECT FROM console_observe.pipeline_streams st WHERE st.key=(CASE WHEN j.payload->>'address' ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN j.payload->>'address' END) AND st.aux=(CASE WHEN j.payload->>'stream' IN ('created','spent') THEN j.payload->>'stream' END)||COALESCE(':'||(CASE WHEN j.payload->>'policy' ~ '^[0-9a-f]{56}$' THEN j.payload->>'policy' END),'')));
CREATE VIEW console_observe.pipeline_unlinked_policies(kind,key,aux,state,parent_kind,parent_key,parent_aux,stage) AS
SELECT 'policy',p.key,'',p.state,'unlinked','catalog','','catalog'
 FROM console_observe.pipeline_policies p WHERE NOT EXISTS(SELECT FROM public.policy_shards sh WHERE sh.chain='cardano' AND sh.shard=p.shard);
CREATE VIEW console_observe.pipeline_unlinked_windows(kind,key,aux,state,parent_kind,parent_key,parent_aux,stage) AS
SELECT 'window',w.key,'',CASE WHEN w.superseded THEN 'superseded' WHEN w.completed_at IS NOT NULL THEN 'complete' ELSE 'active' END,'unlinked',CASE WHEN w.pipeline='chain' THEN 'catalog' ELSE 'market' END,'',CASE WHEN w.pipeline='chain' THEN 'catalog' ELSE 'market' END
 FROM console_observe.pipeline_windows w
 WHERE (w.pipeline='chain' AND NOT EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=w.policy_id))
 OR(w.pipeline='market' AND NOT EXISTS(SELECT FROM console_observe.pipeline_streams st WHERE st.key=w.address AND st.aux=w.stream||COALESCE(':'||w.policy_id,'')));
CREATE VIEW console_observe.pipeline_unlinked_candidates AS
 SELECT kind,key,aux,state,parent_kind,parent_key,parent_aux,stage FROM console_observe.pipeline_unlinked_jobs UNION ALL
 SELECT * FROM console_observe.pipeline_unlinked_policies UNION ALL
 SELECT * FROM console_observe.pipeline_unlinked_windows;

CREATE FUNCTION console_observe.reconcile_unlinked_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 IF EXISTS(SELECT FROM pg_catalog.pg_roles WHERE rolname='aggro_console_web') THEN
  GRANT SELECT ON console_observe.pipeline_unlinked_candidates,console_observe.pipeline_unlinked_jobs,console_observe.pipeline_unlinked_failures,console_observe.pipeline_unlinked_policies,console_observe.pipeline_unlinked_windows TO aggro_console_web;
 END IF;
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_unlinked_grants() FROM PUBLIC;
CREATE OR REPLACE FUNCTION console_observe.reconcile_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 PERFORM console_observe.reconcile_pipeline_grants();
 PERFORM console_observe.reconcile_diagnostic_grants();
 PERFORM console_observe.reconcile_hierarchy_grants();
 PERFORM console_observe.reconcile_unlinked_grants();
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_grants() FROM PUBLIC;
SELECT console_observe.reconcile_grants();
