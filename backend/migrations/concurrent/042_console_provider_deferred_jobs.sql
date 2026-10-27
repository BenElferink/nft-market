CREATE INDEX CONCURRENTLY IF NOT EXISTS console_provider_deferred_jobs ON public.indexer_jobs(run_at,id) WHERE finished_at IS NULL AND last_error='provider temporarily unavailable; retry scheduled';
