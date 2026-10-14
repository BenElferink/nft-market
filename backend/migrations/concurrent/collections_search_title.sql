CREATE INDEX CONCURRENTLY IF NOT EXISTS collections_search_title ON collections USING gin (title gin_trgm_ops) WHERE chain='cardano' AND COALESCE(nft_count,0)>0;
