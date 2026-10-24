-- One authoritative chain source across process/revision overlap. Keep the row
-- after release so a replacement can never reuse an earlier fencing token.
CREATE TABLE worker_leases (
 name text PRIMARY KEY,
 owner text NOT NULL,
 fence bigint NOT NULL CHECK (fence > 0),
 lease_until timestamptz NOT NULL
);

-- Private snapshots for the bounded capacity controller. These contain no
-- provider configuration, credentials, payloads or user identifiers.
CREATE TABLE worker_processes (
 process_id text PRIMARY KEY,
 network text NOT NULL,
 observed_at timestamptz NOT NULL,
 metrics jsonb NOT NULL
);
CREATE INDEX worker_processes_observed ON worker_processes(observed_at,process_id);

DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
  GRANT SELECT,INSERT,UPDATE ON worker_leases TO aggro_indexer;
  GRANT SELECT,INSERT,UPDATE,DELETE ON worker_processes TO aggro_indexer;
 END IF;
END $$;
