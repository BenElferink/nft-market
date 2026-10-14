CREATE INDEX CONCURRENTLY IF NOT EXISTS sync_failures_open_policy ON index_sync_failures(chain,policy_id) WHERE retryable AND resolved_at IS NULL;
