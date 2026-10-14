CREATE INDEX CONCURRENTLY IF NOT EXISTS failures_resolved_history ON queue_failures(queue,resolved_at,job_id) WHERE resolved_at IS NOT NULL;
