-- Fixed operator-only preparation for migration 019. Run outside a transaction:
-- concurrent builds keep indexer writes available on an existing database.
\set ON_ERROR_STOP on
SET lock_timeout='5s';
SET statement_timeout='5min';
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_window ON public.indexer_jobs ((CASE WHEN length(payload->>'window') BETWEEN 1 AND 512 THEN payload->>'window' END));
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_policy ON public.indexer_jobs ((CASE WHEN payload->>'policy' ~ '^[0-9a-f]{56}$' THEN payload->>'policy' END));
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_id_text ON public.indexer_jobs ((id::text));
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_windows_policy ON public.work_windows ((CASE WHEN pipeline='chain' AND entity_key ~ '^[0-9a-f]{56}$' THEN entity_key WHEN body->>'policy' ~ '^[0-9a-f]{56}$' THEN body->>'policy' END),id);
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_windows_address ON public.work_windows ((CASE WHEN pipeline='market' AND entity_key ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN entity_key END),id);
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_waiting_datum ON public.indexer_jobs(waiting_datum_hash) WHERE finished_at IS NULL AND waiting_datum_hash IS NOT NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_datum ON public.indexer_jobs ((COALESCE(waiting_datum_hash,CASE WHEN payload->'match'->>'datum_hash' ~ '^[0-9a-f]{64}$' THEN payload->'match'->>'datum_hash' END)));
CREATE INDEX CONCURRENTLY IF NOT EXISTS console_jobs_address ON public.indexer_jobs ((CASE WHEN payload->>'address' ~ '^addr(_test)?1[0-9a-z]{20,200}$' THEN payload->>'address' END));
DO $$ BEGIN
 IF (SELECT count(*) FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public' AND c.relname IN ('console_jobs_window','console_jobs_policy','console_jobs_id_text','console_windows_policy','console_windows_address','console_jobs_waiting_datum','console_jobs_datum','console_jobs_address') AND i.indisvalid AND i.indisready)<>8 THEN
  RAISE EXCEPTION 'Console indexes are missing or invalid; inspect failed concurrent builds before retrying';
 END IF;
END $$;
