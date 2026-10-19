-- Fixed operator-only preparation for migrations 019/020. Run outside a transaction:
-- concurrent builds keep indexer writes available on an existing database.
\set ON_ERROR_STOP on
SET lock_timeout='5s';
SET statement_timeout='5min';
DO $$ BEGIN
 IF (to_regclass('public.indexer_jobs') IS NULL)<>(to_regclass('public.work_windows') IS NULL) THEN
  RAISE EXCEPTION 'Console index preparation requires both operational tables or a fresh database';
 END IF;
END $$;
SELECT to_regclass('public.indexer_jobs') IS NOT NULL AS console_tables_exist \gset
\if :console_tables_exist
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_window ON public.indexer_jobs ((CASE WHEN length(payload->>'window') BETWEEN 1 AND 512 THEN payload->>'window' END));
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_policy ON public.indexer_jobs ((CASE WHEN payload->>'policy' ~ '^[0-9a-f]{56}$' THEN payload->>'policy' END));
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_id_text ON public.indexer_jobs ((id::text));
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_windows_policy ON public.work_windows ((CASE WHEN pipeline='chain' AND entity_key ~ '^[0-9a-f]{56}$' THEN entity_key WHEN body->>'policy' ~ '^[0-9a-f]{56}$' THEN body->>'policy' END),id);
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_windows_address ON public.work_windows ((CASE WHEN pipeline='market' AND entity_key ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN entity_key END),id);
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_waiting_datum ON public.indexer_jobs(waiting_datum_hash) WHERE finished_at IS NULL AND waiting_datum_hash IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_datum ON public.indexer_jobs ((COALESCE(waiting_datum_hash,CASE WHEN payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN payload->'match'->>'datum_hash' END)));
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_address ON public.indexer_jobs ((CASE WHEN payload->>'address' ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN payload->>'address' END));
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_address_key ON public.indexer_jobs ((CASE WHEN payload->>'address' ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN payload->>'address' END),(id::text));
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_history_key ON public.indexer_jobs ((payload->>'kind'),(id::text)) WHERE payload->>'kind' IN ('chain-discover','chain-metadata-repair');
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_stage_key ON public.indexer_jobs ((CASE WHEN (CASE WHEN payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN payload->>'kind' ELSE 'other' END)='chain-discover' THEN 'history' WHEN (CASE WHEN payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN payload->>'kind' ELSE 'other' END)='chain-metadata-repair' THEN 'repair' WHEN queue LIKE 'market-%' THEN 'market' ELSE 'catalog' END),(id::text));
DO $$ BEGIN
 IF (SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relname IN ('console_jobs_window','console_jobs_policy','console_jobs_id_text','console_windows_policy','console_windows_address','console_jobs_waiting_datum','console_jobs_datum','console_jobs_address','console_jobs_address_key','console_jobs_history_key','console_jobs_stage_key') AND i.indisvalid AND i.indisready)<>11 THEN
  RAISE EXCEPTION 'Console indexes are missing or invalid; inspect failed concurrent builds before retrying';
 END IF;
END $$;

-- Populate expression-index statistics before the first hierarchy read.
-- Otherwise equality estimates can choose repeated full-history hash probes.
SET statement_timeout='60s';
CREATE STATISTICS IF NOT EXISTS public.console_jobs_stream_selectivity (mcv,dependencies) ON (CASE WHEN payload->>'address' ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN payload->>'address' END),(CASE WHEN payload->>'kind' IN ('chain-start','chain-discover','chain-metadata-repair','policy-window','sync-asset','market-start','market-window','scan-output','spend-tx','sync-market-policy') THEN payload->>'kind' ELSE 'other' END),((CASE WHEN payload->>'stream' IN ('created','spent') THEN payload->>'stream' END)||COALESCE(':'||(CASE WHEN payload->>'policy' ~ '^[0-9a-f]{56}$' THEN payload->>'policy' END),'')) FROM public.indexer_jobs;
CREATE STATISTICS IF NOT EXISTS public.console_windows_stream_selectivity (mcv,dependencies) ON (CASE WHEN pipeline='market' AND entity_key ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN entity_key END),((CASE WHEN body->>'stream' IN ('created','spent') THEN body->>'stream' END)||COALESCE(':'||(CASE WHEN pipeline='chain' AND entity_key ~ '^[0-9a-f]{56}$' THEN entity_key WHEN body->>'policy' ~ '^[0-9a-f]{56}$' THEN body->>'policy' END),'')) FROM public.work_windows;

ANALYZE public.indexer_jobs;
ANALYZE public.work_windows;
\else
\echo 'Fresh database: embedded migrations will create console indexes'
\endif
