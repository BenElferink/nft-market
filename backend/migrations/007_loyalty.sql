-- Program activation is an explicit operator decision. No historical credit is imported.
CREATE TABLE loyalty_programs (
 id text PRIMARY KEY CHECK(length(id) BETWEEN 1 AND 120), network text NOT NULL CHECK(network IN ('mainnet','preprod','preview')),
 activation_slot bigint NOT NULL CHECK(activation_slot>=0), activation_hash text NOT NULL CHECK(activation_hash ~ '^[0-9a-f]{64}$'),
 enabled boolean NOT NULL DEFAULT false, health text NOT NULL DEFAULT 'awaiting-activation' CHECK(health IN ('awaiting-activation','healthy','suspended')),
 stable_slot bigint NOT NULL DEFAULT 0, stable_hash text NOT NULL DEFAULT '', stable_updated_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(), UNIQUE(id,network)
);
CREATE UNIQUE INDEX loyalty_one_enabled_program ON loyalty_programs(network) WHERE enabled;
CREATE TABLE loyalty_challenges (
 id text PRIMARY KEY, network text NOT NULL, payment_address text NOT NULL, signing_address text NOT NULL,
 actor text NOT NULL, message text NOT NULL, expires_at timestamptz NOT NULL, consumed_at timestamptz
);
CREATE INDEX loyalty_challenges_expiry ON loyalty_challenges(expires_at);
CREATE TABLE loyalty_sessions (
 token_hash text PRIMARY KEY, network text NOT NULL, payment_address text NOT NULL, actor text NOT NULL,
 expires_at timestamptz NOT NULL
);
CREATE INDEX loyalty_sessions_expiry ON loyalty_sessions(expires_at);
CREATE TABLE loyalty_quotes (
 id text PRIMARY KEY, program_id text NOT NULL REFERENCES loyalty_programs(id), network text NOT NULL, release_id text NOT NULL,
 payment_address text NOT NULL, actor text NOT NULL, identity_verified boolean NOT NULL,
 action text NOT NULL, asset_count integer NOT NULL CHECK(asset_count BETWEEN 1 AND 10), operation_fingerprint text NOT NULL,
 confirmed_count bigint NOT NULL CHECK(confirmed_count>=0), tier integer NOT NULL CHECK(tier BETWEEN 0 AND 3), service_lovelace bigint NOT NULL CHECK(service_lovelace>0),
 expires_at timestamptz NOT NULL, expires_at_slot bigint NOT NULL, body_hash text CHECK(body_hash ~ '^[0-9a-f]{64}$'),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX loyalty_quotes_expiry ON loyalty_quotes(expires_at);
CREATE TABLE loyalty_candidates (
 network text NOT NULL, body_hash text NOT NULL CHECK(body_hash ~ '^[0-9a-f]{64}$'), program_id text NOT NULL REFERENCES loyalty_programs(id),
 quote_id text NOT NULL UNIQUE REFERENCES loyalty_quotes(id), actor text NOT NULL, identity_verified boolean NOT NULL,
 action text NOT NULL, expires_at_slot bigint NOT NULL, status text NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','confirmed','failed','invalidated')),
 stable_slot bigint, stable_hash text, created_at timestamptz NOT NULL DEFAULT clock_timestamp(), PRIMARY KEY(network,body_hash)
);
CREATE INDEX loyalty_candidates_actor ON loyalty_candidates(program_id,actor,status);
CREATE TABLE loyalty_credits (
 program_id text NOT NULL REFERENCES loyalty_programs(id), network text NOT NULL, body_hash text NOT NULL,
 actor text NOT NULL, slot bigint NOT NULL, block_hash text NOT NULL, PRIMARY KEY(program_id,network,body_hash),
 FOREIGN KEY(network,body_hash) REFERENCES loyalty_candidates(network,body_hash)
);
CREATE INDEX loyalty_credits_actor ON loyalty_credits(program_id,actor);
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_api') THEN
	GRANT SELECT ON chain_history_cursor TO aggro_api;
  GRANT SELECT ON loyalty_programs,loyalty_credits TO aggro_api;
  GRANT UPDATE(health) ON loyalty_programs TO aggro_api;
  GRANT SELECT,INSERT,UPDATE,DELETE ON loyalty_challenges,loyalty_sessions,loyalty_quotes,loyalty_candidates TO aggro_api;
 END IF;
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
  GRANT SELECT,UPDATE ON loyalty_programs,loyalty_candidates TO aggro_indexer;
  GRANT SELECT,INSERT,DELETE ON loyalty_credits TO aggro_indexer;
 END IF;
END $$;
