-- Fixed safe-projection indexes. Operators prebuild these concurrently before
-- migration on populated databases; IF NOT EXISTS keeps fresh installs atomic.
CREATE INDEX IF NOT EXISTS console_jobs_window ON public.indexer_jobs ((CASE WHEN length(payload->>'window') BETWEEN 1 AND 512 THEN payload->>'window' END));
CREATE INDEX IF NOT EXISTS console_jobs_policy ON public.indexer_jobs ((CASE WHEN payload->>'policy' ~ '^[0-9a-f]{56}$' THEN payload->>'policy' END));
CREATE INDEX IF NOT EXISTS console_jobs_address_key ON public.indexer_jobs ((CASE WHEN payload->>'address' ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN payload->>'address' END),(id::text));
CREATE INDEX IF NOT EXISTS console_jobs_address ON public.indexer_jobs ((CASE WHEN payload->>'address' ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN payload->>'address' END));
CREATE INDEX IF NOT EXISTS console_jobs_datum ON public.indexer_jobs ((COALESCE(waiting_datum_hash,CASE WHEN payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN payload->'match'->>'datum_hash' END)));
CREATE INDEX IF NOT EXISTS console_jobs_waiting_datum ON public.indexer_jobs(waiting_datum_hash) WHERE finished_at IS NULL AND waiting_datum_hash IS NOT NULL;
CREATE INDEX IF NOT EXISTS console_jobs_id_text ON public.indexer_jobs ((id::text));
CREATE INDEX IF NOT EXISTS console_windows_policy ON public.work_windows ((CASE WHEN pipeline='chain' AND entity_key ~ '^[0-9a-f]{56}$' THEN entity_key WHEN body->>'policy' ~ '^[0-9a-f]{56}$' THEN body->>'policy' END),id);
CREATE INDEX IF NOT EXISTS console_windows_address ON public.work_windows ((CASE WHEN pipeline='market' AND entity_key ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN entity_key END),id);
CREATE STATISTICS IF NOT EXISTS public.console_jobs_stream_selectivity (mcv,dependencies) ON (CASE WHEN payload->>'address' ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN payload->>'address' END),(CASE WHEN payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN payload->>'kind' ELSE 'other' END),((CASE WHEN payload->>'stream' IN ('created','spent') THEN payload->>'stream' END)||COALESCE(':'||(CASE WHEN payload->>'policy' ~ '^[0-9a-f]{56}$' THEN payload->>'policy' END),'')) FROM public.indexer_jobs;
CREATE STATISTICS IF NOT EXISTS public.console_windows_stream_selectivity (mcv,dependencies) ON (CASE WHEN pipeline='market' AND entity_key ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN entity_key END),((CASE WHEN body->>'stream' IN ('created','spent') THEN body->>'stream' END)||COALESCE(':'||(CASE WHEN pipeline='chain' AND entity_key ~ '^[0-9a-f]{56}$' THEN entity_key WHEN body->>'policy' ~ '^[0-9a-f]{56}$' THEN body->>'policy' END),'')) FROM public.work_windows;
CREATE INDEX IF NOT EXISTS console_jobs_history_key ON public.indexer_jobs ((payload->>'kind'),(id::text)) WHERE payload->>'kind' IN ('chain-discover','chain-metadata-repair');
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relname IN ('console_jobs_window','console_jobs_policy','console_jobs_waiting_datum','console_jobs_datum','console_jobs_address','console_jobs_address_key','console_jobs_history_key','console_jobs_id_text','console_windows_policy','console_windows_address') AND (NOT i.indisvalid OR NOT i.indisready)) THEN
  RAISE EXCEPTION 'Console hierarchy indexes must be valid and ready; rebuild interrupted concurrent indexes before migration';
 END IF;
END $$;

-- Resolve parent existence once per job. Joining primary/unique keys avoids
-- repeated correlated window scans while retaining the exact parent precedence.
CREATE OR REPLACE VIEW console_observe.pipeline_job_links AS
 SELECT j.*,
 CASE WHEN w.id IS NOT NULL THEN 'window'
 WHEN j.work_kind='chain-metadata-repair' THEN CASE WHEN EXISTS(SELECT FROM public.chain_metadata_repair WHERE chain='cardano') THEN 'repair' ELSE 'stage' END
 WHEN j.work_kind='chain-discover' THEN CASE WHEN EXISTS(SELECT FROM public.chain_history_cursor WHERE chain='cardano') THEN 'history' ELSE 'stage' END
 WHEN p.key IS NOT NULL AND j.stage='catalog' THEN 'policy'
 WHEN j.work_kind='market-window' AND s.key IS NOT NULL THEN 'stream'
 ELSE 'unlinked' END AS parent_kind,
 CASE WHEN w.id IS NOT NULL THEN j.window_id
 WHEN j.work_kind='chain-metadata-repair' THEN CASE WHEN EXISTS(SELECT FROM public.chain_metadata_repair WHERE chain='cardano') THEN 'cardano' ELSE 'repair' END
 WHEN j.work_kind='chain-discover' THEN CASE WHEN EXISTS(SELECT FROM public.chain_history_cursor WHERE chain='cardano') THEN 'cardano' ELSE 'history' END
 WHEN p.key IS NOT NULL AND j.stage='catalog' THEN j.policy_id
 WHEN j.work_kind='market-window' AND s.key IS NOT NULL THEN j.address ELSE j.stage END AS parent_key,
 CASE WHEN w.id IS NOT NULL OR j.work_kind IN ('chain-metadata-repair','chain-discover') OR (j.stage='catalog' AND p.key IS NOT NULL) THEN ''
 WHEN j.work_kind='market-window' AND s.key IS NOT NULL THEN j.stream||COALESCE(':'||j.policy_id,'') ELSE '' END AS parent_aux
 FROM console_observe.pipeline_jobs j
 LEFT JOIN LATERAL(SELECT id FROM public.work_windows WHERE id=j.window_id OFFSET 0) w ON true
 LEFT JOIN console_observe.pipeline_policies p ON p.key=j.policy_id
 LEFT JOIN console_observe.pipeline_streams s ON s.key=j.address AND s.aux=j.stream||COALESCE(':'||j.policy_id,'');

-- Constrain relationship probes before evaluating their safe parent projections.
CREATE OR REPLACE VIEW console_observe.pipeline_base_nodes AS
SELECT 'history'::text AS kind,h.chain::text AS key,''::text AS aux,'Accepted ledger history'::text AS label,'observed'::text AS state,jsonb_build_object('acceptedSlot',h.slot,'coveredSlot',h.covered_slot,'height',h.height) AS metrics,jsonb_build_object('chain',h.chain,'updatedAt',h.updated_at,'startedAt',h.started_at) AS details,'stage'::text AS parent_kind,'history'::text AS parent_key,''::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_job_links j WHERE j.work_kind='chain-discover' AND j.parent_kind='history' AND j.parent_key=h.chain) AS has_children FROM public.chain_history_cursor h WHERE h.chain='cardano'
UNION ALL
SELECT 'repair'::text AS kind,r.chain::text AS key,''::text AS aux,'Independent metadata repair'::text AS label,r.state::text AS state,jsonb_build_object('slot',r.slot,'targetSlot',r.target_slot,'height',r.height,'targetHeight',r.target_height) AS metrics,jsonb_build_object('chain',r.chain,'updatedAt',r.updated_at,'startedAt',r.started_at,'completedAt',r.completed_at) AS details,'stage'::text AS parent_kind,'repair'::text AS parent_key,''::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_job_links j WHERE j.work_kind='chain-metadata-repair' AND j.parent_kind='repair' AND j.parent_key=r.chain) AS has_children FROM public.chain_metadata_repair r WHERE r.chain='cardano'
UNION ALL
SELECT 'shard'::text AS kind,s.shard::text AS key,''::text AS aux,'Catalog shard '||s.shard::text AS label,CASE WHEN s.current_policy IS NOT NULL AND s.lease_until>extract(epoch FROM now())*1000 THEN 'leased' WHEN s.idle_until>extract(epoch FROM now())*1000 THEN 'delayed' WHEN s.current_policy IS NOT NULL THEN 'ready' ELSE 'idle' END::text AS state,jsonb_build_object('shard',s.shard,'leaseUntil',s.lease_until,'idleUntil',s.idle_until) AS metrics,jsonb_build_object('currentPolicy',s.current_policy,'afterPolicy',s.after_policy,'policyExists',EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=s.current_policy)) AS details,'stage'::text AS parent_kind,'catalog'::text AS parent_key,''::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.shard=s.shard) AS has_children FROM public.policy_shards s WHERE s.chain='cardano'
UNION ALL
SELECT 'policy'::text AS kind,p.key::text AS key,''::text AS aux,p.key::text AS label,p.state::text AS state,jsonb_build_object('cursorSlot',p.catalog_cursor_slot,'epoch',p.catalog_epoch,'retryableErrors',p.catalog_retryable_errors) AS metrics,jsonb_build_object('policyId',p.key,'assetsComplete',p.assets_complete,'gapParked',p.catalog_gap_parked,'shard',p.shard,'windowId',p.window_id,'windowExists',EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=p.window_id)) AS details,CASE WHEN EXISTS(SELECT FROM public.policy_shards s WHERE s.chain='cardano' AND s.shard=p.shard) THEN 'shard' ELSE 'unlinked' END::text AS parent_kind,CASE WHEN EXISTS(SELECT FROM public.policy_shards s WHERE s.chain='cardano' AND s.shard=p.shard) THEN p.shard::text ELSE 'catalog' END::text AS parent_key,''::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.policy_id=p.key AND w.pipeline='chain' AND w.parent_kind='policy' AND w.parent_key=p.key) OR EXISTS(SELECT FROM console_observe.pipeline_jobs j WHERE j.policy_id=p.key AND j.stage='catalog' AND j.work_kind NOT IN ('chain-metadata-repair','chain-discover') AND NOT EXISTS(SELECT FROM public.work_windows jw WHERE jw.id=j.window_id)) AS has_children FROM console_observe.pipeline_policies p WHERE true
UNION ALL
SELECT 'venue'::text AS kind,v.key::text AS key,''::text AS aux,v.key::text AS label,CASE WHEN v.lease_until>extract(epoch FROM now())*1000 THEN 'leased' ELSE 'idle' END::text AS state,jsonb_build_object('createdSlot',v.created_slot,'spentSlot',v.spent_slot,'targetSlot',v.target_slot,'leaseUntil',v.lease_until) AS metrics,jsonb_build_object('address',v.key) AS details,'stage'::text AS parent_kind,'market'::text AS parent_key,''::text AS parent_aux,true AS has_children FROM console_observe.pipeline_venues v WHERE true
UNION ALL
SELECT 'resync'::text AS kind,r.key::text AS key,r.aux::text AS aux,'Policy resync '||r.key::text AS label,CASE WHEN r.target_slot IS NULL OR r.created_slot IS NULL OR r.spent_slot IS NULL THEN 'unknown' WHEN r.created_slot>=r.target_slot AND r.spent_slot>=r.target_slot THEN 'complete' ELSE 'incomplete' END::text AS state,jsonb_build_object('epoch',r.epoch,'targetSlot',r.target_slot,'createdSlot',r.created_slot,'spentSlot',r.spent_slot) AS metrics,jsonb_build_object('policyId',r.key,'address',r.aux,'policyExists',EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=r.key),'venueExists',EXISTS(SELECT FROM console_observe.pipeline_venues v WHERE v.key=r.aux)) AS details,'stage'::text AS parent_kind,'resync'::text AS parent_key,''::text AS parent_aux,true AS has_children FROM console_observe.pipeline_resync r WHERE true
UNION ALL
SELECT 'stream'::text AS kind,s.key::text AS key,s.aux::text AS aux,s.stream||' outputs'::text AS label,CASE WHEN s.window_id IS NOT NULL THEN 'active' WHEN s.target_slot IS NOT NULL AND s.slot>=s.target_slot THEN 'complete' ELSE 'idle' END::text AS state,jsonb_build_object('slot',s.slot,'targetSlot',s.target_slot) AS metrics,jsonb_build_object('address',s.key,'stream',s.stream,'policyId',s.policy_id,'windowId',s.window_id,'windowExists',EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=s.window_id)) AS details,s.parent_kind::text AS parent_kind,s.parent_key::text AS parent_key,s.parent_aux::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.address=s.key AND w.parent_kind='stream' AND w.parent_key=s.key AND w.parent_aux=s.aux) OR EXISTS(SELECT FROM console_observe.pipeline_job_links j WHERE j.address=s.key AND j.work_kind='market-window' AND j.stream||COALESCE(':'||j.policy_id,'')=s.aux AND j.parent_kind='stream' AND j.parent_key=s.key AND j.parent_aux=s.aux) AS has_children FROM console_observe.pipeline_streams s WHERE true
UNION ALL
SELECT 'window'::text AS kind,w.key::text AS key,''::text AS aux,w.key::text AS label,CASE WHEN w.superseded THEN 'superseded' WHEN w.completed_at IS NOT NULL THEN 'complete' ELSE 'active' END::text AS state,jsonb_build_object('epoch',w.epoch,'startSlot',w.start_slot,'endSlot',w.end_slot,'pending',w.pending) AS metrics,jsonb_build_object('pipeline',w.pipeline,'entityKey',w.entity_key,'policyId',w.policy_id,'address',w.address,'stream',w.stream,'completedAt',w.completed_at,'superseded',w.superseded,'supersededAt',w.superseded_at,'currentGeneration',CASE WHEN w.pipeline='chain' THEN (SELECT COALESCE(c.catalog_epoch,0)=w.epoch FROM public.collections c WHERE c.chain='cardano' AND c.policy_id=w.policy_id) WHEN w.policy_id IS NOT NULL THEN (SELECT r.epoch=w.epoch FROM console_observe.pipeline_resync r WHERE r.key=w.policy_id AND r.aux=w.address) END,'policyExists',EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=w.policy_id),'venueExists',EXISTS(SELECT FROM console_observe.pipeline_venues v WHERE v.key=w.address)) AS details,w.parent_kind::text AS parent_kind,w.parent_key::text AS parent_key,w.parent_aux::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_jobs j WHERE j.window_id=w.key) AS has_children FROM console_observe.pipeline_windows w WHERE true
UNION ALL
SELECT 'job'::text AS kind,j.key::text AS key,''::text AS aux,j.work_kind||' / '||j.key::text AS label,j.state::text AS state,jsonb_build_object('attempts',j.attempts,'maxAttempts',j.max_attempts,'recoveryAttempt',j.recovery_attempt,'epoch',j.epoch) AS metrics,jsonb_build_object('queue',j.queue,'workKind',j.work_kind,'policyId',j.policy_id,'unit',j.unit,'address',j.address,'stream',j.stream,'windowId',j.window_id,'datumHash',j.datum_hash,'waitingDatum',j.waiting_datum_hash IS NOT NULL AND j.state IN ('ready','leased','delayed'),'datumExists',(EXISTS(SELECT FROM public.datum_lookup_state d WHERE d.hash=j.datum_hash) OR EXISTS(SELECT FROM public.indexer_jobs waiting WHERE waiting.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item') AND waiting.finished_at IS NULL AND waiting.waiting_datum_hash IS NOT NULL AND waiting.waiting_datum_hash=j.datum_hash)),'runAt',j.run_at,'leaseUntil',j.locked_until,'createdAt',j.created_at,'finishedAt',j.finished_at,'failedAt',j.failed_at,'parkedAt',j.parked_at,'windowSuperseded',(SELECT w.superseded FROM console_observe.pipeline_windows w WHERE w.key=j.window_id),'linkage',CASE WHEN j.parent_kind='window' THEN 'window' WHEN j.window_id IS NOT NULL THEN 'missingWindow' WHEN j.work_kind IN ('sync-asset','scan-output','spend-tx') THEN 'legacyUnlinked' ELSE 'direct' END,'policyExists',EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=j.policy_id),'venueExists',EXISTS(SELECT FROM console_observe.pipeline_venues v WHERE v.key=j.address),'windowExists',EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=j.window_id)) AS details,j.parent_kind::text AS parent_kind,j.parent_key::text AS parent_key,j.parent_aux::text AS parent_aux,false AS has_children FROM console_observe.pipeline_job_links j WHERE true
UNION ALL
SELECT 'datum'::text AS kind,d.key::text AS key,''::text AS aux,d.key::text AS label,d.state::text AS state,jsonb_build_object('misses',d.misses) AS metrics,jsonb_build_object('datumHash',d.key,'gatePresent',d.gate_present,'nextRemoteAt',d.next_remote_at,'leaseUntil',d.lease_until,'failureKind',d.failure_kind,'updatedAt',d.updated_at) AS details,'stage'::text AS parent_kind,'datum'::text AS parent_key,''::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_jobs j WHERE j.datum_hash=d.key) AS has_children FROM console_observe.pipeline_datums d WHERE true;

-- Filter the known stage before resolving legacy-parent evidence.
CREATE OR REPLACE VIEW console_observe.pipeline_nodes AS
 SELECT * FROM console_observe.pipeline_base_nodes
 UNION ALL
 SELECT 'unlinked',s.stage,'','Unlinked / legacy work','unlinked','{}'::jsonb,jsonb_build_object('reason','Persisted work has no existing hierarchical parent'),'stage',s.stage,'',true
 FROM(VALUES('catalog'),('market'))s(stage) WHERE EXISTS(SELECT FROM console_observe.pipeline_job_links j WHERE j.stage=s.stage AND j.parent_kind='unlinked' AND j.parent_key=s.stage) OR EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.parent_kind='unlinked' AND w.parent_key=s.stage) OR(s.stage='catalog' AND EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE NOT EXISTS(SELECT FROM public.policy_shards sh WHERE sh.chain='cardano' AND sh.shard=p.shard)));

-- Candidate identities and validated links only; no payload or operational grants.
CREATE VIEW console_observe.pipeline_candidates AS
 SELECT 'job'::text AS kind,key,policy_id,window_id,address,NULL::text AS pipeline,datum_hash,''::text AS aux,state,parent_kind,parent_key,parent_aux FROM console_observe.pipeline_job_links
 UNION ALL
 SELECT 'window',key,policy_id,NULL::text,address,pipeline,NULL::text,'',CASE WHEN superseded THEN 'superseded' WHEN completed_at IS NOT NULL THEN 'complete' ELSE 'active' END,parent_kind,parent_key,parent_aux FROM console_observe.pipeline_windows;
-- Stream membership is established by the joined parent itself. Keeping its
-- identity columns constant avoids repeated parent CASE probes before paging.
CREATE VIEW console_observe.pipeline_stream_candidates AS
 SELECT 'job'::text AS kind,j.key,''::text AS aux,j.state,'stream'::text AS parent_kind,s.key AS parent_key,s.aux AS parent_aux
 FROM console_observe.pipeline_jobs j
 JOIN console_observe.pipeline_streams s ON s.key=j.address AND s.aux=j.stream||COALESCE(':'||j.policy_id,'')
 LEFT JOIN console_observe.pipeline_policies p ON p.key=j.policy_id
 WHERE j.work_kind='market-window'
 AND NOT EXISTS(SELECT FROM public.work_windows w WHERE w.id=j.window_id)
 AND (j.stage<>'catalog' OR p.key IS NULL)
 UNION ALL
 SELECT 'window',w.key,'',CASE WHEN w.superseded THEN 'superseded' WHEN w.completed_at IS NOT NULL THEN 'complete' ELSE 'active' END,'stream',s.key,s.aux
 FROM console_observe.pipeline_windows w
 JOIN console_observe.pipeline_streams s ON s.key=w.address AND s.aux=w.stream||COALESCE(':'||w.policy_id,'')
 WHERE w.pipeline='market';
-- The raw predicate is a fixed two-value allowlist matching the partial index;
-- all returned state and identity fields come from the existing safe projection.
CREATE VIEW console_observe.pipeline_history_candidates AS
 SELECT 'job'::text AS kind,j.key,''::text AS aux,j.state,
 CASE WHEN raw.payload->>'kind'='chain-discover' THEN CASE WHEN EXISTS(SELECT FROM public.chain_history_cursor WHERE chain='cardano') THEN 'history' ELSE 'stage' END
 ELSE CASE WHEN EXISTS(SELECT FROM public.chain_metadata_repair WHERE chain='cardano') THEN 'repair' ELSE 'stage' END END AS parent_kind,
 CASE WHEN raw.payload->>'kind'='chain-discover' THEN CASE WHEN EXISTS(SELECT FROM public.chain_history_cursor WHERE chain='cardano') THEN 'cardano' ELSE 'history' END
 ELSE CASE WHEN EXISTS(SELECT FROM public.chain_metadata_repair WHERE chain='cardano') THEN 'cardano' ELSE 'repair' END END AS parent_key,
 ''::text AS parent_aux,raw.payload->>'kind' AS work_kind
 FROM public.indexer_jobs raw JOIN console_observe.pipeline_jobs j ON j.key=raw.id::text
 WHERE raw.payload->>'kind' IN ('chain-discover','chain-metadata-repair')
 AND NOT EXISTS(SELECT FROM public.work_windows w WHERE w.id=j.window_id);
CREATE FUNCTION console_observe.reconcile_hierarchy_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 IF EXISTS(SELECT FROM pg_catalog.pg_roles WHERE rolname='aggro_console_web') THEN
  GRANT SELECT ON console_observe.pipeline_candidates,console_observe.pipeline_stream_candidates,console_observe.pipeline_history_candidates TO aggro_console_web;
 END IF;
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_hierarchy_grants() FROM PUBLIC;
CREATE OR REPLACE FUNCTION console_observe.reconcile_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 PERFORM console_observe.reconcile_pipeline_grants();
 PERFORM console_observe.reconcile_diagnostic_grants();
 PERFORM console_observe.reconcile_hierarchy_grants();
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_grants() FROM PUBLIC;
SELECT console_observe.reconcile_grants();
