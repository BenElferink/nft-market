CREATE INDEX CONCURRENTLY IF NOT EXISTS indexer_jobs_final_claims ON indexer_jobs(queue,locked_until) WHERE finished_at IS NULL AND attempts>=max_attempts;
