-- One SQL diagnostic observer per database. This metadata cannot mutate business state.
CREATE TABLE console_observe.sql_observer (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 owner text NOT NULL CHECK(octet_length(owner)=64),
 fence bigint NOT NULL CHECK(fence>0),
 lease_until timestamptz NOT NULL,
 pipeline_due timestamptz NOT NULL DEFAULT clock_timestamp(),
 database_due timestamptz NOT NULL DEFAULT clock_timestamp(),
 activity_due timestamptz NOT NULL DEFAULT clock_timestamp(),
 history_due timestamptz NOT NULL DEFAULT clock_timestamp(),
 cleanup_due timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON console_observe.sql_observer FROM PUBLIC;

-- Preserve late-created-role reconciliation without granting the web role lease access.
ALTER FUNCTION console_observe.reconcile_grants() RENAME TO reconcile_pre_periodic_grants;
CREATE FUNCTION console_observe.reconcile_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER AS $$ BEGIN
 PERFORM console_observe.reconcile_pre_periodic_grants();
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_console_collector') THEN
  GRANT SELECT,INSERT,UPDATE ON console_observe.sql_observer TO aggro_console_collector;
 END IF;
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_grants() FROM PUBLIC;
SELECT console_observe.reconcile_grants();
