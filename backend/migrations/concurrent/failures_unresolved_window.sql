CREATE INDEX CONCURRENTLY IF NOT EXISTS failures_unresolved_window ON queue_failures((payload->>'window')) WHERE resolved_at IS NULL;
