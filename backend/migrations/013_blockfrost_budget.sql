-- One shared row per network: reservations survive restarts and replica changes.
CREATE TABLE blockfrost_budget (
  network text PRIMARY KEY CHECK (network IN ('mainnet','preprod','preview')),
  day date NOT NULL,
  day_calls integer NOT NULL CHECK (day_calls BETWEEN 0 AND 1000),
  minute timestamptz NOT NULL,
  minute_calls integer NOT NULL CHECK (minute_calls BETWEEN 0 AND 10)
);
REVOKE ALL ON blockfrost_budget FROM PUBLIC;
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_api') THEN
  GRANT SELECT,INSERT,UPDATE ON blockfrost_budget TO aggro_api;
 END IF;
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
  GRANT SELECT,INSERT,UPDATE ON blockfrost_budget TO aggro_indexer;
 END IF;
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_authorizer') THEN
  GRANT SELECT,INSERT,UPDATE ON blockfrost_budget TO aggro_authorizer;
 END IF;
END $$;
