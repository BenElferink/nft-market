ALTER TABLE indexer_jobs ADD COLUMN recovery_attempt integer NOT NULL DEFAULT 0 CHECK (recovery_attempt BETWEEN 0 AND 3);
ALTER TABLE queue_failures ADD COLUMN parked_at timestamptz;
