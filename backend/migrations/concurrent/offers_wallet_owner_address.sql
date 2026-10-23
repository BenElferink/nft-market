CREATE INDEX CONCURRENTLY IF NOT EXISTS offers_wallet_owner_address ON offers ((body->>'offeror'),id) WHERE chain='cardano';
