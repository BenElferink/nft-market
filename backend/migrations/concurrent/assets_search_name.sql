CREATE INDEX CONCURRENTLY IF NOT EXISTS assets_search_name ON assets USING gin (name gin_trgm_ops) WHERE chain='cardano' AND quantity='1';
