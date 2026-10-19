-- Operator-only binding, run by console-migrate after additive migrations/grants.
-- Runtime roles never receive pg_read_all_stats or membership in this owner role.
BEGIN;
DO $$ BEGIN
 IF to_regprocedure('console_observe.database_diagnostics()') IS NULL OR to_regprocedure('console_observe.database_activity()') IS NULL THEN
  RAISE EXCEPTION 'Apply console diagnostic migrations before binding';
 END IF;
 IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_console_diagnostics') THEN
  CREATE ROLE aggro_console_diagnostics NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS INHERIT;
 END IF;
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_console_diagnostics' AND (rolcanlogin OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls OR NOT rolinherit)) THEN
  RAISE EXCEPTION 'Diagnostic owner role has unexpected privileges';
 END IF;
 IF EXISTS(SELECT FROM pg_auth_members m JOIN pg_roles parent ON parent.oid=m.roleid JOIN pg_roles member ON member.oid=m.member WHERE member.rolname='aggro_console_diagnostics' AND parent.rolname<>'pg_read_all_stats') THEN
  RAISE EXCEPTION 'Diagnostic owner role has unexpected memberships';
 END IF;
 IF pg_has_role('aggro_console_web','aggro_console_diagnostics','MEMBER') OR pg_has_role('aggro_console_collector','aggro_console_diagnostics','MEMBER') THEN
  RAISE EXCEPTION 'Runtime role must not inherit diagnostic owner privileges';
 END IF;
END $$;
GRANT pg_read_all_stats TO aggro_console_diagnostics;
DO $$ BEGIN
 IF NOT pg_has_role('aggro_console_diagnostics','pg_read_all_stats','USAGE') THEN
  RAISE EXCEPTION 'Diagnostic owner must inherit statistics privileges';
 END IF;
END $$;
GRANT USAGE,CREATE ON SCHEMA console_observe TO aggro_console_diagnostics;
ALTER FUNCTION console_observe.database_diagnostics() OWNER TO aggro_console_diagnostics;
ALTER FUNCTION console_observe.database_activity() OWNER TO aggro_console_diagnostics;
REVOKE CREATE ON SCHEMA console_observe FROM aggro_console_diagnostics;
REVOKE ALL ON FUNCTION console_observe.database_diagnostics(),console_observe.database_activity() FROM PUBLIC,aggro_console_web;
GRANT EXECUTE ON FUNCTION console_observe.database_diagnostics(),console_observe.database_activity() TO aggro_console_collector;
COMMIT;
