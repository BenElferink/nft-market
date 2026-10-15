CREATE INDEX CONCURRENTLY IF NOT EXISTS collections_search_policy ON collections USING gin (policy_id gin_trgm_ops) WHERE chain='cardano' AND COALESCE(nft_count,0)>0;
