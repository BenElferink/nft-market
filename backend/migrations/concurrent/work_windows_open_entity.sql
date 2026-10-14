CREATE INDEX CONCURRENTLY IF NOT EXISTS work_windows_open_entity ON work_windows(pipeline,entity_key,epoch) WHERE completed_at IS NULL;
