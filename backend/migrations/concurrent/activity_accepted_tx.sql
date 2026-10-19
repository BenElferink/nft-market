CREATE INDEX CONCURRENTLY IF NOT EXISTS activity_accepted_tx ON activity(chain,(COALESCE(body->>'txHash','')),(COALESCE(unit,''))) WHERE kind='accept';
