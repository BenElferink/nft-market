-- Fence every legacy chain writer before applying this migration. The target
-- must cover all history accepted by the decoder that omitted detailed JSON.
ALTER TABLE chain_history_assets ADD COLUMN metadata_positions jsonb NOT NULL DEFAULT '{}';
CREATE TABLE chain_metadata_repair (
 chain text PRIMARY KEY CHECK(chain='cardano'),
 target_height bigint NOT NULL, target_slot bigint NOT NULL,
 target_hash text NOT NULL, watch_hash text NOT NULL,
 height bigint NOT NULL DEFAULT -1, slot bigint NOT NULL DEFAULT 0,
 block_hash text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT 'scanning' CHECK(state IN ('scanning','projecting','complete')),
 projected_unit text NOT NULL DEFAULT '',
 started_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(), completed_at timestamptz
);
INSERT INTO chain_metadata_repair(chain,target_height,target_slot,target_hash,watch_hash)
 SELECT chain,height,slot,block_hash,watch_hash FROM chain_history_cursor WHERE chain='cardano';
-- This is a projection gate, not a canonical interpretation verdict.
UPDATE assets SET complete=false,body=body||'{"complete":false}'::jsonb
 WHERE chain='cardano' AND EXISTS(SELECT FROM chain_metadata_repair);
UPDATE collections SET assets_complete=false,body=body||'{"assetsComplete":false}'::jsonb
 WHERE chain='cardano' AND EXISTS(SELECT FROM chain_metadata_repair);
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
  GRANT SELECT,INSERT,UPDATE,DELETE ON chain_metadata_repair TO aggro_indexer;
 END IF;
END $$;
