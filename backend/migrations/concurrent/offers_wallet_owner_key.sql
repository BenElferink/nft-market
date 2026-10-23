CREATE INDEX CONCURRENTLY IF NOT EXISTS offers_wallet_owner_key ON offers ((body->'marketOrder'->>'makerAuthority'),id) WHERE chain='cardano' AND body ? 'marketOrder';
