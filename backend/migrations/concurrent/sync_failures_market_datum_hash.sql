CREATE INDEX CONCURRENTLY IF NOT EXISTS sync_failures_market_datum_hash
  ON index_sync_failures ((body->>'datumHash'),last_failed_at)
  WHERE chain='cardano' AND pipeline='market' AND entity_type='market_datum' AND retryable AND resolved_at IS NULL;
