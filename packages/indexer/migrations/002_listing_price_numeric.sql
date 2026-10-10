-- Listing asks are lovelace, not approximate floats. Royalty bps stay in range.
ALTER TABLE listings
  ALTER COLUMN price_num TYPE numeric USING price_num::numeric;

DO $$
BEGIN
  ALTER TABLE collections
    ADD CONSTRAINT collections_royalty_bps_range
    CHECK (royalty_bps IS NULL OR (royalty_bps >= 0 AND royalty_bps <= 10000));
EXCEPTION
  WHEN duplicate_object THEN NULL;
END $$;
