-- Selective original evidence only. No hot source payload is cleared here.
CREATE TABLE evidence_archive_batches (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 network text NOT NULL CHECK(network IN('mainnet','preprod','preview')),
 state text NOT NULL DEFAULT 'pending' CHECK(state IN('pending','failed','verified')),
 token bigint NOT NULL DEFAULT 0, lease_until timestamptz,
 attempts integer NOT NULL DEFAULT 0, failure_code text,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(), verified_at timestamptz
);
CREATE TABLE evidence_archive_manifests (
 sha256 text PRIMARY KEY CHECK(sha256 ~ '^[0-9a-f]{64}$'),
 body bytea NOT NULL CHECK(octet_length(body) BETWEEN 1 AND 262144),
 bucket text NOT NULL, pack_object text NOT NULL, pack_generation text NOT NULL,
 manifest_object text NOT NULL, manifest_generation text NOT NULL,
 compressed_bytes bigint NOT NULL CHECK(compressed_bytes>0),
 raw_bytes bigint NOT NULL CHECK(raw_bytes BETWEEN 1 AND 16777216),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 CHECK(encode(sha256(body),'hex')=sha256)
);
CREATE TABLE evidence_archive_records (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 network text NOT NULL CHECK(network IN('mainnet','preprod','preview')),
 kind text NOT NULL CHECK(kind IN('block','transaction','transaction-body','witness-set','auxiliary-data','datum')),
 hash text NOT NULL CHECK(hash ~ '^[0-9a-f]{64}$'),
 metadata jsonb NOT NULL, context jsonb NOT NULL,
 payload_sha256 text NOT NULL CHECK(payload_sha256 ~ '^[0-9a-f]{64}$'),
 payload_bytes integer NOT NULL CHECK(payload_bytes BETWEEN 1 AND 8000000),
 hot_payload bytea CHECK(hot_payload IS NULL OR octet_length(hot_payload) BETWEEN 1 AND 8000000),
 captured_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 manifest_sha256 text REFERENCES evidence_archive_manifests(sha256), locator jsonb,
 legacy_datum_hash text UNIQUE,
 UNIQUE(network,kind,hash),
 CHECK(hot_payload IS NULL OR encode(sha256(hot_payload),'hex')=payload_sha256),
 CHECK((manifest_sha256 IS NULL)=(locator IS NULL)),
 CHECK(hot_payload IS NOT NULL OR manifest_sha256 IS NOT NULL),
 CHECK(legacy_datum_hash IS NULL OR (kind='datum' AND legacy_datum_hash=hash))
);
CREATE TABLE evidence_archive_outbox (
 record_id bigint PRIMARY KEY REFERENCES evidence_archive_records(id),
 batch_id uuid REFERENCES evidence_archive_batches(id),
 state text NOT NULL DEFAULT 'pending' CHECK(state IN('pending','verified')),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
-- A datum preimage can legitimately occur at many retained outputs. Keep all
-- source/dependency observations in SQL while the first byte provenance remains
-- immutable. Non-datum original ledger positions must agree on every delivery.
CREATE TABLE evidence_archive_observations(
 record_id bigint NOT NULL REFERENCES evidence_archive_records(id),
 observation_sha256 text NOT NULL CHECK(observation_sha256 ~ '^[0-9a-f]{64}$'),
 metadata jsonb NOT NULL,context jsonb NOT NULL,
 PRIMARY KEY(record_id,observation_sha256)
);
CREATE INDEX evidence_archive_record_transaction ON evidence_archive_records(network,(context->>'transactionId'));
CREATE INDEX evidence_archive_observation_transaction ON evidence_archive_observations((context->>'transactionId'),record_id);
CREATE INDEX evidence_archive_outbox_pending ON evidence_archive_outbox(record_id) WHERE state='pending';
CREATE INDEX evidence_archive_batch_recovery ON evidence_archive_batches(created_at,id) WHERE state<>'verified';
CREATE INDEX evidence_archive_retention ON evidence_archive_records(id) WHERE hot_payload IS NOT NULL AND manifest_sha256 IS NOT NULL;
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
  GRANT SELECT,INSERT,UPDATE ON evidence_archive_records,evidence_archive_outbox,evidence_archive_batches,evidence_archive_manifests,evidence_archive_observations TO aggro_indexer;
  GRANT USAGE,SELECT ON SEQUENCE evidence_archive_records_id_seq TO aggro_indexer;
 END IF;
END $$;
