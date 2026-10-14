CREATE INDEX CONCURRENTLY IF NOT EXISTS work_windows_open_market_policy ON work_windows((body->>'policy'),epoch) WHERE pipeline='market' AND completed_at IS NULL;
