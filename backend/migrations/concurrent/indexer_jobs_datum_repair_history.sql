CREATE INDEX CONCURRENTLY IF NOT EXISTS indexer_jobs_datum_repair_history
  ON indexer_jobs (idempotency_key,created_at DESC)
  WHERE queue='market-indexer-item' AND idempotency_key LIKE 'market-datum:%';
