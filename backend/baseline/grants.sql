-- Capability groups contain no credentials. ProvisionGroups creates and checks
-- these NOLOGIN groups; the platform binds one login to one reviewed group.
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
REVOKE ALL ON SCHEMA catalogue,application,operations,authorizer,console_auth,console_observe FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA catalogue,application,operations,authorizer,console_auth,console_observe FROM PUBLIC;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA catalogue,application,operations,authorizer,console_auth,console_observe FROM PUBLIC;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA catalogue,application,operations,authorizer,console_auth,console_observe FROM PUBLIC;
ALTER DEFAULT PRIVILEGES IN SCHEMA catalogue,application,operations,authorizer,console_auth,console_observe REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;

GRANT USAGE ON SCHEMA catalogue,application TO aggro_render_api;
GRANT SELECT ON ALL TABLES IN SCHEMA catalogue TO aggro_render_api;
GRANT SELECT ON application.media,application.loyalty_programs,application.loyalty_credits TO aggro_render_api;
GRANT SELECT,INSERT,UPDATE,DELETE ON application.media,application.request_rate_limits TO aggro_render_api;
GRANT SELECT,INSERT,DELETE ON application.signed_write_receipts TO aggro_render_api;
GRANT UPDATE(title,description,logo,banner,socials,title_owner_set,media_owner_set,body,updated_at,cms_revision) ON catalogue.collections TO aggro_render_api;
GRANT EXECUTE ON FUNCTION application.suspend_loyalty_program(text) TO aggro_render_api;
GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA catalogue TO aggro_render_api;

GRANT USAGE ON SCHEMA catalogue,application,operations,authorizer,console_observe TO aggro_render_broker;
GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA catalogue TO aggro_render_broker;
GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA operations TO aggro_render_broker;
REVOKE ALL ON operations.database_identity,operations.platform_change_fence,operations.platform_change_recoveries,operations.operator_archive_readers,operations.backup_runs,operations.backup_object_versions FROM aggro_render_broker;
-- Admission/recovery state changes only through the approved definer functions.
REVOKE ALL ON operations.provider_admission_ports,operations.provider_admission_waiters,operations.provider_session_recoveries,operations.provider_session_recovery_episodes,operations.provider_session_recovery_attempts FROM aggro_render_broker;
GRANT SELECT ON operations.platform_change_fence TO aggro_render_broker;
GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA catalogue,operations TO aggro_render_broker;
GRANT SELECT ON application.loyalty_programs,application.loyalty_credits,authorizer.loyalty_candidates TO aggro_render_broker;
GRANT UPDATE(health,stable_slot,stable_hash,stable_updated_at) ON application.loyalty_programs TO aggro_render_broker;
GRANT UPDATE(status,stable_slot,stable_hash) ON authorizer.loyalty_candidates TO aggro_render_broker;
GRANT INSERT,DELETE ON application.loyalty_credits TO aggro_render_broker;
GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA catalogue TO aggro_render_broker;
GRANT EXECUTE ON FUNCTION application.suspend_loyalty_program(text) TO aggro_render_broker;
GRANT EXECUTE ON FUNCTION operations.provider_request_reserve(text,text,text,smallint,integer),operations.provider_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer),operations.provider_ogmios_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer),operations.provider_ogmios_session_outcome(text,text,text,text,bigint,text),operations.provider_admission_record(text,text,text,text,integer),operations.provider_admission_cooldown(text,text,text,integer),operations.provider_admission_metrics(),operations.provider_session_recovery_metrics() TO aggro_render_broker;
GRANT EXECUTE ON FUNCTION operations.accepted_datum_pending(text,text),operations.evidence_archive_operational_receipt(jsonb),operations.evidence_archive_pinned(bigint) TO aggro_render_broker;
GRANT SELECT ON ALL TABLES IN SCHEMA console_observe TO aggro_render_broker;
GRANT INSERT,UPDATE,DELETE ON console_observe.snapshots,console_observe.history,console_observe.sql_observer TO aggro_render_broker;
GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA console_observe TO aggro_render_broker;

GRANT USAGE ON SCHEMA authorizer,application,catalogue,operations TO aggro_render_authorizer;
GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA authorizer TO aggro_render_authorizer;
GRANT SELECT ON application.loyalty_programs,application.loyalty_credits,catalogue.collections,catalogue.listings,catalogue.chain_history_assets,catalogue.spent_market_outputs,operations.chain_history_cursor TO aggro_render_authorizer;
GRANT EXECUTE ON FUNCTION application.lock_loyalty_program(text),application.suspend_loyalty_program(text) TO aggro_render_authorizer;

GRANT USAGE ON SCHEMA console_auth,console_observe TO aggro_render_console;
GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA console_auth TO aggro_render_console;
GRANT SELECT ON ALL TABLES IN SCHEMA console_observe TO aggro_render_console;
GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA console_observe TO aggro_render_console;

-- Whole-database dumps need every schema, including private authorization state.
-- This separate identity has read authority, no signing or operational DML.
GRANT USAGE ON SCHEMA catalogue,application,operations,authorizer,console_auth,console_observe TO aggro_render_backup;
GRANT SELECT ON ALL TABLES IN SCHEMA catalogue,application,operations,authorizer,console_auth,console_observe TO aggro_render_backup;
GRANT SELECT ON ALL SEQUENCES IN SCHEMA catalogue,application,operations,authorizer,console_auth,console_observe TO aggro_render_backup;
GRANT INSERT,UPDATE ON operations.backup_runs TO aggro_render_backup;
GRANT INSERT ON operations.backup_object_versions TO aggro_render_backup;
-- Retention evidence cannot be fabricated by the ingestion process.
REVOKE INSERT,UPDATE,DELETE ON operations.evidence_archive_backups,operations.evidence_archive_backup_manifests,operations.evidence_archive_restore_proofs FROM aggro_render_broker;
-- Each role can read the immutable baseline receipt for startup admission only.
GRANT USAGE ON SCHEMA operations TO aggro_render_api,aggro_render_authorizer,aggro_render_console;
GRANT SELECT ON operations.database_identity TO aggro_render_api,aggro_render_broker,aggro_render_authorizer,aggro_render_console;
-- Native application identities cannot create schemas or temporary objects.
DO $$ BEGIN
 EXECUTE format('REVOKE CREATE,TEMP ON DATABASE %I FROM PUBLIC',current_database());
END $$;
REVOKE ALL ON FUNCTION operations.provision_runtime_login(text,text,integer,text) FROM PUBLIC;
-- Existing signed collection resync persists its receipt, generation changes
-- and two idempotent jobs atomically. It receives no job claim/update authority.
GRANT SELECT ON operations.chain_history_cursor,operations.home_rollups,operations.index_sync_failures TO aggro_render_api;
GRANT UPDATE(catalog_epoch,catalog_cursor_slot,catalog_window,catalog_etag,catalog_gap_parked,catalog_retryable_errors,assets_complete,sync_status) ON catalogue.collections TO aggro_render_api;
GRANT UPDATE(resolved_at,retryable) ON operations.index_sync_failures TO aggro_render_api;
GRANT INSERT(queue,payload,idempotency_key,run_at) ON operations.indexer_jobs TO aggro_render_api;
GRANT SELECT(idempotency_key,finished_at) ON operations.indexer_jobs TO aggro_render_api;
