CREATE INDEX CONCURRENTLY IF NOT EXISTS rate_limits_expiry ON request_rate_limits(window_start);
