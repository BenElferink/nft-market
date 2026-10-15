CREATE INDEX CONCURRENTLY IF NOT EXISTS windows_completed_history ON work_windows(pipeline,completed_at,id) WHERE completed_at IS NOT NULL AND pending=0;
