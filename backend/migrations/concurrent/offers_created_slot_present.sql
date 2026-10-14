CREATE INDEX CONCURRENTLY IF NOT EXISTS offers_created_slot_present ON offers (chain, ((body->>'createdAtSlot')::bigint) DESC NULLS LAST, id DESC);
