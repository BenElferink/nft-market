-- Accepted absence remains an unresolved data gap, not recovered work. These
-- owner-rights allowlisted views avoid granting console roles business-table
-- privileges or access to arbitrary evidence strings. Summary probes use the
-- reviewed cohort and indexed cache/queue identities, never full ledger history.
CREATE VIEW console_observe.pipeline_accepted_datums AS
 SELECT a.outref,a.datum_hash,a.cohort,a.accepted_at,a.revealed_at,
 NOT EXISTS(SELECT FROM public.chain_history_datums d WHERE d.hash=a.datum_hash) AS pending
 FROM public.accepted_unavailable_datums a;


CREATE OR REPLACE VIEW console_observe.queue_summary AS
 WITH jobs AS (SELECT j.queue,j.waiting_datum_hash,j.run_at, CASE
 WHEN EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=COALESCE(j.waiting_datum_outref,CASE WHEN j.queue='market-indexer-item' AND j.idempotency_key LIKE 'market-datum:%' THEN substring(j.idempotency_key FROM 14) END) AND a.datum_hash=COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END) AND a.pending) THEN 'dormant'
 WHEN locked_until>now() THEN 'leased'
 WHEN attempts>=max_attempts THEN 'exhausted'
 WHEN run_at>now() THEN 'delayed'
 ELSE 'ready' END AS state FROM public.indexer_jobs j WHERE finished_at IS NULL),
 counts AS (SELECT queue,count(*) AS unfinished,
 count(*) FILTER(WHERE state='dormant') AS dormant,
 count(*) FILTER(WHERE state='ready') AS ready,
 count(*) FILTER(WHERE state='leased') AS leased,
 count(*) FILTER(WHERE state='delayed') AS delayed,
 count(*) FILTER(WHERE state='exhausted') AS exhausted,
 count(*) FILTER(WHERE waiting_datum_hash IS NOT NULL AND state IN ('ready','delayed','leased')) AS "waitingDatum",
 min(run_at) FILTER(WHERE state='ready') AS "oldestReadyAt",
 extract(epoch FROM now()-min(run_at) FILTER(WHERE state='ready')) AS "oldestReadyAgeSeconds"
 FROM jobs GROUP BY queue),
 failures AS(SELECT f.queue,count(*) FILTER(WHERE j.finished_at IS NOT NULL AND EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=COALESCE(j.waiting_datum_outref,CASE WHEN j.queue='market-indexer-item' AND j.idempotency_key LIKE 'market-datum:%' THEN substring(j.idempotency_key FROM 14) END) AND a.datum_hash=COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END) AND a.pending)) AS dormant_failures,count(*) FILTER(WHERE NOT EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=COALESCE(j.waiting_datum_outref,CASE WHEN j.queue='market-indexer-item' AND j.idempotency_key LIKE 'market-datum:%' THEN substring(j.idempotency_key FROM 14) END) AND a.datum_hash=COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END) AND a.pending) AND f.parked_at IS NULL AND j.recovery_attempt<3) AS "retryableFailures",count(*) FILTER(WHERE NOT EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=COALESCE(j.waiting_datum_outref,CASE WHEN j.queue='market-indexer-item' AND j.idempotency_key LIKE 'market-datum:%' THEN substring(j.idempotency_key FROM 14) END) AND a.datum_hash=COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END) AND a.pending) AND (f.parked_at IS NOT NULL OR j.recovery_attempt>=3)) AS "parkedFailures" FROM public.queue_failures f JOIN public.indexer_jobs j ON j.id=f.job_id WHERE f.resolved_at IS NULL GROUP BY f.queue)
 SELECT COALESCE(c.queue,f.queue) AS queue,COALESCE(unfinished,0) AS unfinished,
 COALESCE(ready,0) AS ready,COALESCE(leased,0) AS leased,COALESCE(delayed,0) AS delayed,COALESCE(exhausted,0) AS exhausted,
 COALESCE("waitingDatum",0) AS "waitingDatum","oldestReadyAt","oldestReadyAgeSeconds",
 COALESCE("retryableFailures",0) AS "retryableFailures",COALESCE("parkedFailures",0) AS "parkedFailures"
  ,COALESCE(dormant,0)+COALESCE(dormant_failures,0) AS dormant
 FROM counts c FULL JOIN failures f USING(queue);

CREATE OR REPLACE VIEW console_observe.failures AS
 WITH queue_identities AS (
  SELECT f.job_id,f.queue,f.failed_at,f.parked_at,j.attempts,j.recovery_attempt,EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=COALESCE(j.waiting_datum_outref,CASE WHEN j.queue='market-indexer-item' AND j.idempotency_key LIKE 'market-datum:%' THEN substring(j.idempotency_key FROM 14) END) AND a.datum_hash=COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END) AND a.pending) AS dormant,
   CASE WHEN f.payload->>'policy' ~ '^[0-9a-f]{56}$' THEN f.payload->>'policy' END AS policy_id,
   CASE WHEN f.payload->>'unit' ~ '^[0-9a-f]{56,120}$' THEN f.payload->>'unit' END AS unit,
   CASE WHEN f.payload->>'address' ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN f.payload->>'address' END AS venue_address
  FROM public.queue_failures f JOIN public.indexer_jobs j ON j.id=f.job_id
  WHERE f.resolved_at IS NULL
 )
 SELECT 'sync:'||id AS key,'sync'::text AS source,chain,pipeline,NULL::text AS queue,
 entity_type,entity_key,retryable AND NOT (chain='cardano' AND pipeline='market' AND entity_type='market_datum' AND EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=entity_key AND a.datum_hash=body->>'datumHash' AND a.pending)) AS retryable,false AS parked,attempts,first_failed_at,last_failed_at,
 resolved_at,policy_id,policy_shard,venue_address,NULL::bigint AS parked_at,
 CASE WHEN (chain='cardano' AND pipeline='market' AND entity_type='market_datum' AND EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=entity_key AND a.datum_hash=body->>'datumHash' AND a.pending)) THEN 'datum_accepted_unavailable' WHEN reason IN ('unsupported_market_output','datum_missing','datum_unavailable','provider_unavailable','history_unavailable') THEN reason ELSE 'indexing_failure' END AS reason
 FROM public.index_sync_failures WHERE resolved_at IS NULL
 UNION ALL
 SELECT 'queue:'||job_id::text AS key,'queue'::text AS source,
 CASE WHEN queue LIKE 'chain-indexer%' OR queue LIKE 'market-indexer%' THEN 'cardano' END AS chain,
 CASE WHEN queue LIKE 'chain-indexer%' THEN 'chain' WHEN queue LIKE 'market-indexer%' THEN 'market' ELSE 'queue' END AS pipeline,
 queue,CASE WHEN unit IS NOT NULL THEN 'asset' WHEN policy_id IS NOT NULL THEN 'policy' WHEN venue_address IS NOT NULL THEN 'venue' ELSE 'job' END AS entity_type,
 COALESCE(unit,policy_id,venue_address,job_id::text) AS entity_key,
 NOT dormant AND parked_at IS NULL AND recovery_attempt<3 AS retryable,NOT dormant AND (parked_at IS NOT NULL OR recovery_attempt>=3) AS parked,
 attempts,floor(extract(epoch FROM failed_at)*1000)::bigint AS first_failed_at,
 floor(extract(epoch FROM failed_at)*1000)::bigint AS last_failed_at,NULL::bigint AS resolved_at,
 policy_id,NULL::smallint AS policy_shard,venue_address,
 floor(extract(epoch FROM parked_at)*1000)::bigint AS parked_at,
 CASE WHEN dormant THEN 'datum_accepted_unavailable' WHEN parked_at IS NOT NULL OR recovery_attempt>=3 THEN 'queue_parked' ELSE 'queue_retryable' END AS reason
 FROM queue_identities;

CREATE OR REPLACE VIEW console_observe.failure_summary AS
 SELECT pipeline,count(*) AS unresolved,count(*) FILTER(WHERE retryable) AS retryable,
 count(*) FILTER(WHERE parked) AS parked,count(*) FILTER(WHERE NOT retryable AND NOT parked AND reason<>'datum_accepted_unavailable') AS permanent,
 count(*) FILTER(WHERE source='sync') AS "syncFailures",count(*) FILTER(WHERE source='queue') AS "queueFailures"
 ,count(*) FILTER(WHERE reason='datum_accepted_unavailable') AS dormant
 FROM console_observe.failures GROUP BY pipeline;

CREATE OR REPLACE VIEW console_observe.pipeline_jobs AS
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
 CASE WHEN (j.finished_at IS NULL OR (f.job_id IS NOT NULL AND f.resolved_at IS NULL)) AND EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=COALESCE(j.waiting_datum_outref,CASE WHEN j.queue='market-indexer-item' AND j.idempotency_key LIKE 'market-datum:%' THEN substring(j.idempotency_key FROM 14) END) AND a.datum_hash=COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END) AND a.pending) THEN 'dormant'
 WHEN j.finished_at IS NULL AND j.locked_until>now() THEN 'leased'
 WHEN j.finished_at IS NULL AND j.attempts>=j.max_attempts THEN 'exhausted'
 WHEN j.finished_at IS NULL AND j.run_at>now() THEN 'delayed'
 WHEN j.finished_at IS NULL THEN 'ready'
 WHEN f.job_id IS NOT NULL AND f.resolved_at IS NULL AND (f.parked_at IS NOT NULL OR j.recovery_attempt>=3) THEN 'parked'
 WHEN f.job_id IS NOT NULL AND f.resolved_at IS NULL THEN 'retryable'
 WHEN f.job_id IS NOT NULL THEN 'resolved' ELSE 'complete' END AS state
 FROM public.indexer_jobs j LEFT JOIN public.queue_failures f ON f.job_id=j.id
 WHERE j.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item')
 ) SELECT *,CASE WHEN work_kind='chain-discover' THEN 'history' WHEN work_kind='chain-metadata-repair' THEN 'repair' WHEN queue LIKE 'market-%' THEN 'market' ELSE 'catalog' END AS stage FROM safe;

CREATE VIEW console_observe.pipeline_dormant_hashes AS
 SELECT DISTINCT a.datum_hash FROM console_observe.pipeline_accepted_datums a
 WHERE a.pending AND NOT EXISTS(
 SELECT FROM public.indexer_jobs j LEFT JOIN public.queue_failures f ON f.job_id=j.id
 WHERE j.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item')
 AND COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END)=a.datum_hash
 AND (j.finished_at IS NULL OR (f.job_id IS NOT NULL AND f.resolved_at IS NULL))
 AND NOT EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=COALESCE(j.waiting_datum_outref,CASE WHEN j.queue='market-indexer-item' AND j.idempotency_key LIKE 'market-datum:%' THEN substring(j.idempotency_key FROM 14) END) AND a.datum_hash=COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END) AND a.pending))
 AND NOT EXISTS(SELECT FROM public.index_sync_failures s
 WHERE s.chain='cardano' AND s.pipeline='market' AND s.entity_type='market_datum' AND s.resolved_at IS NULL AND s.retryable AND s.body->>'datumHash'=a.datum_hash
 AND NOT EXISTS(SELECT FROM console_observe.pipeline_accepted_datums exact
 WHERE exact.outref=s.entity_key AND exact.datum_hash=a.datum_hash AND exact.pending));


CREATE OR REPLACE VIEW console_observe.pipeline_datums AS
 SELECT d.hash AS key,CASE WHEN EXISTS(SELECT FROM console_observe.pipeline_dormant_hashes a WHERE a.datum_hash=d.hash) THEN 'dormant' WHEN d.lease_until>now() THEN 'leased' WHEN d.failure_kind='outage' THEN 'outage' WHEN d.next_remote_at>now() THEN 'delayed' ELSE 'ready' END AS state,
 d.misses,CASE WHEN isfinite(d.next_remote_at) THEN d.next_remote_at END AS next_remote_at,d.lease_until,d.failure_kind,d.updated_at,true AS gate_present
 FROM public.datum_lookup_state d
 UNION ALL
 SELECT DISTINCT j.datum_hash,CASE WHEN EXISTS(SELECT FROM console_observe.pipeline_dormant_hashes a WHERE a.datum_hash=j.datum_hash) THEN 'dormant' ELSE 'unknown' END,NULL::integer,NULL::timestamptz,NULL::timestamptz,NULL::text,NULL::timestamptz,false
 FROM console_observe.pipeline_jobs j WHERE j.waiting_datum_hash IS NOT NULL AND j.finished_at IS NULL AND NOT EXISTS(SELECT FROM public.datum_lookup_state d WHERE d.hash=j.datum_hash)
 UNION ALL
 SELECT DISTINCT a.datum_hash,'dormant',NULL::integer,NULL::timestamptz,NULL::timestamptz,NULL::text,NULL::timestamptz,false
 FROM console_observe.pipeline_dormant_hashes a
 WHERE NOT EXISTS(SELECT FROM public.datum_lookup_state d WHERE d.hash=a.datum_hash)
 AND NOT EXISTS(SELECT FROM console_observe.pipeline_jobs j WHERE j.waiting_datum_hash=a.datum_hash AND j.finished_at IS NULL);

CREATE OR REPLACE VIEW console_observe.pipeline_unlinked_jobs(kind,key,aux,state,parent_kind,parent_key,parent_aux,stage,unfinished) AS
SELECT 'job'::text AS kind,j.id::text AS key,''::text AS aux,CASE WHEN (j.finished_at IS NULL OR (f.job_id IS NOT NULL AND f.resolved_at IS NULL)) AND EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=COALESCE(j.waiting_datum_outref,CASE WHEN j.queue='market-indexer-item' AND j.idempotency_key LIKE 'market-datum:%' THEN substring(j.idempotency_key FROM 14) END) AND a.datum_hash=COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END) AND a.pending) THEN 'dormant'
 WHEN j.finished_at IS NULL AND j.locked_until>now() THEN 'leased'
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

CREATE OR REPLACE VIEW console_observe.pipeline_unlinked_failures(kind,key,aux,state,parent_kind,parent_key,parent_aux,stage,unfinished) AS
SELECT 'job'::text AS kind,f.job_id::text AS key,''::text AS aux,CASE WHEN (j.finished_at IS NULL OR (f.job_id IS NOT NULL AND f.resolved_at IS NULL)) AND EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=COALESCE(j.waiting_datum_outref,CASE WHEN j.queue='market-indexer-item' AND j.idempotency_key LIKE 'market-datum:%' THEN substring(j.idempotency_key FROM 14) END) AND a.datum_hash=COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END) AND a.pending) THEN 'dormant'
 WHEN j.finished_at IS NULL AND j.locked_until>now() THEN 'leased'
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
SELECT 'job'::text AS kind,j.key::text AS key,''::text AS aux,j.work_kind||' / '||j.key::text AS label,j.state::text AS state,jsonb_build_object('attempts',j.attempts,'maxAttempts',j.max_attempts,'recoveryAttempt',j.recovery_attempt,'epoch',j.epoch) AS metrics,jsonb_build_object('queue',j.queue,'workKind',j.work_kind,'policyId',j.policy_id,'unit',j.unit,'address',j.address,'stream',j.stream,'windowId',j.window_id,'datumHash',j.datum_hash,'acceptedUnavailable',j.state='dormant','waitingDatum',j.waiting_datum_hash IS NOT NULL AND j.state IN ('ready','leased','delayed'),'datumExists',(EXISTS(SELECT FROM public.datum_lookup_state d WHERE d.hash=j.datum_hash) OR EXISTS(SELECT FROM public.indexer_jobs waiting WHERE waiting.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item') AND waiting.finished_at IS NULL AND waiting.waiting_datum_hash IS NOT NULL AND waiting.waiting_datum_hash=j.datum_hash)),'runAt',j.run_at,'leaseUntil',j.locked_until,'createdAt',j.created_at,'finishedAt',j.finished_at,'failedAt',j.failed_at,'parkedAt',j.parked_at,'windowSuperseded',(SELECT w.superseded FROM console_observe.pipeline_windows w WHERE w.key=j.window_id),'linkage',CASE WHEN j.parent_kind='window' THEN 'window' WHEN j.window_id IS NOT NULL THEN 'missingWindow' WHEN j.work_kind IN ('sync-asset','scan-output','spend-tx') THEN 'legacyUnlinked' ELSE 'direct' END,'policyExists',EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=j.policy_id),'venueExists',EXISTS(SELECT FROM console_observe.pipeline_venues v WHERE v.key=j.address),'windowExists',EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=j.window_id)) AS details,j.parent_kind::text AS parent_kind,j.parent_key::text AS parent_key,j.parent_aux::text AS parent_aux,false AS has_children FROM console_observe.pipeline_job_links j WHERE true
UNION ALL
SELECT 'datum'::text AS kind,d.key::text AS key,''::text AS aux,d.key::text AS label,d.state::text AS state,jsonb_build_object('misses',d.misses,'acceptedUnavailable',(SELECT count(*) FROM console_observe.pipeline_accepted_datums a WHERE a.datum_hash=d.key AND a.pending)) AS metrics,jsonb_build_object('datumHash',d.key,'acceptedUnavailable',d.state='dormant','gatePresent',d.gate_present,'nextRemoteAt',d.next_remote_at,'leaseUntil',d.lease_until,'failureKind',d.failure_kind,'updatedAt',d.updated_at) AS details,'stage'::text AS parent_kind,'datum'::text AS parent_key,''::text AS parent_aux,EXISTS(SELECT FROM console_observe.pipeline_jobs j WHERE j.datum_hash=d.key) AS has_children FROM console_observe.pipeline_datums d WHERE true;

CREATE OR REPLACE VIEW console_observe.pipeline_stage_summary AS
WITH history_jobs AS (
 SELECT CASE WHEN j.payload->>'kind'='chain-discover' THEN 'history' ELSE 'repair' END AS stage,
 CASE WHEN (j.finished_at IS NULL OR (f.job_id IS NOT NULL AND f.resolved_at IS NULL)) AND EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=COALESCE(j.waiting_datum_outref,CASE WHEN j.queue='market-indexer-item' AND j.idempotency_key LIKE 'market-datum:%' THEN substring(j.idempotency_key FROM 14) END) AND a.datum_hash=COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END) AND a.pending) THEN 'dormant'
 WHEN j.finished_at IS NULL AND j.locked_until>now() THEN 'leased'
 WHEN j.finished_at IS NULL AND j.attempts>=j.max_attempts THEN 'exhausted'
 WHEN j.finished_at IS NULL AND j.run_at>now() THEN 'delayed'
 WHEN j.finished_at IS NULL THEN 'ready'
 WHEN f.job_id IS NOT NULL AND f.resolved_at IS NULL AND (f.parked_at IS NOT NULL OR j.recovery_attempt>=3) THEN 'parked'
 WHEN f.job_id IS NOT NULL AND f.resolved_at IS NULL THEN 'retryable'
 WHEN f.job_id IS NOT NULL THEN 'resolved' ELSE 'complete' END AS state
 FROM public.indexer_jobs j LEFT JOIN public.queue_failures f ON f.job_id=j.id
 WHERE j.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item')
 AND j.payload->>'kind' IN ('chain-discover','chain-metadata-repair')
), datum_states AS (
 SELECT d.state FROM console_observe.pipeline_datums d WHERE d.gate_present
)
SELECT j.stage,jsonb_build_object('ready',count(*) FILTER(WHERE j.state='ready'),'leased',count(*) FILTER(WHERE j.state='leased'),'delayed',count(*) FILTER(WHERE j.state='delayed'),'exhausted',count(*) FILTER(WHERE j.state='exhausted'),'retryable',count(*) FILTER(WHERE j.state='retryable'),'queueParked',count(*) FILTER(WHERE j.state='parked'),'dormant',count(*) FILTER(WHERE j.state='dormant')) AS metrics
 FROM history_jobs j GROUP BY j.stage
UNION ALL
SELECT 'catalog',jsonb_build_object('policies',count(*),'complete',count(*) FILTER(WHERE state='complete'),'incomplete',count(*) FILTER(WHERE state<>'complete'),'parked',count(*) FILTER(WHERE state='parked'))
 FROM console_observe.pipeline_policies
UNION ALL
SELECT 'market',jsonb_build_object('venues',count(*)) FROM console_observe.pipeline_venues
UNION ALL
SELECT 'datum',jsonb_build_object('gates',count(*),'waitingJobs',(
 SELECT count(*) FROM public.indexer_jobs j
 WHERE j.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item')
 AND j.finished_at IS NULL AND j.waiting_datum_hash IS NOT NULL AND NOT EXISTS(SELECT FROM console_observe.pipeline_accepted_datums a WHERE a.outref=COALESCE(j.waiting_datum_outref,CASE WHEN j.queue='market-indexer-item' AND j.idempotency_key LIKE 'market-datum:%' THEN substring(j.idempotency_key FROM 14) END) AND a.datum_hash=COALESCE(j.waiting_datum_hash,CASE WHEN j.payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN j.payload->'match'->>'datum_hash' END) AND a.pending)
 -- A live lease takes precedence over exhausted attempts in the queue state.
 AND (j.locked_until>now() OR j.attempts<j.max_attempts)
),'acceptedUnavailable',(SELECT count(*) FROM console_observe.pipeline_accepted_datums WHERE pending),'dormantJobs',(SELECT COALESCE(sum(dormant),0) FROM console_observe.queue_summary WHERE queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item')),'leased',count(*) FILTER(WHERE state='leased'),'delayed',count(*) FILTER(WHERE state='delayed'),'outage',count(*) FILTER(WHERE state='outage'))
 FROM datum_states
UNION ALL
SELECT 'resync',jsonb_build_object('targets',count(*),'complete',count(*) FILTER(WHERE target_slot IS NOT NULL AND created_slot>=target_slot AND spent_slot>=target_slot),'incomplete',count(*) FILTER(WHERE target_slot IS NULL OR created_slot IS NULL OR spent_slot IS NULL OR created_slot<target_slot OR spent_slot<target_slot))
 FROM console_observe.pipeline_resync;

CREATE FUNCTION console_observe.reconcile_dormant_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 IF EXISTS(SELECT FROM pg_catalog.pg_roles WHERE rolname='aggro_console_web') THEN
  GRANT SELECT ON console_observe.pipeline_accepted_datums,console_observe.pipeline_dormant_hashes TO aggro_console_web;
 END IF;
 IF EXISTS(SELECT FROM pg_catalog.pg_roles WHERE rolname='aggro_console_collector') THEN
  GRANT SELECT ON console_observe.pipeline_accepted_datums,console_observe.pipeline_dormant_hashes TO aggro_console_collector;
 END IF;
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_dormant_grants() FROM PUBLIC;
CREATE OR REPLACE FUNCTION console_observe.reconcile_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 PERFORM console_observe.reconcile_pipeline_grants();
 PERFORM console_observe.reconcile_diagnostic_grants();
 PERFORM console_observe.reconcile_hierarchy_grants();
 PERFORM console_observe.reconcile_unlinked_grants();
 PERFORM console_observe.reconcile_policy_evidence_grants();
 PERFORM console_observe.reconcile_dormant_grants();
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_grants() FROM PUBLIC;
SELECT console_observe.reconcile_grants();
