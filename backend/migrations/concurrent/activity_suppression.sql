CREATE INDEX CONCURRENTLY IF NOT EXISTS activity_suppression ON activity USING gin((body->'suppressListingIds'));
