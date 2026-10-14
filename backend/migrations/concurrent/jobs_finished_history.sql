CREATE INDEX CONCURRENTLY IF NOT EXISTS jobs_finished_history ON indexer_jobs(queue,finished_at,id) WHERE finished_at IS NOT NULL;
