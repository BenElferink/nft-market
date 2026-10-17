-- Owner console reads. The cluster manifest owns CREATE ROLE aggro_console.
-- This migration only grants when that role already exists. Sample retention
-- is the only table the console may change. Queue rows and catalog rows stay
-- unchanged, and job state is not writable.
CREATE TABLE console_samples (
  sampled_at timestamptz PRIMARY KEY,
  cpu_millis bigint NOT NULL CHECK (cpu_millis >= 0),
  memory_bytes bigint NOT NULL CHECK (memory_bytes >= 0)
);
REVOKE ALL ON console_samples FROM PUBLIC;

-- Unresolved failures stay small. These partial indexes keep the console
-- counts inside the pooler's 20s statement timeout without scanning history.
CREATE INDEX queue_failures_unresolved_queue
  ON queue_failures (queue)
  WHERE resolved_at IS NULL;
CREATE INDEX sync_failures_unresolved_pipeline
  ON index_sync_failures (pipeline, policy_id)
  WHERE resolved_at IS NULL;

DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_console') THEN
  GRANT USAGE ON SCHEMA public TO aggro_console;
  GRANT SELECT ON
    block_cursors,
    chain_history_cursor,
    chain_metadata_repair,
    policy_shards,
    collections,
    discover_addresses,
    indexer_jobs,
    queue_failures,
    index_sync_failures,
    work_windows,
    window_completions
  TO aggro_console;
  GRANT SELECT, INSERT, DELETE ON console_samples TO aggro_console;
 END IF;
END $$;
