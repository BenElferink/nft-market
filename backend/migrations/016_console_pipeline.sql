-- Read-only pipeline projections. Payloads, claim tokens, arbitrary errors and
-- metadata are deliberately excluded. Unknown/legacy links stay explicit.
CREATE VIEW console_observe.pipeline_jobs AS
 WITH safe AS (
 SELECT j.id::text AS key,j.queue,j.waiting_datum_hash,
 CASE WHEN j.payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN j.payload->>'kind' ELSE 'other' END AS work_kind,
 CASE WHEN j.payload->>'policy' ~ '^[0-9a-f]{56}$' THEN j.payload->>'policy' END AS policy_id,
 CASE WHEN j.payload->>'unit' ~ '^[0-9a-f]{56,120}$' THEN j.payload->>'unit' END AS unit,
 CASE WHEN j.payload->>'address' ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN j.payload->>'address' END AS address,
 CASE WHEN length(j.payload->>'window') BETWEEN 1 AND 512 THEN j.payload->>'window' END AS window_id,
 CASE WHEN j.payload->>'stream' IN ('created','spent') THEN j.payload->>'stream' END AS stream,
 CASE WHEN j.payload->>'epoch' ~ '^[0-9]{1,18}$' THEN (j.payload->>'epoch')::bigint END AS epoch,
 COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END) AS datum_hash,
 j.attempts,j.max_attempts,j.recovery_attempt,j.run_at,j.locked_until,j.created_at,j.finished_at,f.failed_at,f.parked_at,
 CASE WHEN j.finished_at IS NULL AND j.locked_until>now() THEN 'leased'
 WHEN j.finished_at IS NULL AND j.attempts>=j.max_attempts THEN 'exhausted'
 WHEN j.finished_at IS NULL AND j.run_at>now() THEN 'delayed'
 WHEN j.finished_at IS NULL THEN 'ready'
 WHEN f.job_id IS NOT NULL AND f.resolved_at IS NULL AND (f.parked_at IS NOT NULL OR j.recovery_attempt>=3) THEN 'parked'
 WHEN f.job_id IS NOT NULL AND f.resolved_at IS NULL THEN 'retryable'
 WHEN f.job_id IS NOT NULL THEN 'resolved' ELSE 'complete' END AS state
 FROM public.indexer_jobs j LEFT JOIN public.queue_failures f ON f.job_id=j.id
 WHERE j.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item')
 ) SELECT *,CASE WHEN work_kind='chain-discover' THEN 'history' WHEN work_kind='chain-metadata-repair' THEN 'repair' WHEN queue LIKE 'market-%' THEN 'market' ELSE 'catalog' END AS stage FROM safe;
CREATE VIEW console_observe.pipeline_policies AS
 SELECT c.policy_id AS key,CASE WHEN c.policy_id ~ '^[0-9a-f]{56}$' THEN (('x'||left(c.policy_id,2))::bit(8)::int % 4) END AS shard,
 CASE WHEN c.catalog_gap_parked THEN 'parked' WHEN c.assets_complete THEN 'complete' ELSE 'incomplete' END AS state,
 c.catalog_cursor_slot,c.catalog_epoch,c.catalog_retryable_errors,c.assets_complete,c.catalog_gap_parked,
 CASE WHEN length(c.catalog_window->>'id') BETWEEN 1 AND 512 THEN c.catalog_window->>'id' END AS window_id
 FROM public.collections c WHERE c.chain='cardano' AND c.policy_id ~ '^[0-9a-f]{56}$';
CREATE VIEW console_observe.pipeline_venues AS
 SELECT address AS key,
 CASE WHEN body->>'createdSlot' ~ '^[0-9]{1,18}$' THEN (body->>'createdSlot')::bigint END AS created_slot,
 CASE WHEN body->>'spentSlot' ~ '^[0-9]{1,18}$' THEN (body->>'spentSlot')::bigint END AS spent_slot,
 CASE WHEN body->>'targetSlot' ~ '^[0-9]{1,18}$' THEN (body->>'targetSlot')::bigint END AS target_slot,
 CASE WHEN body->>'leaseUntil' ~ '^[0-9]{1,18}$' THEN (body->>'leaseUntil')::bigint END AS lease_until,
 CASE WHEN length(body->>'createdWindow') BETWEEN 1 AND 512 THEN body->>'createdWindow' END AS created_window,
 CASE WHEN length(body->>'spentWindow') BETWEEN 1 AND 512 THEN body->>'spentWindow' END AS spent_window
 FROM public.discover_addresses WHERE chain='cardano' AND address ~ '^addr(_test)?1[0-9a-z]{20,200}$';
CREATE VIEW console_observe.pipeline_resync AS
 SELECT policy_id AS key,address AS aux,
 CASE WHEN body->>'epoch' ~ '^[0-9]{1,18}$' THEN (body->>'epoch')::bigint END AS epoch,
 CASE WHEN body->>'targetSlot' ~ '^[0-9]{1,18}$' THEN (body->>'targetSlot')::bigint END AS target_slot,
 CASE WHEN body->>'createdSlot' ~ '^[0-9]{1,18}$' THEN (body->>'createdSlot')::bigint END AS created_slot,
 CASE WHEN body->>'spentSlot' ~ '^[0-9]{1,18}$' THEN (body->>'spentSlot')::bigint END AS spent_slot,
 CASE WHEN length(body->>'createdWindow') BETWEEN 1 AND 512 THEN body->>'createdWindow' END AS created_window,
 CASE WHEN length(body->>'spentWindow') BETWEEN 1 AND 512 THEN body->>'spentWindow' END AS spent_window
 FROM public.market_resync_windows WHERE chain='cardano' AND policy_id ~ '^[0-9a-f]{56}$' AND address ~ '^addr(_test)?1[0-9a-z]{20,200}$';
CREATE VIEW console_observe.pipeline_streams AS
 SELECT v.key,s.stream AS aux,NULL::text AS policy_id,s.stream,
 CASE WHEN s.stream='created' THEN v.created_slot ELSE v.spent_slot END AS slot,v.target_slot,
 CASE WHEN s.stream='created' THEN v.created_window ELSE v.spent_window END AS window_id,
 'venue'::text AS parent_kind,v.key AS parent_key,''::text AS parent_aux
 FROM console_observe.pipeline_venues v CROSS JOIN(VALUES('created'),('spent'))s(stream)
 UNION ALL
 SELECT r.aux,s.stream||':'||r.key,r.key,s.stream,
 CASE WHEN s.stream='created' THEN r.created_slot ELSE r.spent_slot END,r.target_slot,
 CASE WHEN s.stream='created' THEN r.created_window ELSE r.spent_window END,
 'resync',r.key,r.aux
 FROM console_observe.pipeline_resync r CROSS JOIN(VALUES('created'),('spent'))s(stream);
CREATE VIEW console_observe.pipeline_windows AS
 WITH safe AS(
 SELECT w.id AS key,w.pipeline,w.entity_key,w.epoch,w.start_slot,w.end_slot,w.pending,w.completed_at,COALESCE(w.body->'superseded'='true'::jsonb,false) AS superseded,CASE WHEN w.body->>'supersededAt' ~ '^[0-9]{1,18}$' THEN (w.body->>'supersededAt')::bigint END AS superseded_at,
 CASE WHEN w.pipeline='chain' AND w.entity_key ~ '^[0-9a-f]{56}$' THEN w.entity_key WHEN w.body->>'policy' ~ '^[0-9a-f]{56}$' THEN w.body->>'policy' END AS policy_id,
 CASE WHEN w.pipeline='market' AND w.entity_key ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN w.entity_key END AS address,
 CASE WHEN w.body->>'stream' IN ('created','spent') THEN w.body->>'stream' END AS stream
 FROM public.work_windows w WHERE length(w.id) BETWEEN 1 AND 512
 ) SELECT *,
 CASE WHEN pipeline='chain' AND EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=safe.policy_id) THEN 'policy'
 WHEN pipeline='market' AND EXISTS(SELECT FROM console_observe.pipeline_streams s WHERE s.key=safe.address AND s.aux=safe.stream||COALESCE(':'||safe.policy_id,'')) THEN 'stream' ELSE 'unlinked' END AS parent_kind,
 CASE WHEN pipeline='chain' AND EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=safe.policy_id) THEN policy_id
 WHEN pipeline='market' AND EXISTS(SELECT FROM console_observe.pipeline_streams s WHERE s.key=safe.address AND s.aux=safe.stream||COALESCE(':'||safe.policy_id,'')) THEN address ELSE CASE WHEN pipeline='chain' THEN 'catalog' ELSE 'market' END END AS parent_key,
 CASE WHEN pipeline='market' AND EXISTS(SELECT FROM console_observe.pipeline_streams s WHERE s.key=safe.address AND s.aux=safe.stream||COALESCE(':'||safe.policy_id,'')) THEN stream||COALESCE(':'||policy_id,'') ELSE '' END AS parent_aux
 FROM safe;
CREATE VIEW console_observe.pipeline_datums AS
 SELECT d.hash AS key,CASE WHEN d.lease_until>now() THEN 'leased' WHEN d.failure_kind='outage' THEN 'outage' WHEN d.next_remote_at>now() THEN 'delayed' ELSE 'ready' END AS state,
 d.misses,CASE WHEN isfinite(d.next_remote_at) THEN d.next_remote_at END AS next_remote_at,d.lease_until,d.failure_kind,d.updated_at,true AS gate_present
 FROM public.datum_lookup_state d
 UNION ALL
 SELECT DISTINCT j.datum_hash,'unknown',NULL::integer,NULL::timestamptz,NULL::timestamptz,NULL::text,NULL::timestamptz,false
 FROM console_observe.pipeline_jobs j WHERE j.waiting_datum_hash IS NOT NULL AND j.finished_at IS NULL AND NOT EXISTS(SELECT FROM public.datum_lookup_state d WHERE d.hash=j.datum_hash);
CREATE VIEW console_observe.pipeline_job_links AS
 SELECT j.*,
 CASE WHEN EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=j.window_id) THEN 'window'
 WHEN j.work_kind='chain-metadata-repair' THEN CASE WHEN EXISTS(SELECT FROM public.chain_metadata_repair WHERE chain='cardano') THEN 'repair' ELSE 'stage' END
 WHEN j.work_kind='chain-discover' THEN CASE WHEN EXISTS(SELECT FROM public.chain_history_cursor WHERE chain='cardano') THEN 'history' ELSE 'stage' END
 WHEN EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=j.policy_id) AND j.stage='catalog' THEN 'policy'
 WHEN j.work_kind='market-window' AND EXISTS(SELECT FROM console_observe.pipeline_streams s WHERE s.key=j.address AND s.aux=j.stream||COALESCE(':'||j.policy_id,'')) THEN 'stream'
 ELSE 'unlinked' END AS parent_kind,
 CASE WHEN EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=j.window_id) THEN j.window_id
 WHEN j.work_kind='chain-metadata-repair' THEN CASE WHEN EXISTS(SELECT FROM public.chain_metadata_repair WHERE chain='cardano') THEN 'cardano' ELSE 'repair' END
 WHEN j.work_kind='chain-discover' THEN CASE WHEN EXISTS(SELECT FROM public.chain_history_cursor WHERE chain='cardano') THEN 'cardano' ELSE 'history' END
 WHEN EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=j.policy_id) AND j.stage='catalog' THEN j.policy_id
 WHEN j.work_kind='market-window' AND EXISTS(SELECT FROM console_observe.pipeline_streams s WHERE s.key=j.address AND s.aux=j.stream||COALESCE(':'||j.policy_id,'')) THEN j.address ELSE j.stage END AS parent_key,
 CASE WHEN EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=j.window_id) OR j.work_kind IN ('chain-metadata-repair','chain-discover') OR (j.stage='catalog' AND EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=j.policy_id)) THEN ''
 WHEN j.work_kind='market-window' AND EXISTS(SELECT FROM console_observe.pipeline_streams s WHERE s.key=j.address AND s.aux=j.stream||COALESCE(':'||j.policy_id,'')) THEN j.stream||COALESCE(':'||j.policy_id,'') ELSE '' END AS parent_aux
 FROM console_observe.pipeline_jobs j;
CREATE VIEW console_observe.pipeline_base_nodes AS
SELECT 'history'::text AS kind,h.chain::text AS key,''::text AS aux,'Accepted ledger history'::text AS label,'observed'::text AS state,jsonb_build_object('acceptedSlot',h.slot,'coveredSlot',h.covered_slot,'height',h.height) AS metrics,jsonb_build_object('chain',h.chain,'updatedAt',h.updated_at,'startedAt',h.started_at) AS details,'stage'::text AS parent_kind,'history'::text AS parent_key,''::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_job_links j WHERE j.parent_kind='history' AND j.parent_key=h.chain) AS has_children FROM public.chain_history_cursor h WHERE h.chain='cardano'
UNION ALL
SELECT 'repair'::text AS kind,r.chain::text AS key,''::text AS aux,'Independent metadata repair'::text AS label,r.state::text AS state,jsonb_build_object('slot',r.slot,'targetSlot',r.target_slot,'height',r.height,'targetHeight',r.target_height) AS metrics,jsonb_build_object('chain',r.chain,'updatedAt',r.updated_at,'startedAt',r.started_at,'completedAt',r.completed_at) AS details,'stage'::text AS parent_kind,'repair'::text AS parent_key,''::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_job_links j WHERE j.parent_kind='repair' AND j.parent_key=r.chain) AS has_children FROM public.chain_metadata_repair r WHERE r.chain='cardano'
UNION ALL
SELECT 'shard'::text AS kind,s.shard::text AS key,''::text AS aux,'Catalog shard '||s.shard::text AS label,CASE WHEN s.current_policy IS NOT NULL AND s.lease_until>extract(epoch FROM now())*1000 THEN 'leased' WHEN s.idle_until>extract(epoch FROM now())*1000 THEN 'delayed' WHEN s.current_policy IS NOT NULL THEN 'ready' ELSE 'idle' END::text AS state,jsonb_build_object('shard',s.shard,'leaseUntil',s.lease_until,'idleUntil',s.idle_until) AS metrics,jsonb_build_object('currentPolicy',s.current_policy,'afterPolicy',s.after_policy,'policyExists',EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=s.current_policy)) AS details,'stage'::text AS parent_kind,'catalog'::text AS parent_key,''::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.shard=s.shard) AS has_children FROM public.policy_shards s WHERE s.chain='cardano'
UNION ALL
SELECT 'policy'::text AS kind,p.key::text AS key,''::text AS aux,p.key::text AS label,p.state::text AS state,jsonb_build_object('cursorSlot',p.catalog_cursor_slot,'epoch',p.catalog_epoch,'retryableErrors',p.catalog_retryable_errors) AS metrics,jsonb_build_object('policyId',p.key,'assetsComplete',p.assets_complete,'gapParked',p.catalog_gap_parked,'shard',p.shard,'windowId',p.window_id,'windowExists',EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=p.window_id)) AS details,CASE WHEN EXISTS(SELECT FROM public.policy_shards s WHERE s.chain='cardano' AND s.shard=p.shard) THEN 'shard' ELSE 'unlinked' END::text AS parent_kind,CASE WHEN EXISTS(SELECT FROM public.policy_shards s WHERE s.chain='cardano' AND s.shard=p.shard) THEN p.shard::text ELSE 'catalog' END::text AS parent_key,''::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.parent_kind='policy' AND w.parent_key=p.key) OR EXISTS(SELECT FROM console_observe.pipeline_job_links j WHERE j.parent_kind='policy' AND j.parent_key=p.key) AS has_children FROM console_observe.pipeline_policies p WHERE true
UNION ALL
SELECT 'venue'::text AS kind,v.key::text AS key,''::text AS aux,v.key::text AS label,CASE WHEN v.lease_until>extract(epoch FROM now())*1000 THEN 'leased' ELSE 'idle' END::text AS state,jsonb_build_object('createdSlot',v.created_slot,'spentSlot',v.spent_slot,'targetSlot',v.target_slot,'leaseUntil',v.lease_until) AS metrics,jsonb_build_object('address',v.key) AS details,'stage'::text AS parent_kind,'market'::text AS parent_key,''::text AS parent_aux,true AS has_children FROM console_observe.pipeline_venues v WHERE true
UNION ALL
SELECT 'resync'::text AS kind,r.key::text AS key,r.aux::text AS aux,'Policy resync '||r.key::text AS label,CASE WHEN r.target_slot IS NULL OR r.created_slot IS NULL OR r.spent_slot IS NULL THEN 'unknown' WHEN r.created_slot>=r.target_slot AND r.spent_slot>=r.target_slot THEN 'complete' ELSE 'incomplete' END::text AS state,jsonb_build_object('epoch',r.epoch,'targetSlot',r.target_slot,'createdSlot',r.created_slot,'spentSlot',r.spent_slot) AS metrics,jsonb_build_object('policyId',r.key,'address',r.aux,'policyExists',EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=r.key),'venueExists',EXISTS(SELECT FROM console_observe.pipeline_venues v WHERE v.key=r.aux)) AS details,'stage'::text AS parent_kind,'resync'::text AS parent_key,''::text AS parent_aux,true AS has_children FROM console_observe.pipeline_resync r WHERE true
UNION ALL
SELECT 'stream'::text AS kind,s.key::text AS key,s.aux::text AS aux,s.stream||' outputs'::text AS label,CASE WHEN s.window_id IS NOT NULL THEN 'active' WHEN s.target_slot IS NOT NULL AND s.slot>=s.target_slot THEN 'complete' ELSE 'idle' END::text AS state,jsonb_build_object('slot',s.slot,'targetSlot',s.target_slot) AS metrics,jsonb_build_object('address',s.key,'stream',s.stream,'policyId',s.policy_id,'windowId',s.window_id,'windowExists',EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=s.window_id)) AS details,s.parent_kind::text AS parent_kind,s.parent_key::text AS parent_key,s.parent_aux::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.parent_kind='stream' AND w.parent_key=s.key AND w.parent_aux=s.aux) OR EXISTS(SELECT FROM console_observe.pipeline_job_links j WHERE j.parent_kind='stream' AND j.parent_key=s.key AND j.parent_aux=s.aux) AS has_children FROM console_observe.pipeline_streams s WHERE true
UNION ALL
SELECT 'window'::text AS kind,w.key::text AS key,''::text AS aux,w.key::text AS label,CASE WHEN w.superseded THEN 'superseded' WHEN w.completed_at IS NOT NULL THEN 'complete' ELSE 'active' END::text AS state,jsonb_build_object('epoch',w.epoch,'startSlot',w.start_slot,'endSlot',w.end_slot,'pending',w.pending) AS metrics,jsonb_build_object('pipeline',w.pipeline,'entityKey',w.entity_key,'policyId',w.policy_id,'address',w.address,'stream',w.stream,'completedAt',w.completed_at,'superseded',w.superseded,'supersededAt',w.superseded_at,'currentGeneration',CASE WHEN w.pipeline='chain' THEN (SELECT COALESCE(c.catalog_epoch,0)=w.epoch FROM public.collections c WHERE c.chain='cardano' AND c.policy_id=w.policy_id) WHEN w.policy_id IS NOT NULL THEN (SELECT r.epoch=w.epoch FROM console_observe.pipeline_resync r WHERE r.key=w.policy_id AND r.aux=w.address) END,'policyExists',EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=w.policy_id),'venueExists',EXISTS(SELECT FROM console_observe.pipeline_venues v WHERE v.key=w.address)) AS details,w.parent_kind::text AS parent_kind,w.parent_key::text AS parent_key,w.parent_aux::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_jobs j WHERE j.window_id=w.key) AS has_children FROM console_observe.pipeline_windows w WHERE true
UNION ALL
SELECT 'job'::text AS kind,j.key::text AS key,''::text AS aux,j.work_kind||' / '||j.key::text AS label,j.state::text AS state,jsonb_build_object('attempts',j.attempts,'maxAttempts',j.max_attempts,'recoveryAttempt',j.recovery_attempt,'epoch',j.epoch) AS metrics,jsonb_build_object('queue',j.queue,'workKind',j.work_kind,'policyId',j.policy_id,'unit',j.unit,'address',j.address,'stream',j.stream,'windowId',j.window_id,'datumHash',j.datum_hash,'waitingDatum',j.waiting_datum_hash IS NOT NULL AND j.state IN ('ready','leased','delayed'),'datumExists',EXISTS(SELECT FROM console_observe.pipeline_datums d WHERE d.key=j.datum_hash),'runAt',j.run_at,'leaseUntil',j.locked_until,'createdAt',j.created_at,'finishedAt',j.finished_at,'failedAt',j.failed_at,'parkedAt',j.parked_at,'windowSuperseded',(SELECT w.superseded FROM console_observe.pipeline_windows w WHERE w.key=j.window_id),'linkage',CASE WHEN j.parent_kind='window' THEN 'window' WHEN j.window_id IS NOT NULL THEN 'missingWindow' WHEN j.work_kind IN ('sync-asset','scan-output','spend-tx') THEN 'legacyUnlinked' ELSE 'direct' END,'policyExists',EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=j.policy_id),'venueExists',EXISTS(SELECT FROM console_observe.pipeline_venues v WHERE v.key=j.address),'windowExists',EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=j.window_id)) AS details,j.parent_kind::text AS parent_kind,j.parent_key::text AS parent_key,j.parent_aux::text AS parent_aux,false AS has_children FROM console_observe.pipeline_job_links j WHERE true
UNION ALL
SELECT 'datum'::text AS kind,d.key::text AS key,''::text AS aux,d.key::text AS label,d.state::text AS state,jsonb_build_object('misses',d.misses) AS metrics,jsonb_build_object('datumHash',d.key,'gatePresent',d.gate_present,'nextRemoteAt',d.next_remote_at,'leaseUntil',d.lease_until,'failureKind',d.failure_kind,'updatedAt',d.updated_at) AS details,'stage'::text AS parent_kind,'datum'::text AS parent_key,''::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_jobs j WHERE j.datum_hash=d.key) AS has_children FROM console_observe.pipeline_datums d WHERE true;
CREATE VIEW console_observe.pipeline_nodes AS
 SELECT * FROM console_observe.pipeline_base_nodes
 UNION ALL
 SELECT 'unlinked',s.stage,'','Unlinked / legacy work','unlinked','{}'::jsonb,jsonb_build_object('reason','Persisted work has no existing hierarchical parent'),'stage',s.stage,'',true
 FROM(VALUES('catalog'),('market'))s(stage) WHERE EXISTS(SELECT FROM console_observe.pipeline_job_links j WHERE j.parent_kind='unlinked' AND j.parent_key=s.stage) OR EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.parent_kind='unlinked' AND w.parent_key=s.stage) OR(s.stage='catalog' AND EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE NOT EXISTS(SELECT FROM public.policy_shards sh WHERE sh.chain='cardano' AND sh.shard=p.shard)));
CREATE VIEW console_observe.pipeline_stage_summary AS
 SELECT j.stage,jsonb_build_object('ready',count(*) FILTER(WHERE j.state='ready'),'leased',count(*) FILTER(WHERE j.state='leased'),'delayed',count(*) FILTER(WHERE j.state='delayed'),'exhausted',count(*) FILTER(WHERE j.state='exhausted'),'retryable',count(*) FILTER(WHERE j.state='retryable'),'queueParked',count(*) FILTER(WHERE j.state='parked')) AS metrics FROM console_observe.pipeline_jobs j WHERE stage IN ('history','repair') GROUP BY stage
 UNION ALL SELECT 'catalog' AS stage,jsonb_build_object('policies',(SELECT count(*) FROM console_observe.pipeline_policies),'complete',(SELECT count(*) FROM console_observe.pipeline_policies WHERE state='complete'),'incomplete',(SELECT count(*) FROM console_observe.pipeline_policies WHERE state<>'complete'),'parked',(SELECT count(*) FROM console_observe.pipeline_policies WHERE state='parked')) AS metrics
 UNION ALL SELECT 'market',jsonb_build_object('venues',(SELECT count(*) FROM console_observe.pipeline_venues))
 UNION ALL SELECT 'datum',jsonb_build_object('gates',(SELECT count(*) FROM public.datum_lookup_state),'waitingJobs',(SELECT count(*) FROM console_observe.pipeline_jobs WHERE waiting_datum_hash IS NOT NULL AND state IN ('ready','leased','delayed')),'leased',(SELECT count(*) FROM console_observe.pipeline_datums WHERE state='leased'),'delayed',(SELECT count(*) FROM console_observe.pipeline_datums WHERE state='delayed'),'outage',(SELECT count(*) FROM console_observe.pipeline_datums WHERE state='outage'))
 UNION ALL SELECT 'resync',jsonb_build_object('targets',(SELECT count(*) FROM console_observe.pipeline_resync),'complete',(SELECT count(*) FROM console_observe.pipeline_resync WHERE target_slot IS NOT NULL AND created_slot>=target_slot AND spent_slot>=target_slot),'incomplete',(SELECT count(*) FROM console_observe.pipeline_resync WHERE target_slot IS NULL OR created_slot IS NULL OR spent_slot IS NULL OR created_slot<target_slot OR spent_slot<target_slot));
ALTER FUNCTION console_observe.reconcile_grants() RENAME TO reconcile_observation_grants;
CREATE FUNCTION console_observe.reconcile_pipeline_grants() RETURNS void LANGUAGE plpgsql SECURITY INVOKER AS $$ BEGIN
 PERFORM console_observe.reconcile_observation_grants();
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_console_web') THEN
  GRANT SELECT ON console_observe.pipeline_nodes,console_observe.pipeline_stage_summary TO aggro_console_web;
 END IF;
END $$;
CREATE FUNCTION console_observe.reconcile_grants() RETURNS void LANGUAGE plpgsql SECURITY INVOKER AS $$ BEGIN
 PERFORM console_observe.reconcile_pipeline_grants();
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_pipeline_grants(),console_observe.reconcile_grants() FROM PUBLIC;
SELECT console_observe.reconcile_grants();
