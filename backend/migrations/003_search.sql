-- pg_trgm is trusted and can be installed by the database-owning migrator.
-- Indexes are created separately, outside the migration transaction.
CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA public;
