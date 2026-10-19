-- Keep summary collection proportional to relevant work. In particular, datum
-- summary states come from real gates; synthetic missing-gate nodes are always
-- unknown and cannot contribute to leased/delayed/outage counts.
CREATE OR REPLACE VIEW console_observe.pipeline_stage_summary AS
WITH history_jobs AS (
 SELECT CASE WHEN j.payload->>'kind'='chain-discover' THEN 'history' ELSE 'repair' END AS stage,
 CASE WHEN j.finished_at IS NULL AND j.locked_until>now() THEN 'leased'
 WHEN j.finished_at IS NULL AND j.attempts>=j.max_attempts THEN 'exhausted'
 WHEN j.finished_at IS NULL AND j.run_at>now() THEN 'delayed'
 WHEN j.finished_at IS NULL THEN 'ready'
 WHEN f.job_id IS NOT NULL AND f.resolved_at IS NULL AND (f.parked_at IS NOT NULL OR j.recovery_attempt>=3) THEN 'parked'
 WHEN f.job_id IS NOT NULL AND f.resolved_at IS NULL THEN 'retryable'
 WHEN f.job_id IS NOT NULL THEN 'resolved' ELSE 'complete' END AS state
 FROM public.indexer_jobs j LEFT JOIN public.queue_failures f ON f.job_id=j.id
 WHERE j.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item')
 AND j.payload->>'kind' IN ('chain-discover','chain-metadata-repair')
), datum_states AS (
 SELECT CASE WHEN d.lease_until>now() THEN 'leased' WHEN d.failure_kind='outage' THEN 'outage' WHEN d.next_remote_at>now() THEN 'delayed' ELSE 'ready' END AS state
 FROM public.datum_lookup_state d
)
SELECT j.stage,jsonb_build_object('ready',count(*) FILTER(WHERE j.state='ready'),'leased',count(*) FILTER(WHERE j.state='leased'),'delayed',count(*) FILTER(WHERE j.state='delayed'),'exhausted',count(*) FILTER(WHERE j.state='exhausted'),'retryable',count(*) FILTER(WHERE j.state='retryable'),'queueParked',count(*) FILTER(WHERE j.state='parked')) AS metrics
 FROM history_jobs j GROUP BY j.stage
UNION ALL
SELECT 'catalog',jsonb_build_object('policies',count(*),'complete',count(*) FILTER(WHERE state='complete'),'incomplete',count(*) FILTER(WHERE state<>'complete'),'parked',count(*) FILTER(WHERE state='parked'))
 FROM console_observe.pipeline_policies
UNION ALL
SELECT 'market',jsonb_build_object('venues',count(*)) FROM console_observe.pipeline_venues
UNION ALL
SELECT 'datum',jsonb_build_object('gates',count(*),'waitingJobs',(
 SELECT count(*) FROM public.indexer_jobs j
 WHERE j.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item')
 AND j.finished_at IS NULL AND j.waiting_datum_hash IS NOT NULL
 -- A live lease takes precedence over exhausted attempts in the queue state.
 AND (j.locked_until>now() OR j.attempts<j.max_attempts)
),'leased',count(*) FILTER(WHERE state='leased'),'delayed',count(*) FILTER(WHERE state='delayed'),'outage',count(*) FILTER(WHERE state='outage'))
 FROM datum_states
UNION ALL
SELECT 'resync',jsonb_build_object('targets',count(*),'complete',count(*) FILTER(WHERE target_slot IS NOT NULL AND created_slot>=target_slot AND spent_slot>=target_slot),'incomplete',count(*) FILTER(WHERE target_slot IS NULL OR created_slot IS NULL OR spent_slot IS NULL OR created_slot<target_slot OR spent_slot<target_slot))
 FROM console_observe.pipeline_resync;
