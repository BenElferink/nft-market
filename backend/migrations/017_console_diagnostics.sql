-- Fixed projections only: never grant runtime identities pg_read_all_stats.
-- Ordinary migrations require neither CREATEROLE nor diagnostic-role membership.
-- A separate privileged operator step binds both functions to the dedicated
-- NOLOGIN aggro_console_diagnostics role after this migration commits.
ALTER TABLE console_observe.snapshots DROP CONSTRAINT snapshots_section_check;
ALTER TABLE console_observe.snapshots ADD CONSTRAINT snapshots_section_check
 CHECK(section IN ('pipeline','kubernetes','database','databaseActivity','exporter','backups'));
ALTER TABLE console_observe.history DROP CONSTRAINT history_section_check;
ALTER TABLE console_observe.history ADD CONSTRAINT history_section_check
 CHECK(section IN ('pipeline','kubernetes','database','databaseActivity','exporter','backups'));

-- Ordinary safe relation statistics stay pageable without privileged execution.
-- Preserve the original database_tables column order/types for existing callers.
CREATE OR REPLACE VIEW console_observe.database_tables AS
 SELECT s.schemaname||'.'||s.relname AS key,s.schemaname,s.relname,
  s.n_live_tup AS "estimatedLiveRows",s.n_dead_tup AS "estimatedDeadRows",
  s.last_autovacuum AS "lastAutovacuum",s.last_autoanalyze AS "lastAutoanalyze",
  pg_catalog.pg_total_relation_size(s.relid) AS "totalBytes",pg_catalog.pg_relation_size(s.relid) AS "tableBytes",
  pg_catalog.pg_indexes_size(s.relid) AS "indexBytes",
  CASE WHEN c.reltoastrelid=0 THEN 0 ELSE pg_catalog.pg_total_relation_size(c.reltoastrelid) END AS "toastBytes",
  s.seq_scan AS "sequentialScans",s.seq_tup_read AS "sequentialRowsRead",s.idx_scan AS "indexScans",s.idx_tup_fetch AS "indexRowsFetched",
  s.n_tup_ins AS inserts,s.n_tup_upd AS updates,s.n_tup_del AS deletes,s.n_tup_hot_upd AS "hotUpdates",
  s.n_mod_since_analyze AS "modifiedSinceAnalyze",s.n_ins_since_vacuum AS "insertsSinceVacuum",
  s.last_vacuum AS "lastVacuum",s.last_analyze AS "lastAnalyze",
  s.vacuum_count AS "vacuumCount",s.autovacuum_count AS "autovacuumCount",
  s.analyze_count AS "analyzeCount",s.autoanalyze_count AS "autoanalyzeCount",
  CASE WHEN c.relfrozenxid<>'0'::pg_catalog.xid THEN pg_catalog.age(c.relfrozenxid) END AS "xidAge"
 FROM pg_catalog.pg_stat_user_tables s JOIN pg_catalog.pg_class c ON c.oid=s.relid WHERE s.schemaname='public';
CREATE VIEW console_observe.database_indexes AS
 SELECT s.schemaname||'.'||s.indexrelname AS key,s.schemaname||'.'||s.relname AS "tableKey",
  s.schemaname,s.relname,s.indexrelname,pg_catalog.pg_relation_size(s.indexrelid) AS bytes,
  s.idx_scan AS scans,s.idx_tup_read AS "tuplesRead",s.idx_tup_fetch AS "tuplesFetched",
  i.indisvalid AS valid,i.indisready AS ready,i.indisunique AS unique,i.indisprimary AS primary
 FROM pg_catalog.pg_stat_user_indexes s JOIN pg_catalog.pg_index i ON i.indexrelid=s.indexrelid WHERE s.schemaname='public';
REVOKE ALL ON console_observe.database_indexes FROM PUBLIC;

CREATE FUNCTION console_observe.database_diagnostics() RETURNS jsonb
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog
AS $$
DECLARE result jsonb;
BEGIN
 IF current_user <> 'aggro_console_diagnostics'
    OR NOT EXISTS(SELECT 1 FROM pg_catalog.pg_roles WHERE rolname=current_user AND NOT rolcanlogin AND NOT rolsuper)
    OR NOT pg_catalog.pg_has_role(current_user,'pg_read_all_stats','USAGE') THEN
  RAISE insufficient_privilege USING MESSAGE='Console diagnostics owner is not configured';
 END IF;
 WITH
 settings AS MATERIALIZED (
  SELECT pg_catalog.current_setting('track_io_timing')::boolean AS io,
   pg_catalog.current_setting('track_wal_io_timing')::boolean AS wal_io
 ),
 tables AS MATERIALIZED (
  SELECT s.schemaname||'.'||s.relname AS key,s.schemaname,s.relname,
   pg_catalog.pg_total_relation_size(s.relid) AS "totalBytes",
   pg_catalog.pg_relation_size(s.relid) AS "tableBytes",
   pg_catalog.pg_indexes_size(s.relid) AS "indexBytes",
   CASE WHEN c.reltoastrelid=0 THEN 0 ELSE pg_catalog.pg_total_relation_size(c.reltoastrelid) END AS "toastBytes",
   s.n_live_tup AS "estimatedLiveRows",s.n_dead_tup AS "estimatedDeadRows",
   s.seq_scan AS "sequentialScans",s.seq_tup_read AS "sequentialRowsRead",
   s.idx_scan AS "indexScans",s.idx_tup_fetch AS "indexRowsFetched",
   s.n_tup_ins AS inserts,s.n_tup_upd AS updates,s.n_tup_del AS deletes,s.n_tup_hot_upd AS "hotUpdates",
   s.n_mod_since_analyze AS "modifiedSinceAnalyze",s.n_ins_since_vacuum AS "insertsSinceVacuum",
   s.last_vacuum AS "lastVacuum",s.last_autovacuum AS "lastAutovacuum",
   s.last_analyze AS "lastAnalyze",s.last_autoanalyze AS "lastAutoanalyze",
   s.vacuum_count AS "vacuumCount",s.autovacuum_count AS "autovacuumCount",
   s.analyze_count AS "analyzeCount",s.autoanalyze_count AS "autoanalyzeCount",
   CASE WHEN c.relfrozenxid<>'0'::pg_catalog.xid THEN pg_catalog.age(c.relfrozenxid) END AS "xidAge"
  FROM pg_catalog.pg_stat_user_tables s JOIN pg_catalog.pg_class c ON c.oid=s.relid
  WHERE s.schemaname='public'
 ),
 indexes AS MATERIALIZED (
  SELECT s.schemaname||'.'||s.indexrelname AS key,s.schemaname||'.'||s.relname AS "tableKey",
   s.schemaname,s.relname,s.indexrelname,pg_catalog.pg_relation_size(s.indexrelid) AS bytes,
   s.idx_scan AS scans,s.idx_tup_read AS "tuplesRead",s.idx_tup_fetch AS "tuplesFetched",
   i.indisvalid AS valid,i.indisready AS ready,i.indisunique AS unique,i.indisprimary AS primary
  FROM pg_catalog.pg_stat_user_indexes s JOIN pg_catalog.pg_index i ON i.indexrelid=s.indexrelid
  WHERE s.schemaname='public'
 ),
 table_page AS MATERIALIZED(SELECT * FROM tables ORDER BY "totalBytes" DESC,key LIMIT 100),
 index_page AS MATERIALIZED(SELECT * FROM indexes ORDER BY bytes DESC,key LIMIT 100),
 vacuum_page AS MATERIALIZED(
  SELECT v.pid,a.backend_start AS "backendStart",n.nspname||'.'||c.relname AS key,v.phase,
   v.heap_blks_total AS "heapBlocksTotal",v.heap_blks_scanned AS "heapBlocksScanned",
   v.heap_blks_vacuumed AS "heapBlocksVacuumed",v.index_vacuum_count AS "indexVacuumCount",
   v.max_dead_tuples AS "maxDeadTuples",v.num_dead_tuples AS "deadTuples"
  FROM pg_catalog.pg_stat_progress_vacuum v JOIN pg_catalog.pg_class c ON c.oid=v.relid
  JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
  LEFT JOIN pg_catalog.pg_stat_activity a ON a.pid=v.pid
  WHERE v.datid=(SELECT oid FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database())
   AND n.nspname='public' ORDER BY v.pid LIMIT 100
 ),
 analyze_page AS MATERIALIZED(
  SELECT v.pid,a.backend_start AS "backendStart",n.nspname||'.'||c.relname AS key,v.phase,
   v.sample_blks_total AS "sampleBlocksTotal",v.sample_blks_scanned AS "sampleBlocksScanned",
   v.ext_stats_total AS "extendedStatsTotal",v.ext_stats_computed AS "extendedStatsComputed",
   v.child_tables_total AS "childTablesTotal",v.child_tables_done AS "childTablesDone"
  FROM pg_catalog.pg_stat_progress_analyze v JOIN pg_catalog.pg_class c ON c.oid=v.relid
  JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
  LEFT JOIN pg_catalog.pg_stat_activity a ON a.pid=v.pid
  WHERE v.datid=(SELECT oid FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database())
   AND n.nspname='public' ORDER BY v.pid LIMIT 100
 ),
 replication AS MATERIALIZED(
  SELECT r.pid,a.backend_start AS "backendStart",r.state,r.sync_state AS "syncState",
   r.sent_lsn AS "sentLsn",r.write_lsn AS "writeLsn",r.flush_lsn AS "flushLsn",r.replay_lsn AS "replayLsn",
   EXTRACT(epoch FROM r.write_lag) AS "writeLagSeconds",
   EXTRACT(epoch FROM r.flush_lag) AS "flushLagSeconds",
   EXTRACT(epoch FROM r.replay_lag) AS "replayLagSeconds"
  FROM pg_catalog.pg_stat_replication r LEFT JOIN pg_catalog.pg_stat_activity a ON a.pid=r.pid
  ORDER BY r.pid LIMIT 100
 ),
 slots AS MATERIALIZED(
  SELECT slot_type AS "slotType",active,restart_lsn AS "restartLsn",confirmed_flush_lsn AS "confirmedFlushLsn",
   wal_status AS "walStatus",safe_wal_size AS "safeWalBytes"
  FROM pg_catalog.pg_replication_slots
  WHERE database IS NULL OR database=pg_catalog.current_database()
  ORDER BY slot_type,active,restart_lsn LIMIT 100
 ),
 -- Reserve ten entries for each kind so table totals cannot displace indexes.
 top_relations AS MATERIALIZED(
  SELECT * FROM (
   SELECT key,'table'::text AS kind,"totalBytes" AS bytes,"sequentialScans"+COALESCE("indexScans",0) AS scans
   FROM tables ORDER BY "totalBytes" DESC,key LIMIT 10
  ) ranked_tables
  UNION ALL
  SELECT * FROM (
   SELECT key,'index'::text AS kind,bytes,scans
   FROM indexes ORDER BY bytes DESC,key LIMIT 10
  ) ranked_indexes
 )
 SELECT pg_catalog.jsonb_build_object(
  'database',d.datname,'logicalBytes',pg_catalog.pg_database_size(d.datid),'connections',d.numbackends,
  'transactionsCommitted',d.xact_commit,'transactionsRolledBack',d.xact_rollback,
  'blocksRead',d.blks_read,'blocksHit',d.blks_hit,'deadlocks',d.deadlocks,'temporaryBytes',d.temp_bytes,
  'statsResetAt',d.stats_reset,'tuplesReturned',d.tup_returned,'tuplesFetched',d.tup_fetched,
  'tuplesInserted',d.tup_inserted,'tuplesUpdated',d.tup_updated,'tuplesDeleted',d.tup_deleted,
  'blocksReadMs',CASE WHEN settings.io THEN d.blk_read_time END,
  'blockWriteMs',CASE WHEN settings.io THEN d.blk_write_time END,
  'tables',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(t) ORDER BY t."totalBytes" DESC,t.key) FROM table_page t),'[]'::jsonb),
  'storage',pg_catalog.jsonb_build_object(
   'tables',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(t) ORDER BY t."totalBytes" DESC,t.key) FROM table_page t),'[]'::jsonb),
   'indexes',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(i) ORDER BY i.bytes DESC,i.key) FROM index_page i),'[]'::jsonb),
   'topRelations',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(t) ORDER BY t.bytes DESC,t.key) FROM top_relations t),'[]'::jsonb),
   'coverage',pg_catalog.jsonb_build_object('tablesTotal',(SELECT count(*) FROM tables),'tablesReturned',(SELECT count(*) FROM table_page),
    'indexesTotal',(SELECT count(*) FROM indexes),'indexesReturned',(SELECT count(*) FROM index_page),
    'truncated',(SELECT count(*)>100 FROM tables) OR (SELECT count(*)>100 FROM indexes))),
  'maintenance',pg_catalog.jsonb_build_object(
   'tables',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(t) ORDER BY t."totalBytes" DESC,t.key) FROM table_page t),'[]'::jsonb),
   'vacuumProgress',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(v) ORDER BY v.pid) FROM vacuum_page v),'[]'::jsonb),
   'analyzeProgress',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(v) ORDER BY v.pid) FROM analyze_page v),'[]'::jsonb),
   'databaseXidAge',(SELECT pg_catalog.age(datfrozenxid) FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database()),
   'autovacuumFreezeMaxAge',pg_catalog.current_setting('autovacuum_freeze_max_age')::bigint,
   'truncated',(SELECT count(*)>100 FROM tables)
    OR (SELECT count(*)>100 FROM pg_catalog.pg_stat_progress_vacuum WHERE datid=d.datid)
    OR (SELECT count(*)>100 FROM pg_catalog.pg_stat_progress_analyze WHERE datid=d.datid)),
  'durability',pg_catalog.jsonb_build_object(
   'wal',(SELECT pg_catalog.jsonb_build_object('records',wal_records,'fullPageImages',wal_fpi,'bytes',wal_bytes,
    'buffersFull',wal_buffers_full,'writes',wal_write,'syncs',wal_sync,
    'writeMs',CASE WHEN settings.wal_io THEN wal_write_time END,
    'syncMs',CASE WHEN settings.wal_io THEN wal_sync_time END,'statsResetAt',stats_reset) FROM pg_catalog.pg_stat_wal),
   'archiver',(SELECT pg_catalog.jsonb_build_object('archivedCount',archived_count,'failedCount',failed_count,
    'lastArchivedAt',last_archived_time,'lastFailedAt',last_failed_time,'statsResetAt',stats_reset) FROM pg_catalog.pg_stat_archiver),
   'replication',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(r) ORDER BY r.pid) FROM replication r),'[]'::jsonb),
   'replicationSlots',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(s)) FROM slots s),'[]'::jsonb),
   'truncated',(SELECT count(*)>100 FROM pg_catalog.pg_stat_replication)
    OR (SELECT count(*)>100 FROM pg_catalog.pg_replication_slots WHERE database IS NULL OR database=pg_catalog.current_database())),
  'capabilities',pg_catalog.jsonb_build_object('status','ok','activity',CASE WHEN pg_catalog.current_setting('track_activities')::boolean THEN 'available' ELSE 'partial' END,'trackIoTiming',settings.io,
   'trackWalIoTiming',settings.wal_io,'ioTimingReason',CASE WHEN settings.io THEN '' ELSE 'track_io_timing is disabled' END,
   'walTimingReason',CASE WHEN settings.wal_io THEN '' ELSE 'track_wal_io_timing is disabled' END,
   'statementStatistics','unsupported','archiveMode',pg_catalog.current_setting('archive_mode'),
   'walLevel',pg_catalog.current_setting('wal_level'),'inRecovery',pg_catalog.pg_is_in_recovery(),
   'trackActivities',pg_catalog.current_setting('track_activities')::boolean,
   'trackCounts',pg_catalog.current_setting('track_counts')::boolean,'autovacuum',pg_catalog.current_setting('autovacuum')::boolean)
 ) INTO result FROM pg_catalog.pg_stat_database d CROSS JOIN settings WHERE d.datname=pg_catalog.current_database();
 RETURN result;
END $$;
REVOKE ALL ON FUNCTION console_observe.database_diagnostics() FROM PUBLIC;

CREATE FUNCTION console_observe.database_activity() RETURNS jsonb
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = pg_catalog
AS $$
DECLARE result jsonb;
BEGIN
 IF current_user <> 'aggro_console_diagnostics'
    OR NOT EXISTS(SELECT 1 FROM pg_catalog.pg_roles WHERE rolname=current_user AND NOT rolcanlogin AND NOT rolsuper)
    OR NOT pg_catalog.pg_has_role(current_user,'pg_read_all_stats','USAGE') THEN
  RAISE insufficient_privilege USING MESSAGE='Console diagnostics owner is not configured';
 END IF;
 WITH
 activity AS MATERIALIZED(
  SELECT a.pid,a.backend_start,a.usename,a.backend_type,a.state,a.wait_event_type,a.wait_event,
   a.xact_start,a.query_start,a.state_change,
   (SELECT min(l.waitstart) FROM pg_catalog.pg_locks l WHERE l.pid=a.pid AND NOT l.granted) AS wait_started_at,
   pg_catalog.pg_blocking_pids(a.pid) AS blockers
  FROM pg_catalog.pg_stat_activity a
  WHERE a.datname=pg_catalog.current_database() AND a.pid<>pg_catalog.pg_backend_pid()
 ),
 session_page AS MATERIALIZED(
  SELECT pid::text||':'||backend_start::text AS key,pid,backend_start AS "backendStart",usename AS role,
   backend_type AS "backendType",state,wait_event_type AS "waitEventType",wait_event AS "waitEvent",
   CASE WHEN xact_start IS NOT NULL THEN GREATEST(0,EXTRACT(epoch FROM pg_catalog.statement_timestamp()-xact_start)) END AS "transactionAgeSeconds",
   CASE WHEN state='active' AND query_start IS NOT NULL THEN GREATEST(0,EXTRACT(epoch FROM pg_catalog.statement_timestamp()-query_start)) END AS "queryAgeSeconds",
   CASE WHEN state_change IS NOT NULL THEN GREATEST(0,EXTRACT(epoch FROM pg_catalog.statement_timestamp()-state_change)) END AS "stateAgeSeconds"
  FROM activity ORDER BY cardinality(blockers)>0 DESC,xact_start NULLS LAST,pid LIMIT 100
 ),
 lock_page AS MATERIALIZED(
  SELECT l.pid,a.backend_start AS "backendStart",l.locktype AS "lockType",l.mode,l.granted,
   CASE WHEN n.nspname='public' THEN n.nspname||'.'||c.relname END AS "relationKey",l.waitstart AS "waitStartedAt"
  FROM pg_catalog.pg_locks l JOIN activity a ON a.pid=l.pid
  LEFT JOIN pg_catalog.pg_class c ON c.oid=l.relation AND l.database=(SELECT oid FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database())
  LEFT JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
  ORDER BY l.granted,l.waitstart NULLS LAST,l.pid,l.locktype,l.mode LIMIT 100
 ),
 edges AS MATERIALIZED(
  SELECT a.pid AS "blockedPid",a.backend_start AS "blockedBackendStart",b.pid AS "blockerPid",
   ba.backend_start AS "blockerBackendStart",
   CASE WHEN b.pid=0 THEN 'prepared_transaction' ELSE 'backend' END AS "blockerKind",
   CASE WHEN a.wait_started_at IS NOT NULL THEN GREATEST(0,EXTRACT(epoch FROM pg_catalog.statement_timestamp()-a.wait_started_at)) END AS "waitSeconds"
  FROM activity a CROSS JOIN LATERAL pg_catalog.unnest(a.blockers) b(pid)
  LEFT JOIN pg_catalog.pg_stat_activity ba ON ba.pid=b.pid
  ORDER BY a.pid,b.pid LIMIT 100
 )
 SELECT pg_catalog.jsonb_build_object(
  'summary',pg_catalog.jsonb_build_object('connections',(SELECT count(*) FROM activity),
   'active',CASE WHEN pg_catalog.current_setting('track_activities')::boolean THEN (SELECT count(*) FROM activity WHERE state='active') END,'idle',CASE WHEN pg_catalog.current_setting('track_activities')::boolean THEN (SELECT count(*) FROM activity WHERE state='idle') END,
   'idleInTransaction',CASE WHEN pg_catalog.current_setting('track_activities')::boolean THEN (SELECT count(*) FROM activity WHERE state IN ('idle in transaction','idle in transaction (aborted)')) END,
   'waiting',(SELECT count(*) FROM activity WHERE wait_event_type IS NOT NULL),
   'blocked',(SELECT count(*) FROM activity WHERE cardinality(blockers)>0),
   'maxConnections',pg_catalog.current_setting('max_connections')::integer,
   'oldestTransactionAgeSeconds',(SELECT CASE WHEN min(xact_start) IS NOT NULL THEN GREATEST(0,EXTRACT(epoch FROM pg_catalog.statement_timestamp()-min(xact_start))) END FROM activity)),
  'sessions',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(s) ORDER BY s.pid) FROM session_page s),'[]'::jsonb),
  'locks',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(l)) FROM lock_page l),'[]'::jsonb),
  'blockingEdges',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(e) ORDER BY e."blockedPid",e."blockerPid") FROM edges e),'[]'::jsonb),
  'truncated',(SELECT count(*)>100 FROM activity)
   OR (SELECT count(*)>100 FROM pg_catalog.pg_locks l JOIN activity a ON a.pid=l.pid)
   OR (SELECT COALESCE(sum(cardinality(blockers)),0)>100 FROM activity),
  'capability',pg_catalog.jsonb_build_object(
   'status',CASE WHEN pg_catalog.current_setting('track_activities')::boolean THEN 'available' ELSE 'partial' END,
   'reason',CASE WHEN pg_catalog.current_setting('track_activities')::boolean THEN '' ELSE 'track_activities is disabled; session activity and age fields are unavailable' END,
   'trackActivities',pg_catalog.current_setting('track_activities')::boolean)
 ) INTO result;
 RETURN result;
END $$;
REVOKE ALL ON FUNCTION console_observe.database_activity() FROM PUBLIC;

-- The web reads only persisted samples. Collector EXECUTE is harmless until the
-- privileged owner binding makes the fixed SECURITY DEFINER projections usable.
CREATE FUNCTION console_observe.reconcile_diagnostic_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 REVOKE ALL ON FUNCTION console_observe.database_diagnostics(),console_observe.database_activity() FROM PUBLIC;
 IF EXISTS(SELECT 1 FROM pg_catalog.pg_roles WHERE rolname='aggro_console_web') THEN
  GRANT SELECT ON console_observe.database_tables,console_observe.database_indexes TO aggro_console_web;
  REVOKE ALL ON FUNCTION console_observe.database_diagnostics(),console_observe.database_activity() FROM aggro_console_web;
 END IF;
 IF EXISTS(SELECT 1 FROM pg_catalog.pg_roles WHERE rolname='aggro_console_collector') THEN
  GRANT SELECT ON console_observe.database_tables,console_observe.database_indexes TO aggro_console_collector;
  GRANT EXECUTE ON FUNCTION console_observe.database_diagnostics(),console_observe.database_activity() TO aggro_console_collector;
 END IF;
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_diagnostic_grants() FROM PUBLIC;
CREATE OR REPLACE FUNCTION console_observe.reconcile_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 PERFORM console_observe.reconcile_pipeline_grants();
 PERFORM console_observe.reconcile_diagnostic_grants();
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_grants() FROM PUBLIC;
SELECT console_observe.reconcile_grants();
