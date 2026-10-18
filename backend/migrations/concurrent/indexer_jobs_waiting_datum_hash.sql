CREATE INDEX CONCURRENTLY IF NOT EXISTS indexer_jobs_waiting_datum_hash
  ON indexer_jobs (waiting_datum_hash,run_at)
  WHERE queue='market-indexer-item' AND finished_at IS NULL AND waiting_datum_hash IS NOT NULL;
