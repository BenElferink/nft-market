CREATE INDEX CONCURRENTLY IF NOT EXISTS sales_page_order ON sales(chain,sold_at_ms DESC,id);
