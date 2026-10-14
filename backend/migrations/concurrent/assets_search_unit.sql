CREATE INDEX CONCURRENTLY IF NOT EXISTS assets_search_unit ON assets USING gin (unit gin_trgm_ops) WHERE chain='cardano' AND quantity='1';
