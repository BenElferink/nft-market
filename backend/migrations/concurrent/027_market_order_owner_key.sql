CREATE INDEX CONCURRENTLY IF NOT EXISTS listings_market_owner_key ON listings ((body->>'marketOwnerKey'),listed_at_ms DESC,id) WHERE chain='cardano' AND body ? 'marketOwnerKey';
