CREATE INDEX CONCURRENTLY IF NOT EXISTS offers_created_slot ON offers (chain, ((body->>'createdAtSlot')::bigint) DESC, id DESC);
