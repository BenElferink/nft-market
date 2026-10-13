-- Fresh Aggro catalog. Initial indexes stay in the atomic bootstrap transaction.
-- Later indexes belong in migrations/concurrent and run after the schema commit.
-- Indexed columns are the query surface. `body` keeps the document the indexer
-- already reads and writes (traits, files, UTxO refs, CIP metadata).

CREATE TABLE IF NOT EXISTS schema_migrations (
  id text PRIMARY KEY,
  checksum text NOT NULL,
  applied_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS collections (
  chain text NOT NULL,
  policy_id text NOT NULL,
  title text NOT NULL DEFAULT '',
  description text NOT NULL DEFAULT '',
  logo text NOT NULL DEFAULT '',
  banner text NOT NULL DEFAULT '',
  socials jsonb NOT NULL DEFAULT '{}'::jsonb,
  owner_address text NOT NULL DEFAULT '',
  owner_stake_key text NOT NULL DEFAULT '',
  royalty_bps integer,
  title_owner_set boolean,
  media_owner_set boolean,
  cms_revision bigint NOT NULL DEFAULT 0,
  floor_lovelace text,
  best_bid_lovelace text,
  asset_count integer,
  nft_count integer,
  on_chain_asset_count integer,
  metadata_standard text,
  first_mint_at text,
  last_mint_at text,
  assets_complete boolean,
  catalog_epoch integer,
  last_synced_at text,
  sync_status text,
  catalog_etag text,
  catalog_cursor_slot bigint,
  policy_locked boolean,
  volume_lovelace text,
  catalog_retryable_errors integer,
  catalog_gap_parked boolean,
  catalog_window jsonb,
  updated_at bigint NOT NULL DEFAULT 0,
  body jsonb NOT NULL,
  PRIMARY KEY (chain, policy_id),
  CONSTRAINT collections_royalty_bps_range
    CHECK (royalty_bps IS NULL OR (royalty_bps >= 0 AND royalty_bps <= 10000))
);

CREATE INDEX IF NOT EXISTS collections_needing_sync
  ON collections (chain, policy_id)
  WHERE assets_complete = false;

CREATE INDEX IF NOT EXISTS collections_indexed_assets
  ON collections (chain, policy_id)
  WHERE on_chain_asset_count > 0;

CREATE INDEX IF NOT EXISTS collections_parked_gaps
  ON collections (chain, policy_id)
  WHERE catalog_gap_parked = true;

CREATE INDEX IF NOT EXISTS collections_complete_with_errors
  ON collections (chain)
  WHERE assets_complete = true AND catalog_retryable_errors > 0;

CREATE TABLE IF NOT EXISTS assets (
  chain text NOT NULL,
  unit text NOT NULL,
  policy_id text NOT NULL,
  asset_name text NOT NULL DEFAULT '',
  quantity text,
  complete boolean,
  fetched_at bigint NOT NULL DEFAULT 0,
  created_at_slot bigint,
  name text,
  collection_stem text NOT NULL DEFAULT '',
  image text,
  body jsonb NOT NULL,
  PRIMARY KEY (chain, unit)
);

CREATE INDEX IF NOT EXISTS assets_policy_fetched
  ON assets (chain, policy_id, fetched_at DESC);

CREATE INDEX IF NOT EXISTS assets_unit_prefix
  ON assets (chain, unit);

CREATE TABLE IF NOT EXISTS listings (
  chain text NOT NULL,
  id text NOT NULL,
  collection_policy_id text NOT NULL,
  unit text NOT NULL,
  seller text NOT NULL DEFAULT '',
  seller_stake text,
  price_num numeric NOT NULL DEFAULT 0,
  listed_at_ms bigint NOT NULL DEFAULT 0,
  needs_meta boolean NOT NULL DEFAULT false,
  run_id text NOT NULL DEFAULT '',
  body jsonb NOT NULL,
  PRIMARY KEY (chain, id)
);

CREATE INDEX IF NOT EXISTS listings_policy_listed
  ON listings (chain, collection_policy_id, listed_at_ms DESC);

CREATE INDEX IF NOT EXISTS listings_policy_price
  ON listings (chain, collection_policy_id, price_num);

CREATE INDEX IF NOT EXISTS listings_seller_listed
  ON listings (seller, listed_at_ms DESC);

CREATE INDEX IF NOT EXISTS listings_stake_listed
  ON listings (seller_stake, listed_at_ms DESC)
  WHERE seller_stake IS NOT NULL;

CREATE INDEX IF NOT EXISTS listings_needs_meta
  ON listings (chain, listed_at_ms DESC)
  WHERE needs_meta = true;

CREATE INDEX IF NOT EXISTS listings_chain_listed
  ON listings (chain, listed_at_ms DESC);

CREATE INDEX IF NOT EXISTS listings_chain_unit
  ON listings (chain, unit);

CREATE INDEX IF NOT EXISTS listings_chain_run
  ON listings (chain, run_id);

CREATE TABLE IF NOT EXISTS offers (
  chain text NOT NULL,
  id text NOT NULL,
  policy_id text NOT NULL,
  unit text NOT NULL DEFAULT '',
  kind text NOT NULL,
  run_id text NOT NULL DEFAULT '',
  amount_lovelace text NOT NULL DEFAULT '0',
  body jsonb NOT NULL,
  PRIMARY KEY (chain, id)
);

CREATE INDEX IF NOT EXISTS offers_chain_policy
  ON offers (chain, policy_id);

CREATE INDEX IF NOT EXISTS offers_chain_unit
  ON offers (chain, unit);

CREATE INDEX IF NOT EXISTS offers_chain_run
  ON offers (chain, run_id);

CREATE INDEX IF NOT EXISTS offers_chain_kind
  ON offers (chain, kind);

CREATE TABLE IF NOT EXISTS sales (
  chain text NOT NULL,
  id text NOT NULL,
  collection_policy_id text NOT NULL,
  unit text NOT NULL,
  sold_at_ms bigint NOT NULL DEFAULT 0,
  price_lovelace text NOT NULL DEFAULT '0',
  body jsonb NOT NULL,
  PRIMARY KEY (chain, id)
);

CREATE INDEX IF NOT EXISTS sales_policy_sold
  ON sales (chain, collection_policy_id, sold_at_ms DESC);

CREATE INDEX IF NOT EXISTS sales_unit_sold
  ON sales (chain, unit, sold_at_ms DESC);

CREATE INDEX IF NOT EXISTS sales_chain_sold
  ON sales (chain, sold_at_ms DESC);

CREATE TABLE IF NOT EXISTS activity (
  chain text NOT NULL,
  id text NOT NULL,
  policy_id text NOT NULL,
  unit text,
  at_ms bigint NOT NULL DEFAULT 0,
  kind text NOT NULL,
  body jsonb NOT NULL,
  PRIMARY KEY (chain, id)
);

CREATE INDEX IF NOT EXISTS activity_policy_at
  ON activity (chain, policy_id, at_ms DESC);

CREATE INDEX IF NOT EXISTS activity_chain_at
  ON activity (chain, at_ms DESC);

CREATE TABLE IF NOT EXISTS index_sync_failures (
  id text PRIMARY KEY,
  chain text NOT NULL,
  pipeline text NOT NULL,
  entity_type text NOT NULL,
  entity_key text NOT NULL,
  reason text NOT NULL,
  retryable boolean NOT NULL,
  attempts integer NOT NULL,
  first_failed_at bigint NOT NULL,
  last_failed_at bigint NOT NULL,
  resolved_at bigint,
  policy_id text,
  policy_shard smallint,
  venue_address text,
  body jsonb NOT NULL
);

CREATE INDEX IF NOT EXISTS sync_failures_retry
  ON index_sync_failures (chain, pipeline, retryable, last_failed_at);

CREATE INDEX IF NOT EXISTS sync_failures_entity
  ON index_sync_failures (chain, pipeline, retryable, entity_type, last_failed_at);

CREATE INDEX IF NOT EXISTS sync_failures_shard
  ON index_sync_failures (chain, pipeline, retryable, entity_type, policy_shard, last_failed_at);

CREATE INDEX IF NOT EXISTS sync_failures_policy
  ON index_sync_failures (chain, pipeline, entity_type, policy_id, retryable);

CREATE INDEX IF NOT EXISTS sync_failures_venue
  ON index_sync_failures (chain, pipeline, venue_address, retryable);

CREATE TABLE IF NOT EXISTS media (
  id text PRIMARY KEY,
  content_type text NOT NULL,
  object_key text,
  object_generation bigint,
  content_hash text,
  size_bytes bigint
);

CREATE TABLE IF NOT EXISTS pipeline_runs (
  chain text NOT NULL,
  pipeline text NOT NULL,
  body jsonb NOT NULL,
  PRIMARY KEY (chain, pipeline),
  CONSTRAINT pipeline_runs_kind CHECK (pipeline IN ('chain', 'market', 'legacy'))
);

CREATE TABLE IF NOT EXISTS block_cursors (
  chain text PRIMARY KEY,
  height integer NOT NULL,
  slot bigint NOT NULL,
  block_hash text NOT NULL,
  updated_at bigint NOT NULL
);

CREATE TABLE IF NOT EXISTS mint_discover (
  chain text PRIMARY KEY,
  body jsonb NOT NULL
);

CREATE TABLE IF NOT EXISTS index_cursors (
  chain text PRIMARY KEY,
  body jsonb NOT NULL
);

CREATE TABLE IF NOT EXISTS home_rollups (
  scope text PRIMARY KEY,
  body jsonb NOT NULL
);

CREATE TABLE IF NOT EXISTS policy_shards (
  chain text NOT NULL,
  shard smallint NOT NULL,
  after_policy text,
  lease_until bigint NOT NULL DEFAULT 0,
  idle_until bigint NOT NULL DEFAULT 0,
  current_policy text,
  PRIMARY KEY (chain, shard),
  CONSTRAINT policy_shards_shard CHECK (shard BETWEEN 0 AND 3)
);

CREATE TABLE IF NOT EXISTS discover_addresses (
  chain text NOT NULL,
  address text NOT NULL,
  body jsonb NOT NULL,
  PRIMARY KEY (chain, address)
);

-- Postgres queue. The public Go API enqueues through the internal pooler.
-- Workers lease with FOR UPDATE SKIP LOCKED on the in-cluster primary.
CREATE TABLE IF NOT EXISTS indexer_jobs (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  queue text NOT NULL,
  payload jsonb NOT NULL,
  idempotency_key text,
  run_at timestamptz NOT NULL DEFAULT now(),
  locked_until timestamptz,
  claim_token bigint NOT NULL DEFAULT 0,
  attempts integer NOT NULL DEFAULT 0,
  max_attempts integer NOT NULL DEFAULT 6,
  last_error text,
  created_at timestamptz NOT NULL DEFAULT now(),
  finished_at timestamptz
);

CREATE UNIQUE INDEX IF NOT EXISTS indexer_jobs_idempotency
  ON indexer_jobs (idempotency_key)
  WHERE idempotency_key IS NOT NULL AND finished_at IS NULL;

CREATE INDEX IF NOT EXISTS indexer_jobs_ready
  ON indexer_jobs (queue, run_at, id)
  WHERE finished_at IS NULL;

-- Later index changes use migrations/concurrent/*.sql after this transaction commits.
CREATE TABLE IF NOT EXISTS request_rate_limits (
  key text PRIMARY KEY,
  window_start bigint NOT NULL,
  hits bigint NOT NULL CHECK (hits > 0)
);
CREATE TABLE IF NOT EXISTS market_resync_windows (
  chain text NOT NULL,
  address text NOT NULL,
  policy_id text NOT NULL,
  body jsonb NOT NULL,
  PRIMARY KEY (chain, address, policy_id)
);

CREATE INDEX IF NOT EXISTS offers_best_amount ON offers (chain, policy_id, (amount_lovelace::numeric) DESC) WHERE amount_lovelace ~ '^[0-9]+$';
CREATE INDEX IF NOT EXISTS offers_created_slot ON offers (chain, ((body->>'createdAtSlot')::bigint) DESC, id DESC);

CREATE TABLE work_windows (
 id text PRIMARY KEY, pipeline text NOT NULL CHECK(pipeline IN ('chain','market')),
 entity_key text NOT NULL, epoch bigint NOT NULL DEFAULT 0, start_slot bigint NOT NULL,
 end_slot bigint NOT NULL, pending integer NOT NULL CHECK(pending >= 0), body jsonb NOT NULL,
 completed_at timestamptz
);
CREATE TABLE window_completions (
 window_id text NOT NULL REFERENCES work_windows(id), item_key text NOT NULL,
 PRIMARY KEY(window_id,item_key)
);
CREATE TABLE signed_write_receipts(id text PRIMARY KEY,created_at bigint NOT NULL);
CREATE INDEX signed_write_receipts_expiry ON signed_write_receipts(created_at);
CREATE UNIQUE INDEX media_content_identity ON media((split_part(object_key,'/',2)),(split_part(object_key,'/',3)),content_hash);
CREATE TABLE spent_market_outputs(outref text PRIMARY KEY,spend_tx text NOT NULL,spent_slot bigint NOT NULL);
CREATE TABLE queue_failures(job_id uuid PRIMARY KEY REFERENCES indexer_jobs(id),queue text NOT NULL,payload jsonb NOT NULL,idempotency_key text,failed_at timestamptz NOT NULL DEFAULT now(),resolved_at timestamptz);
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_api') THEN
  GRANT USAGE ON SCHEMA public TO aggro_api;
  GRANT SELECT ON collections,assets,listings,offers,sales,activity,home_rollups,media TO aggro_api;
  GRANT UPDATE(title,description,logo,banner,socials,title_owner_set,media_owner_set,body,updated_at,cms_revision,sync_status,assets_complete,catalog_epoch,catalog_cursor_slot,catalog_etag,catalog_retryable_errors,catalog_window,catalog_gap_parked) ON collections TO aggro_api;
  GRANT INSERT,UPDATE,DELETE ON media,request_rate_limits,indexer_jobs,index_sync_failures TO aggro_api;
  GRANT SELECT,INSERT,DELETE ON signed_write_receipts TO aggro_api;
  GRANT SELECT ON request_rate_limits,indexer_jobs,index_sync_failures TO aggro_api;
  GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO aggro_api;
 END IF;
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
  GRANT USAGE ON SCHEMA public TO aggro_indexer;
  GRANT SELECT,INSERT,UPDATE,DELETE ON collections,assets,listings,offers,sales,activity,index_sync_failures,pipeline_runs,block_cursors,mint_discover,index_cursors,home_rollups,policy_shards,discover_addresses,indexer_jobs,market_resync_windows,work_windows,window_completions,queue_failures,spent_market_outputs TO aggro_indexer;
  GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO aggro_indexer;
 END IF;
END $$;
