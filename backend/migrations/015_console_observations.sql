-- The console observes safe projections; neither console role receives business-table access.
CREATE SCHEMA console_observe;
REVOKE ALL ON SCHEMA console_observe FROM PUBLIC;
CREATE TABLE console_observe.snapshots (
 section text PRIMARY KEY CHECK(section IN ('pipeline','kubernetes','database','exporter','backups')),
 source text NOT NULL, status text NOT NULL CHECK(status IN ('ok','partial','unavailable','unsupported','stale')),
 sampled_at timestamptz NOT NULL, last_success_at timestamptz,
 interval_seconds integer NOT NULL CHECK(interval_seconds BETWEEN 1 AND 3600),
 reason text NOT NULL DEFAULT '', data jsonb NOT NULL DEFAULT '{}' CHECK(octet_length(data::text)<=2097152)
);
-- At most five section aggregates per minute, retained for seven days.
CREATE TABLE console_observe.history (
 section text NOT NULL CHECK(section IN ('pipeline','kubernetes','database','exporter','backups')),
 sampled_at timestamptz NOT NULL CHECK(sampled_at=date_trunc('minute',sampled_at)),
 data jsonb NOT NULL CHECK(octet_length(data::text)<=16384),
 PRIMARY KEY(section,sampled_at)
);
CREATE INDEX ON console_observe.history(sampled_at);
CREATE VIEW console_observe.cursors AS SELECT chain,height,slot,updated_at FROM public.block_cursors;
CREATE VIEW console_observe.history_cursors AS SELECT chain,height,slot,covered_slot,started_at,updated_at FROM public.chain_history_cursor;
CREATE VIEW console_observe.repair AS SELECT chain,state,height,slot,target_height,target_slot,started_at,updated_at,completed_at FROM public.chain_metadata_repair;
CREATE VIEW console_observe.catalog_summary AS SELECT chain,count(*) AS policies,count(*) FILTER(WHERE assets_complete) AS complete,count(*) FILTER(WHERE assets_complete IS NOT TRUE) AS incomplete,COALESCE(sum(catalog_retryable_errors),0) AS retryable_errors,count(*) FILTER(WHERE catalog_gap_parked) AS parked FROM public.collections GROUP BY chain;
CREATE VIEW console_observe.queue_summary AS
 WITH jobs AS (SELECT queue,waiting_datum_hash,run_at, CASE
 WHEN locked_until>now() THEN 'leased'
 WHEN attempts>=max_attempts THEN 'exhausted'
 WHEN run_at>now() THEN 'delayed'
 ELSE 'ready' END AS state FROM public.indexer_jobs WHERE finished_at IS NULL),
 counts AS (SELECT queue,count(*) AS unfinished,
 count(*) FILTER(WHERE state='ready') AS ready,
 count(*) FILTER(WHERE state='leased') AS leased,
 count(*) FILTER(WHERE state='delayed') AS delayed,
 count(*) FILTER(WHERE state='exhausted') AS exhausted,
 count(*) FILTER(WHERE waiting_datum_hash IS NOT NULL AND state IN ('ready','delayed','leased')) AS "waitingDatum",
 min(run_at) FILTER(WHERE state='ready') AS "oldestReadyAt",
 extract(epoch FROM now()-min(run_at) FILTER(WHERE state='ready')) AS "oldestReadyAgeSeconds"
 FROM jobs GROUP BY queue),
 failures AS(SELECT f.queue,count(*) FILTER(WHERE f.parked_at IS NULL AND j.recovery_attempt<3) AS "retryableFailures",count(*) FILTER(WHERE f.parked_at IS NOT NULL OR j.recovery_attempt>=3) AS "parkedFailures" FROM public.queue_failures f JOIN public.indexer_jobs j ON j.id=f.job_id WHERE f.resolved_at IS NULL GROUP BY f.queue)
 SELECT COALESCE(c.queue,f.queue) AS queue,COALESCE(unfinished,0) AS unfinished,
 COALESCE(ready,0) AS ready,COALESCE(leased,0) AS leased,COALESCE(delayed,0) AS delayed,COALESCE(exhausted,0) AS exhausted,
 COALESCE("waitingDatum",0) AS "waitingDatum","oldestReadyAt","oldestReadyAgeSeconds",
 COALESCE("retryableFailures",0) AS "retryableFailures",COALESCE("parkedFailures",0) AS "parkedFailures"
 FROM counts c FULL JOIN failures f USING(queue);
CREATE VIEW console_observe.shards AS SELECT chain,shard,after_policy,current_policy,lease_until,idle_until FROM public.policy_shards;
CREATE VIEW console_observe.window_summary AS SELECT pipeline,count(*) AS active,COALESCE(sum(pending),0) AS pending FROM public.work_windows WHERE completed_at IS NULL GROUP BY pipeline;
-- Deliberate allowlists exclude payloads, upstream errors, credentials and arbitrary JSON.
-- Prefixes separate source keys and keep keyset pagination stable across the union.
CREATE VIEW console_observe.failures AS
 WITH queue_identities AS (
  SELECT f.job_id,f.queue,f.failed_at,f.parked_at,j.attempts,j.recovery_attempt,
   CASE WHEN f.payload->>'policy' ~ '^[0-9a-f]{56}$' THEN f.payload->>'policy' END AS policy_id,
   CASE WHEN f.payload->>'unit' ~ '^[0-9a-f]{56,120}$' THEN f.payload->>'unit' END AS unit,
   CASE WHEN f.payload->>'address' ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN f.payload->>'address' END AS venue_address
  FROM public.queue_failures f JOIN public.indexer_jobs j ON j.id=f.job_id
  WHERE f.resolved_at IS NULL
 )
 SELECT 'sync:'||id AS key,'sync'::text AS source,chain,pipeline,NULL::text AS queue,
 entity_type,entity_key,retryable,false AS parked,attempts,first_failed_at,last_failed_at,
 resolved_at,policy_id,policy_shard,venue_address,NULL::bigint AS parked_at,
 CASE WHEN reason IN ('unsupported_market_output','datum_missing','datum_unavailable','provider_unavailable','history_unavailable') THEN reason ELSE 'indexing_failure' END AS reason
 FROM public.index_sync_failures WHERE resolved_at IS NULL
 UNION ALL
 SELECT 'queue:'||job_id::text AS key,'queue'::text AS source,
 CASE WHEN queue LIKE 'chain-indexer%' OR queue LIKE 'market-indexer%' THEN 'cardano' END AS chain,
 CASE WHEN queue LIKE 'chain-indexer%' THEN 'chain' WHEN queue LIKE 'market-indexer%' THEN 'market' ELSE 'queue' END AS pipeline,
 queue,CASE WHEN unit IS NOT NULL THEN 'asset' WHEN policy_id IS NOT NULL THEN 'policy' WHEN venue_address IS NOT NULL THEN 'venue' ELSE 'job' END AS entity_type,
 COALESCE(unit,policy_id,venue_address,job_id::text) AS entity_key,
 parked_at IS NULL AND recovery_attempt<3 AS retryable,parked_at IS NOT NULL OR recovery_attempt>=3 AS parked,
 attempts,floor(extract(epoch FROM failed_at)*1000)::bigint AS first_failed_at,
 floor(extract(epoch FROM failed_at)*1000)::bigint AS last_failed_at,NULL::bigint AS resolved_at,
 policy_id,NULL::smallint AS policy_shard,venue_address,
 floor(extract(epoch FROM parked_at)*1000)::bigint AS parked_at,
 CASE WHEN parked_at IS NOT NULL OR recovery_attempt>=3 THEN 'queue_parked' ELSE 'queue_retryable' END AS reason
 FROM queue_identities;
CREATE VIEW console_observe.failure_summary AS
 SELECT pipeline,count(*) AS unresolved,count(*) FILTER(WHERE retryable) AS retryable,
 count(*) FILTER(WHERE parked) AS parked,count(*) FILTER(WHERE NOT retryable AND NOT parked) AS permanent,
 count(*) FILTER(WHERE source='sync') AS "syncFailures",count(*) FILTER(WHERE source='queue') AS "queueFailures"
 FROM console_observe.failures GROUP BY pipeline;
CREATE VIEW console_observe.windows AS SELECT id AS key,pipeline,entity_key,epoch,start_slot,end_slot,pending,completed_at FROM public.work_windows;
CREATE VIEW console_observe.policies AS SELECT chain||':'||policy_id AS key,chain,policy_id,assets_complete,catalog_epoch,catalog_cursor_slot,catalog_retryable_errors,catalog_gap_parked FROM public.collections;
CREATE VIEW console_observe.venues AS
 SELECT chain||':'||address AS key,chain,address,body->'createdSlot' AS created_slot,body->'spentSlot' AS spent_slot,body->'targetSlot' AS target_slot,body->'lastStepAt' AS last_step_at,body->'leaseUntil' AS lease_until FROM public.discover_addresses;
CREATE VIEW console_observe.resync AS
 SELECT chain||':'||address||':'||policy_id AS key,chain,address,policy_id,body->'epoch' AS epoch,body->'targetSlot' AS target_slot,body->'createdSlot' AS created_slot,body->'spentSlot' AS spent_slot FROM public.market_resync_windows;
CREATE VIEW console_observe.database_summary AS
 SELECT current_database() AS database,pg_database_size(current_database()) AS "logicalBytes",
 numbackends AS connections,xact_commit AS "transactionsCommitted",xact_rollback AS "transactionsRolledBack",blks_read AS "blocksRead",blks_hit AS "blocksHit",deadlocks,temp_bytes AS "temporaryBytes",stats_reset AS "statsResetAt"
 FROM pg_stat_database WHERE datname=current_database();
CREATE VIEW console_observe.database_tables AS
 SELECT schemaname||'.'||relname AS key,schemaname,relname,n_live_tup AS "estimatedLiveRows",n_dead_tup AS "estimatedDeadRows",last_autovacuum AS "lastAutovacuum",last_autoanalyze AS "lastAutoanalyze"
 FROM pg_stat_user_tables WHERE schemaname='public';
CREATE FUNCTION console_observe.reconcile_grants() RETURNS void LANGUAGE plpgsql SECURITY INVOKER AS $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_console_collector') THEN
  GRANT USAGE ON SCHEMA console_observe TO aggro_console_collector;
  GRANT SELECT ON ALL TABLES IN SCHEMA console_observe TO aggro_console_collector;
  GRANT INSERT,UPDATE ON console_observe.snapshots TO aggro_console_collector;
  GRANT INSERT,UPDATE,DELETE ON console_observe.history TO aggro_console_collector;
 END IF;
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_console_web') THEN
  GRANT USAGE ON SCHEMA console_observe TO aggro_console_web;
  GRANT SELECT ON console_observe.snapshots,console_observe.history,console_observe.failures,console_observe.windows,console_observe.policies,console_observe.venues,console_observe.resync,console_observe.database_tables TO aggro_console_web;
 END IF;
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_grants() FROM PUBLIC;
SELECT console_observe.reconcile_grants();
