-- A shared, durable gate for missing datum preimages. A worker reserves a
-- short lease before provider I/O; confirmed misses advance the next probe.
CREATE TABLE datum_lookup_state (
  hash text PRIMARY KEY,
  misses integer NOT NULL DEFAULT 0 CHECK (misses >= 0),
  next_remote_at timestamptz NOT NULL DEFAULT '-infinity',
  lease_until timestamptz,
  lease_token bigint NOT NULL DEFAULT 0,
  failure_kind text CHECK (failure_kind IN ('missing','outage')),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CHECK (hash ~ '^[0-9a-f]{64}$')
);

DO $$ BEGIN
  IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
    GRANT SELECT,INSERT,UPDATE,DELETE ON datum_lookup_state TO aggro_indexer;
  END IF;
END $$;

ALTER TABLE indexer_jobs ADD COLUMN waiting_datum_hash text CHECK (waiting_datum_hash IS NULL OR waiting_datum_hash ~ '^[0-9a-f]{64}$');
