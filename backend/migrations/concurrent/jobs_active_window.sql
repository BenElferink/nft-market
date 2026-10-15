CREATE INDEX CONCURRENTLY IF NOT EXISTS jobs_active_window ON indexer_jobs((payload->>'window')) WHERE finished_at IS NULL;
