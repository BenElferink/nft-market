-- A bounded claim prevents concurrent KMS calls without holding a PostgreSQL
-- connection across network IO. Recovery reclaims expired, incomplete work.
ALTER TABLE fee_authorizations ADD COLUMN lease_token text;
ALTER TABLE fee_authorizations ADD COLUMN lease_until timestamptz;
CREATE UNIQUE INDEX fee_authorizations_quote ON fee_authorizations(quote_id);
