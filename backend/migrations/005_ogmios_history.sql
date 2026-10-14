-- Independent coverage: existing discovery cursors do not establish output history.
CREATE TABLE chain_history_cursor (
 chain text PRIMARY KEY, height bigint NOT NULL, slot bigint NOT NULL,
 block_hash text NOT NULL, watch_hash text NOT NULL, covered_slot bigint NOT NULL, started_at timestamptz NOT NULL DEFAULT clock_timestamp(), updated_at bigint NOT NULL
);
CREATE TABLE chain_history_outputs (
 outref text PRIMARY KEY, transaction_id text NOT NULL, output_index integer NOT NULL,
 address text NOT NULL, created_slot bigint NOT NULL, spent_slot bigint,
 spend_tx text, units text[] NOT NULL, body jsonb NOT NULL
);
CREATE INDEX chain_history_address_created ON chain_history_outputs(address,created_slot,outref);
CREATE INDEX chain_history_address_spent ON chain_history_outputs(address,spent_slot,outref) WHERE spent_slot IS NOT NULL;
CREATE INDEX chain_history_live_units ON chain_history_outputs USING gin(units) WHERE spent_slot IS NULL;
CREATE INDEX chain_history_datum_hash ON chain_history_outputs ((body->>'datum_hash'));
CREATE TABLE chain_history_transactions (
 transaction_id text PRIMARY KEY, slot bigint NOT NULL, outputs jsonb NOT NULL
);
CREATE TABLE chain_history_assets (
 unit text PRIMARY KEY, policy_id text NOT NULL, quantity numeric NOT NULL CHECK(quantity>=0),
 first_slot bigint NOT NULL, updated_slot bigint NOT NULL, metadata jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX chain_history_policy_units ON chain_history_assets(policy_id,unit);
CREATE TABLE chain_history_datums (hash text PRIMARY KEY, cbor text NOT NULL);
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
  GRANT SELECT,INSERT,UPDATE,DELETE ON chain_history_cursor,chain_history_outputs,chain_history_transactions,chain_history_assets,chain_history_datums TO aggro_indexer;
 END IF;
END $$;
-- Existing provider-derived rows are retained while the independent prefix is
-- rebuilt, but their old discovery cursor cannot advertise catalog completeness.
UPDATE collections SET assets_complete=false,body=body||'{"assetsComplete":false}'::jsonb
 WHERE chain='cardano';
