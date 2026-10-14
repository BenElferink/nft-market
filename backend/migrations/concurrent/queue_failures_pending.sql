CREATE INDEX CONCURRENTLY IF NOT EXISTS queue_failures_pending ON queue_failures(queue,failed_at) WHERE resolved_at IS NULL AND parked_at IS NULL;
