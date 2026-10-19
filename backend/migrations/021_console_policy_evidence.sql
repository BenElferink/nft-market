-- Stored catalog aggregates are constant-cost policy evidence. They are not a
-- ledger-wide supply count, and collection update times do not date these counts.
CREATE VIEW console_observe.pipeline_policy_evidence AS
 SELECT policy_id AS key,asset_count AS asset_identities,nft_count AS nft_units,
 on_chain_asset_count AS asset_units,assets_complete AS catalog_complete
 FROM public.collections WHERE chain='cardano' AND policy_id ~ '^[0-9a-f]{56}$';

CREATE FUNCTION console_observe.reconcile_policy_evidence_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 IF EXISTS(SELECT FROM pg_catalog.pg_roles WHERE rolname='aggro_console_web') THEN
  GRANT SELECT ON console_observe.pipeline_policy_evidence TO aggro_console_web;
 END IF;
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_policy_evidence_grants() FROM PUBLIC;
CREATE OR REPLACE FUNCTION console_observe.reconcile_grants() RETURNS void
LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$ BEGIN
 PERFORM console_observe.reconcile_pipeline_grants();
 PERFORM console_observe.reconcile_diagnostic_grants();
 PERFORM console_observe.reconcile_hierarchy_grants();
 PERFORM console_observe.reconcile_unlinked_grants();
 PERFORM console_observe.reconcile_policy_evidence_grants();
END $$;
REVOKE ALL ON FUNCTION console_observe.reconcile_grants() FROM PUBLIC;
SELECT console_observe.reconcile_grants();
