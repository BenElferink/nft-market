CREATE INDEX CONCURRENTLY IF NOT EXISTS indexer_jobs_datum_repair_hash
  ON indexer_jobs ((payload->'match'->>'datum_hash'),run_at)
  WHERE queue='market-indexer-item' AND finished_at IS NULL;
