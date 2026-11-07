-- Independent pre-optimization parent contract, adapted only to named fresh schemas.
CREATE TEMP VIEW original_pipeline_job_links AS
 SELECT j.*,
 CASE WHEN EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=j.window_id) THEN 'window'
 WHEN j.work_kind='chain-metadata-repair' THEN CASE WHEN EXISTS(SELECT FROM operations.chain_metadata_repair WHERE chain='cardano') THEN 'repair' ELSE 'stage' END
 WHEN j.work_kind='chain-discover' THEN CASE WHEN EXISTS(SELECT FROM operations.chain_history_cursor WHERE chain='cardano') THEN 'history' ELSE 'stage' END
 WHEN EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=j.policy_id) AND j.stage='catalog' THEN 'policy'
 WHEN j.work_kind='market-window' AND EXISTS(SELECT FROM console_observe.pipeline_streams s WHERE s.key=j.address AND s.aux=j.stream||COALESCE(':'||j.policy_id,'')) THEN 'stream'
 ELSE 'unlinked' END AS parent_kind,
 CASE WHEN EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=j.window_id) THEN j.window_id
 WHEN j.work_kind='chain-metadata-repair' THEN CASE WHEN EXISTS(SELECT FROM operations.chain_metadata_repair WHERE chain='cardano') THEN 'cardano' ELSE 'repair' END
 WHEN j.work_kind='chain-discover' THEN CASE WHEN EXISTS(SELECT FROM operations.chain_history_cursor WHERE chain='cardano') THEN 'cardano' ELSE 'history' END
 WHEN EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=j.policy_id) AND j.stage='catalog' THEN j.policy_id
 WHEN j.work_kind='market-window' AND EXISTS(SELECT FROM console_observe.pipeline_streams s WHERE s.key=j.address AND s.aux=j.stream||COALESCE(':'||j.policy_id,'')) THEN j.address ELSE j.stage END AS parent_key,
 CASE WHEN EXISTS(SELECT FROM console_observe.pipeline_windows w WHERE w.key=j.window_id) OR j.work_kind IN ('chain-metadata-repair','chain-discover') OR (j.stage='catalog' AND EXISTS(SELECT FROM console_observe.pipeline_policies p WHERE p.key=j.policy_id)) THEN ''
 WHEN j.work_kind='market-window' AND EXISTS(SELECT FROM console_observe.pipeline_streams s WHERE s.key=j.address AND s.aux=j.stream||COALESCE(':'||j.policy_id,'')) THEN j.stream||COALESCE(':'||j.policy_id,'') ELSE '' END AS parent_aux
 FROM console_observe.pipeline_jobs j;
