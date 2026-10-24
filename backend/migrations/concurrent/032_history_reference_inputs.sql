CREATE INDEX CONCURRENTLY IF NOT EXISTS evidence_archive_history_references ON chain_history_transactions USING gin(reference_inputs jsonb_path_ops) WHERE reference_inputs IS NOT NULL;
