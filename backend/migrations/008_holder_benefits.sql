-- Preserve counters and candidates. Zero is a legitimate authenticated fee.
ALTER TABLE loyalty_quotes DROP CONSTRAINT loyalty_quotes_service_lovelace_check;
ALTER TABLE loyalty_quotes ADD CONSTRAINT loyalty_quotes_service_lovelace_check CHECK(service_lovelace>=0);
ALTER TABLE loyalty_quotes ADD COLUMN holder_snapshot jsonb NOT NULL DEFAULT '{}';
ALTER TABLE loyalty_quotes ADD COLUMN benefits_config_version text NOT NULL DEFAULT '';
ALTER TABLE loyalty_quotes ADD COLUMN revoked_at timestamptz;
CREATE TABLE loyalty_payment_challenges (
 id text PRIMARY KEY, network text NOT NULL, session_hash text NOT NULL REFERENCES loyalty_sessions(token_hash),
 actor text NOT NULL, active_payment_address text NOT NULL, holding_address text NOT NULL, message text NOT NULL,
 expires_at timestamptz NOT NULL, consumed_at timestamptz
);
CREATE INDEX loyalty_payment_challenges_expiry ON loyalty_payment_challenges(expires_at);
CREATE TABLE loyalty_payment_receipts (
 id text PRIMARY KEY, network text NOT NULL, session_hash text NOT NULL REFERENCES loyalty_sessions(token_hash), actor text NOT NULL,
 active_payment_address text NOT NULL, holding_address text NOT NULL, payment_key_hash text NOT NULL,
 expires_at timestamptz NOT NULL, UNIQUE(network,session_hash,active_payment_address,holding_address)
);
CREATE INDEX loyalty_payment_receipts_expiry ON loyalty_payment_receipts(expires_at);
CREATE TABLE fee_authorizations (
 network text NOT NULL, body_hash text NOT NULL CHECK(body_hash ~ '^[0-9a-f]{64}$'), quote_id text NOT NULL REFERENCES loyalty_quotes(id),
 state text NOT NULL CHECK(state IN ('pending','authorized','submitted')), wallet_cbor text NOT NULL,
 signed_cbor text, authorization_witness text, created_at timestamptz NOT NULL DEFAULT clock_timestamp(), updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(network,body_hash)
);
-- API may only fail closed. SECURITY DEFINER has a fixed search path and no
-- caller-controlled SQL, and cannot reactivate or alter program health otherwise.
CREATE FUNCTION suspend_loyalty_program(target_network text) RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
 UPDATE public.loyalty_programs SET health='suspended' WHERE network=target_network AND enabled
$$;
REVOKE ALL ON FUNCTION suspend_loyalty_program(text) FROM PUBLIC;
CREATE FUNCTION lock_loyalty_program(target_network text) RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
 SELECT id FROM public.loyalty_programs WHERE network=target_network AND enabled FOR SHARE
$$;
REVOKE ALL ON FUNCTION lock_loyalty_program(text) FROM PUBLIC;
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_api') THEN
  REVOKE ALL ON loyalty_challenges,loyalty_sessions,loyalty_quotes,loyalty_candidates,loyalty_payment_challenges,loyalty_payment_receipts,fee_authorizations FROM aggro_api;
  REVOKE UPDATE(health) ON loyalty_programs FROM aggro_api;
  GRANT EXECUTE ON FUNCTION suspend_loyalty_program(text) TO aggro_api;
 END IF;
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_authorizer') THEN
  GRANT USAGE ON SCHEMA public TO aggro_authorizer;
  GRANT EXECUTE ON FUNCTION lock_loyalty_program(text) TO aggro_authorizer;
  GRANT SELECT ON loyalty_programs,loyalty_credits,chain_history_cursor,chain_history_assets,collections,listings,spent_market_outputs TO aggro_authorizer;
  GRANT SELECT,INSERT,UPDATE,DELETE ON loyalty_challenges,loyalty_sessions,loyalty_quotes,loyalty_candidates,loyalty_payment_challenges,loyalty_payment_receipts,fee_authorizations TO aggro_authorizer;
  GRANT EXECUTE ON FUNCTION suspend_loyalty_program(text) TO aggro_authorizer;
 END IF;
END $$;
