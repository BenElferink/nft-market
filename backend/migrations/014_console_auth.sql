-- Authentication metadata is isolated from all operational tables.
CREATE SCHEMA console_auth;
REVOKE ALL ON SCHEMA console_auth FROM PUBLIC;
CREATE TABLE console_auth.sessions(
 token_hash text PRIMARY KEY CHECK(token_hash ~ '^[0-9a-f]{64}$'),
 credential_version text NOT NULL CHECK(credential_version ~ '^[0-9a-f]{64}$'),
 expires_at timestamptz NOT NULL
);
CREATE INDEX console_sessions_expiry ON console_auth.sessions(expires_at);
CREATE TABLE console_auth.attempts(
 client_hash text PRIMARY KEY CHECK(client_hash ~ '^[0-9a-f]{64}$'),
 window_start timestamptz NOT NULL,
 attempts integer NOT NULL CHECK(attempts BETWEEN 1 AND 8)
);
CREATE INDEX console_attempts_expiry ON console_auth.attempts(window_start);
REVOKE ALL ON ALL TABLES IN SCHEMA console_auth FROM PUBLIC;
CREATE FUNCTION console_auth.reconcile_grants() RETURNS void LANGUAGE plpgsql SECURITY INVOKER AS $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_console_web') THEN
  GRANT USAGE ON SCHEMA console_auth TO aggro_console_web;
  GRANT SELECT,INSERT,UPDATE,DELETE ON console_auth.sessions,console_auth.attempts TO aggro_console_web;
 END IF;
END $$;
REVOKE ALL ON FUNCTION console_auth.reconcile_grants() FROM PUBLIC;
SELECT console_auth.reconcile_grants();
