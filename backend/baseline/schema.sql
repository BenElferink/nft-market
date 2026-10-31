-- Fresh PostgreSQL18 domain baseline. Final object definitions replace the old
-- migration chain; no old application rows or historical migration IDs are used.
-- Schemas and all executable objects are owned by the restricted migration login.
-- Qualified dependencies are fixed. Function paths contain only owner-created
-- schemas and put pg_temp last; runtime groups cannot CREATE in these schemas.
SET LOCAL check_function_bodies = false;
CREATE SCHEMA application;

CREATE SCHEMA authorizer;

CREATE SCHEMA catalogue;

CREATE SCHEMA console_auth;

CREATE SCHEMA console_observe;

CREATE SCHEMA operations;

CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA public;

CREATE FUNCTION application.lock_loyalty_program(target_network text) RETURNS void
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 SELECT id FROM application.loyalty_programs WHERE network=target_network AND enabled FOR SHARE
$$;

CREATE FUNCTION application.suspend_loyalty_program(target_network text) RETURNS void
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 UPDATE application.loyalty_programs SET health='suspended' WHERE network=target_network AND enabled
$$;

CREATE FUNCTION catalogue.maintain_activity_members() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
BEGIN
 IF TG_OP='TRUNCATE' THEN DELETE FROM catalogue.activity_members; RETURN NULL; END IF;
 IF TG_OP<>'INSERT' THEN DELETE FROM catalogue.activity_members WHERE chain=OLD.chain AND activity_id=OLD.id; END IF;
 IF TG_OP<>'DELETE' THEN
  INSERT INTO catalogue.activity_members
   SELECT NEW.chain,NEW.id,m.* FROM catalogue.market_manifest_members(NEW.body->'marketOrder') m
   UNION ALL
   SELECT NEW.chain,NEW.id,'traded',-1,a->>'unit',left(a->>'unit',56),a->>'quantity'
   FROM jsonb_array_elements(CASE WHEN jsonb_typeof(NEW.body->'members')='array' THEN NEW.body->'members' ELSE '[]'::jsonb END) a;
 END IF;
 RETURN NULL;
END;
$$;

CREATE FUNCTION catalogue.maintain_market_order_members() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
BEGIN
 IF TG_OP='TRUNCATE' THEN
  DELETE FROM catalogue.market_order_members WHERE document_kind=TG_TABLE_NAME;
  RETURN NULL;
 END IF;
 IF TG_OP<>'INSERT' THEN
  DELETE FROM catalogue.market_order_members WHERE chain=OLD.chain AND document_kind=TG_TABLE_NAME AND document_id=OLD.id;
 END IF;
 IF TG_OP<>'DELETE' AND jsonb_typeof(NEW.body->'marketOrder')='object' THEN
  INSERT INTO catalogue.market_order_members
   SELECT NEW.chain,TG_TABLE_NAME,NEW.id,NEW.body->'marketOrder'->>'orderId',m.*
   FROM catalogue.market_manifest_members(NEW.body->'marketOrder') m;
 END IF;
 RETURN NULL;
END;
$$;

CREATE FUNCTION catalogue.maintain_market_volume() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
DECLARE old_chain text; old_policy text; old_amount numeric := 0;
        new_chain text; new_policy text; new_amount numeric := 0;
        change record;
BEGIN
  IF TG_OP='TRUNCATE' THEN
    DELETE FROM catalogue.market_volume_totals;
    RETURN NULL;
  END IF;
  IF TG_OP<>'INSERT' THEN
    old_chain := OLD.chain; old_policy := OLD.collection_policy_id;
    old_amount := OLD.price_lovelace::numeric;
  END IF;
  IF TG_OP<>'DELETE' THEN
    new_chain := NEW.chain; new_policy := NEW.collection_policy_id;
    new_amount := NEW.price_lovelace::numeric;
  END IF;
  -- Sorting both identities also bounds lock ordering for a corrected sale
  -- moving between policies; zero-delta redeliveries don't lock totals.
  FOR change IN
    SELECT chain,policy,sum(delta) AS delta FROM (
      VALUES (old_chain,old_policy,-old_amount),(new_chain,new_policy,new_amount)
    ) AS changes(chain,policy,delta) WHERE chain IS NOT NULL
    GROUP BY chain,policy HAVING sum(delta)<>0 ORDER BY chain,policy
  LOOP
    INSERT INTO catalogue.market_volume_totals(chain,policy_id,volume_lovelace)
      VALUES(change.chain,change.policy,change.delta)
    ON CONFLICT(chain,policy_id) DO UPDATE
      SET volume_lovelace=market_volume_totals.volume_lovelace+EXCLUDED.volume_lovelace;
  END LOOP;
  RETURN NULL;
END;
$$;

CREATE FUNCTION catalogue.maintain_sale_members() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
BEGIN
 IF TG_OP='TRUNCATE' THEN DELETE FROM catalogue.sale_members; RETURN NULL; END IF;
 IF TG_OP<>'INSERT' THEN DELETE FROM catalogue.sale_members WHERE chain=OLD.chain AND sale_id=OLD.id; END IF;
 IF TG_OP<>'DELETE' THEN
  INSERT INTO catalogue.sale_members
   SELECT NEW.chain,NEW.id,a->>'unit',left(a->>'unit',56),a->>'quantity'
   FROM jsonb_array_elements(CASE WHEN jsonb_typeof(NEW.body->'members')='array' THEN NEW.body->'members' ELSE '[]'::jsonb END) a;
 END IF;
 RETURN NULL;
END;
$$;

CREATE FUNCTION catalogue.market_manifest_members(manifest jsonb) RETURNS TABLE(role text, payout_index integer, unit text, policy_id text, quantity text)
    LANGUAGE sql IMMUTABLE
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 SELECT 'offered',-1,a->>'unit',left(a->>'unit',56),a->>'quantity'
 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(manifest->'offered')='array' THEN manifest->'offered' ELSE '[]'::jsonb END) a
 UNION ALL
 SELECT 'requested',(p->>'payoutIndex')::integer,a->>'unit',left(a->>'unit',56),a->>'quantity'
 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(manifest->'obligations')='array' THEN manifest->'obligations' ELSE '[]'::jsonb END) p
 CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(p->'exact'->'assets')='array' THEN p->'exact'->'assets' ELSE '[]'::jsonb END) a
 UNION ALL
 SELECT 'requested-policy',(p->>'payoutIndex')::integer,'',a->>'policyId',a->>'quantity'
 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(manifest->'obligations')='array' THEN manifest->'obligations' ELSE '[]'::jsonb END) p
 CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(p->'wildcards')='array' THEN p->'wildcards' ELSE '[]'::jsonb END) a;
$$;

CREATE FUNCTION catalogue.market_order_price_scope(doc jsonb) RETURNS jsonb
    LANGUAGE sql STABLE
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 SELECT CASE WHEN jsonb_typeof(doc->'marketOrder')='object'
  THEN doc||jsonb_build_object('priceScope',CASE WHEN catalogue.market_order_scalar_nft_price(doc) THEN 'asset' ELSE 'order' END)
  ELSE doc END;
$$;

CREATE FUNCTION catalogue.market_order_scalar_nft_price(doc jsonb) RETURNS boolean
    LANGUAGE plpgsql STABLE
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE m jsonb:=doc->'marketOrder'; s jsonb; original_assets jsonb; offered jsonb;
 p jsonb; a jsonb; w jsonb; rows jsonb; exact_assets jsonb; wildcards jsonb;
 target text:=''; wildcard_policy text:=''; native_count numeric:=0; wildcard_count numeric:=0;
 ada numeric:=0; price numeric; original_ada numeric; target_is_source boolean:=false;
 members jsonb; member_unit text;
BEGIN
 IF jsonb_typeof(m) IS DISTINCT FROM 'object' OR m->>'version' IS DISTINCT FROM '1' OR m->>'network' IS DISTINCT FROM 'mainnet'
  OR COALESCE(doc->>'recoveryOnly','false')='true' OR doc ? 'nativePrice'
  OR doc ? 'priceAssets' OR doc ? 'amountAssets' THEN RETURN false; END IF;
 s:=m->'source';
 IF jsonb_typeof(s) IS DISTINCT FROM 'object' OR COALESCE(s->>'address','')=''
  OR COALESCE(s->>'datumHash','') !~ '^[a-f0-9]{64}$'
  OR COALESCE(s#>>'{ref,txHash}','') !~ '^[a-f0-9]{64}$'
  OR COALESCE(s#>>'{ref,index}','') !~ '^[0-9]{1,5}$' THEN RETURN false; END IF;
 IF (s#>>'{ref,index}')::numeric>65535 OR COALESCE(m->>'profile','') !~ '^[a-z][a-z0-9-]{0,63}$'
  OR m->>'orderId' IS DISTINCT FROM (m->>'profile')||':'||(s#>>'{ref,txHash}')||'#'||(s#>>'{ref,index}')
  OR COALESCE(s#>>'{value,lovelace}','') !~ '^[1-9][0-9]{0,19}$'
  OR COALESCE(doc->>'priceLovelace',doc->>'amountLovelace','') !~ '^[1-9][0-9]{0,23}$' THEN RETURN false; END IF;
 original_ada:=(s#>>'{value,lovelace}')::numeric;
 price:=COALESCE(doc->>'priceLovelace',doc->>'amountLovelace')::numeric;
 IF original_ada>18446744073709551615 OR price>4722366482869645213440 THEN RETURN false; END IF;
 original_assets:=COALESCE(s#>'{value,assets}','[]'::jsonb); offered:=m->'offered'; rows:=m->'obligations';
 IF jsonb_typeof(original_assets) IS DISTINCT FROM 'array' OR jsonb_typeof(offered) IS DISTINCT FROM 'array'
  OR jsonb_typeof(rows) IS DISTINCT FROM 'array' THEN RETURN false; END IF;
 IF jsonb_array_length(original_assets)>256 OR jsonb_array_length(offered)>1
  OR jsonb_array_length(rows)<1 OR jsonb_array_length(rows)>80 THEN RETURN false; END IF;
 FOR a IN SELECT value FROM jsonb_array_elements(original_assets) LOOP
  IF COALESCE(a->>'unit','') !~ '^[a-f0-9]{56}([a-f0-9]{2}){0,32}$'
   OR COALESCE(a->>'quantity','') !~ '^[1-9][0-9]{0,19}$' THEN RETURN false; END IF;
  IF (a->>'quantity')::numeric>18446744073709551615 THEN RETURN false; END IF;
 END LOOP;
 IF jsonb_array_length(offered)=1 THEN
  target:=offered->0->>'unit';
  IF COALESCE(target,'') !~ '^[a-f0-9]{56}([a-f0-9]{2}){0,32}$' OR offered->0->>'quantity' IS DISTINCT FROM '1' THEN RETURN false; END IF;
  SELECT EXISTS(SELECT FROM jsonb_array_elements(original_assets) AS original(value) WHERE original.value->>'unit'=target AND original.value->>'quantity'='1') INTO target_is_source;
  IF NOT target_is_source THEN RETURN false; END IF;
 ELSE
  IF jsonb_array_length(original_assets)<>0 OR price<>original_ada THEN RETURN false; END IF;
 END IF;
 FOR p IN SELECT value FROM jsonb_array_elements(rows) LOOP
  IF COALESCE(p#>>'{exact,lovelace}','') !~ '^(0|[1-9][0-9]{0,23})$' THEN RETURN false; END IF;
  ada:=ada+(p#>>'{exact,lovelace}')::numeric;
  exact_assets:=COALESCE(p#>'{exact,assets}','[]'::jsonb);wildcards:=COALESCE(p->'wildcards','[]'::jsonb);
  IF jsonb_typeof(exact_assets) IS DISTINCT FROM 'array' OR jsonb_typeof(wildcards) IS DISTINCT FROM 'array' THEN RETURN false; END IF;
  IF jsonb_array_length(exact_assets)>256 OR jsonb_array_length(wildcards)>256 THEN RETURN false; END IF;
  FOR a IN SELECT value FROM jsonb_array_elements(exact_assets) LOOP
   IF jsonb_array_length(offered)<>0 OR COALESCE(a->>'unit','') !~ '^[a-f0-9]{56}([a-f0-9]{2}){0,32}$'
    OR a->>'quantity' IS DISTINCT FROM '1' OR target<>'' AND target<>a->>'unit' THEN RETURN false; END IF;
   target:=a->>'unit';native_count:=native_count+1;
  END LOOP;
  FOR w IN SELECT value FROM jsonb_array_elements(wildcards) LOOP
   IF jsonb_array_length(offered)<>0 OR COALESCE(w->>'policyId','') !~ '^[a-f0-9]{56}$'
    OR w->>'quantity' IS DISTINCT FROM '1' OR wildcard_policy<>'' AND wildcard_policy<>w->>'policyId' THEN RETURN false; END IF;
   wildcard_policy:=w->>'policyId';wildcard_count:=wildcard_count+1;
  END LOOP;
 END LOOP;
 IF jsonb_array_length(offered)=1 THEN
  IF ada<>price THEN RETURN false; END IF;
 ELSIF native_count+wildcard_count<>1 OR ada>=price THEN RETURN false;
 END IF;
 -- A settlement must prove the actual one traded member as well as its request.
 members:=doc->'members';
 IF members IS NOT NULL THEN
  IF jsonb_typeof(members) IS DISTINCT FROM 'array' THEN RETURN false; END IF;
  IF jsonb_array_length(members)<>1 OR members->0->>'quantity' IS DISTINCT FROM '1' THEN RETURN false; END IF;
  member_unit:=members->0->>'unit';
  IF target<>'' AND member_unit IS DISTINCT FROM target OR wildcard_policy<>'' AND left(member_unit,56) IS DISTINCT FROM wildcard_policy THEN RETURN false; END IF;
  target:=member_unit;wildcard_policy:='';
 END IF;
 RETURN EXISTS(SELECT FROM catalogue.assets catalog WHERE catalog.chain='cardano' AND catalog.quantity='1'
  AND ((target<>'' AND catalog.unit=target) OR (wildcard_policy<>'' AND catalog.policy_id=wildcard_policy))
  AND left(lower(catalog.asset_name),8) NOT IN ('000643b0','0014df10','001bc280'));
END;
$_$;

CREATE FUNCTION console_observe.database_activity() RETURNS jsonb
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
DECLARE result jsonb; full_stats boolean;
BEGIN
 -- The fresh baseline owner projects only fixed sanitized fields. Runtime
 -- identities gain EXECUTE, never membership in a native statistics role.
 IF NOT EXISTS(SELECT 1 FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database()
   AND pg_catalog.pg_get_userbyid(datdba)=current_user) THEN
  RAISE insufficient_privilege USING MESSAGE='Console diagnostics require the baseline database owner';
 END IF;
 full_stats := pg_catalog.pg_has_role(current_user,'pg_read_all_stats','USAGE');
 WITH
 activity AS MATERIALIZED(
  SELECT a.pid,a.backend_start,a.usename,a.backend_type,a.state,a.wait_event_type,a.wait_event,
   a.xact_start,a.query_start,a.state_change,
   (SELECT min(l.waitstart) FROM pg_catalog.pg_locks l WHERE l.pid=a.pid AND NOT l.granted) AS wait_started_at,
   pg_catalog.pg_blocking_pids(a.pid) AS blockers
  FROM pg_catalog.pg_stat_activity a
  WHERE a.datname=pg_catalog.current_database() AND a.pid<>pg_catalog.pg_backend_pid()
 ),
 session_page AS MATERIALIZED(
  SELECT pid::text||':'||backend_start::text AS key,pid,backend_start AS "backendStart",usename AS role,
   backend_type AS "backendType",state,wait_event_type AS "waitEventType",wait_event AS "waitEvent",
   CASE WHEN xact_start IS NOT NULL THEN GREATEST(0,EXTRACT(epoch FROM pg_catalog.statement_timestamp()-xact_start)) END AS "transactionAgeSeconds",
   CASE WHEN state='active' AND query_start IS NOT NULL THEN GREATEST(0,EXTRACT(epoch FROM pg_catalog.statement_timestamp()-query_start)) END AS "queryAgeSeconds",
   CASE WHEN state_change IS NOT NULL THEN GREATEST(0,EXTRACT(epoch FROM pg_catalog.statement_timestamp()-state_change)) END AS "stateAgeSeconds"
  FROM activity ORDER BY cardinality(blockers)>0 DESC,xact_start NULLS LAST,pid LIMIT 100
 ),
 lock_page AS MATERIALIZED(
  SELECT l.pid,a.backend_start AS "backendStart",l.locktype AS "lockType",l.mode,l.granted,
   CASE WHEN n.nspname IN ('catalogue','application','operations','authorizer','console_auth','console_observe') THEN n.nspname||'.'||c.relname END AS "relationKey",l.waitstart AS "waitStartedAt"
  FROM pg_catalog.pg_locks l JOIN activity a ON a.pid=l.pid
  LEFT JOIN pg_catalog.pg_class c ON c.oid=l.relation AND l.database=(SELECT oid FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database())
  LEFT JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
  ORDER BY l.granted,l.waitstart NULLS LAST,l.pid,l.locktype,l.mode LIMIT 100
 ),
 edges AS MATERIALIZED(
  SELECT a.pid AS "blockedPid",a.backend_start AS "blockedBackendStart",b.pid AS "blockerPid",
   ba.backend_start AS "blockerBackendStart",
   CASE WHEN b.pid=0 THEN 'prepared_transaction' ELSE 'backend' END AS "blockerKind",
   CASE WHEN a.wait_started_at IS NOT NULL THEN GREATEST(0,EXTRACT(epoch FROM pg_catalog.statement_timestamp()-a.wait_started_at)) END AS "waitSeconds"
  FROM activity a CROSS JOIN LATERAL pg_catalog.unnest(a.blockers) b(pid)
  LEFT JOIN pg_catalog.pg_stat_activity ba ON ba.pid=b.pid
  ORDER BY a.pid,b.pid LIMIT 100
 )
 SELECT pg_catalog.jsonb_build_object(
  'summary',pg_catalog.jsonb_build_object('connections',(SELECT count(*) FROM activity),
   'active',CASE WHEN full_stats AND pg_catalog.current_setting('track_activities')::boolean THEN (SELECT count(*) FROM activity WHERE state='active') END,'idle',CASE WHEN full_stats AND pg_catalog.current_setting('track_activities')::boolean THEN (SELECT count(*) FROM activity WHERE state='idle') END,
   'idleInTransaction',CASE WHEN full_stats AND pg_catalog.current_setting('track_activities')::boolean THEN (SELECT count(*) FROM activity WHERE state IN ('idle in transaction','idle in transaction (aborted)')) END,
   'waiting',CASE WHEN full_stats THEN (SELECT count(*) FROM activity WHERE wait_event_type IS NOT NULL) END,
   'blocked',(SELECT count(*) FROM activity WHERE cardinality(blockers)>0),
   'maxConnections',pg_catalog.current_setting('max_connections')::integer,
   'oldestTransactionAgeSeconds',(SELECT CASE WHEN full_stats AND min(xact_start) IS NOT NULL THEN GREATEST(0,EXTRACT(epoch FROM pg_catalog.statement_timestamp()-min(xact_start))) END FROM activity)),
  'sessions',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(s) ORDER BY s.pid) FROM session_page s),'[]'::jsonb),
  'locks',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(l)) FROM lock_page l),'[]'::jsonb),
  'blockingEdges',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(e) ORDER BY e."blockedPid",e."blockerPid") FROM edges e),'[]'::jsonb),
  'truncated',(SELECT count(*)>100 FROM activity)
   OR (SELECT count(*)>100 FROM pg_catalog.pg_locks l JOIN activity a ON a.pid=l.pid)
   OR (SELECT COALESCE(sum(cardinality(blockers)),0)>100 FROM activity),
  'capability',pg_catalog.jsonb_build_object(
   'status',CASE WHEN full_stats AND pg_catalog.current_setting('track_activities')::boolean THEN 'available' ELSE 'partial' END,
   'reason',CASE WHEN full_stats AND pg_catalog.current_setting('track_activities')::boolean THEN '' WHEN NOT full_stats THEN 'Native owner lacks full session statistics; restricted activity and age fields remain unknown' ELSE 'track_activities is disabled; session activity and age fields are unavailable' END,
   'fullSessionVisibility',full_stats,'trackActivities',pg_catalog.current_setting('track_activities')::boolean)
 ) INTO result;
 RETURN result;
END $$;

CREATE FUNCTION console_observe.database_diagnostics() RETURNS jsonb
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
DECLARE result jsonb; full_stats boolean;
BEGIN
 -- The fresh baseline owner projects only fixed sanitized fields. Runtime
 -- identities gain EXECUTE, never membership in a native statistics role.
 IF NOT EXISTS(SELECT 1 FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database()
   AND pg_catalog.pg_get_userbyid(datdba)=current_user) THEN
  RAISE insufficient_privilege USING MESSAGE='Console diagnostics require the baseline database owner';
 END IF;
 full_stats := pg_catalog.pg_has_role(current_user,'pg_read_all_stats','USAGE');
 WITH
 settings AS MATERIALIZED (
  SELECT pg_catalog.current_setting('track_io_timing')::boolean AS io,
   pg_catalog.current_setting('track_wal_io_timing')::boolean AS wal_io
 ),
 tables AS MATERIALIZED (
  SELECT s.schemaname||'.'||s.relname AS key,s.schemaname,s.relname,
   pg_catalog.pg_total_relation_size(s.relid) AS "totalBytes",
   pg_catalog.pg_relation_size(s.relid) AS "tableBytes",
   pg_catalog.pg_indexes_size(s.relid) AS "indexBytes",
   CASE WHEN c.reltoastrelid=0 THEN 0 ELSE pg_catalog.pg_total_relation_size(c.reltoastrelid) END AS "toastBytes",
   s.n_live_tup AS "estimatedLiveRows",s.n_dead_tup AS "estimatedDeadRows",
   s.seq_scan AS "sequentialScans",s.seq_tup_read AS "sequentialRowsRead",
   s.idx_scan AS "indexScans",s.idx_tup_fetch AS "indexRowsFetched",
   s.n_tup_ins AS inserts,s.n_tup_upd AS updates,s.n_tup_del AS deletes,s.n_tup_hot_upd AS "hotUpdates",
   s.n_mod_since_analyze AS "modifiedSinceAnalyze",s.n_ins_since_vacuum AS "insertsSinceVacuum",
   s.last_vacuum AS "lastVacuum",s.last_autovacuum AS "lastAutovacuum",
   s.last_analyze AS "lastAnalyze",s.last_autoanalyze AS "lastAutoanalyze",
   s.vacuum_count AS "vacuumCount",s.autovacuum_count AS "autovacuumCount",
   s.analyze_count AS "analyzeCount",s.autoanalyze_count AS "autoanalyzeCount",
   CASE WHEN c.relfrozenxid<>'0'::pg_catalog.xid THEN pg_catalog.age(c.relfrozenxid) END AS "xidAge"
  FROM pg_catalog.pg_stat_user_tables s JOIN pg_catalog.pg_class c ON c.oid=s.relid
  WHERE s.schemaname IN ('catalogue','application','operations','authorizer','console_auth','console_observe')
 ),
 indexes AS MATERIALIZED (
  SELECT s.schemaname||'.'||s.indexrelname AS key,s.schemaname||'.'||s.relname AS "tableKey",
   s.schemaname,s.relname,s.indexrelname,pg_catalog.pg_relation_size(s.indexrelid) AS bytes,
   s.idx_scan AS scans,s.idx_tup_read AS "tuplesRead",s.idx_tup_fetch AS "tuplesFetched",
   i.indisvalid AS valid,i.indisready AS ready,i.indisunique AS unique,i.indisprimary AS primary
  FROM pg_catalog.pg_stat_user_indexes s JOIN pg_catalog.pg_index i ON i.indexrelid=s.indexrelid
  WHERE s.schemaname IN ('catalogue','application','operations','authorizer','console_auth','console_observe')
 ),
 table_page AS MATERIALIZED(SELECT * FROM tables ORDER BY "totalBytes" DESC,key LIMIT 100),
 index_page AS MATERIALIZED(SELECT * FROM indexes ORDER BY bytes DESC,key LIMIT 100),
 vacuum_page AS MATERIALIZED(
  SELECT v.pid,a.backend_start AS "backendStart",n.nspname||'.'||c.relname AS key,v.phase,
   v.heap_blks_total AS "heapBlocksTotal",v.heap_blks_scanned AS "heapBlocksScanned",
   v.heap_blks_vacuumed AS "heapBlocksVacuumed",v.index_vacuum_count AS "indexVacuumCount",
   v.max_dead_tuple_bytes AS "maxDeadTupleBytes",v.dead_tuple_bytes AS "deadTupleBytes",
   v.num_dead_item_ids AS "deadItemIds"
  FROM pg_catalog.pg_stat_progress_vacuum v JOIN pg_catalog.pg_class c ON c.oid=v.relid
  JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
  LEFT JOIN pg_catalog.pg_stat_activity a ON a.pid=v.pid
  WHERE v.datid=(SELECT oid FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database())
   AND n.nspname IN ('catalogue','application','operations','authorizer','console_auth','console_observe') ORDER BY v.pid LIMIT 100
 ),
 analyze_page AS MATERIALIZED(
  SELECT v.pid,a.backend_start AS "backendStart",n.nspname||'.'||c.relname AS key,v.phase,
   v.sample_blks_total AS "sampleBlocksTotal",v.sample_blks_scanned AS "sampleBlocksScanned",
   v.ext_stats_total AS "extendedStatsTotal",v.ext_stats_computed AS "extendedStatsComputed",
   v.child_tables_total AS "childTablesTotal",v.child_tables_done AS "childTablesDone"
  FROM pg_catalog.pg_stat_progress_analyze v JOIN pg_catalog.pg_class c ON c.oid=v.relid
  JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
  LEFT JOIN pg_catalog.pg_stat_activity a ON a.pid=v.pid
  WHERE v.datid=(SELECT oid FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database())
   AND n.nspname IN ('catalogue','application','operations','authorizer','console_auth','console_observe') ORDER BY v.pid LIMIT 100
 ),
 replication AS MATERIALIZED(
  SELECT r.pid,a.backend_start AS "backendStart",r.state,r.sync_state AS "syncState",
   r.sent_lsn AS "sentLsn",r.write_lsn AS "writeLsn",r.flush_lsn AS "flushLsn",r.replay_lsn AS "replayLsn",
   EXTRACT(epoch FROM r.write_lag) AS "writeLagSeconds",
   EXTRACT(epoch FROM r.flush_lag) AS "flushLagSeconds",
   EXTRACT(epoch FROM r.replay_lag) AS "replayLagSeconds"
  FROM pg_catalog.pg_stat_replication r LEFT JOIN pg_catalog.pg_stat_activity a ON a.pid=r.pid
  ORDER BY r.pid LIMIT 100
 ),
 slots AS MATERIALIZED(
  SELECT slot_type AS "slotType",active,restart_lsn AS "restartLsn",confirmed_flush_lsn AS "confirmedFlushLsn",
   wal_status AS "walStatus",safe_wal_size AS "safeWalBytes"
  FROM pg_catalog.pg_replication_slots
  WHERE database IS NULL OR database=pg_catalog.current_database()
  ORDER BY slot_type,active,restart_lsn LIMIT 100
 ),
 -- Reserve ten entries for each kind so table totals cannot displace indexes.
 top_relations AS MATERIALIZED(
  SELECT * FROM (
   SELECT key,'table'::text AS kind,"totalBytes" AS bytes,"sequentialScans"+COALESCE("indexScans",0) AS scans
   FROM tables ORDER BY "totalBytes" DESC,key LIMIT 10
  ) ranked_tables
  UNION ALL
  SELECT * FROM (
   SELECT key,'index'::text AS kind,bytes,scans
   FROM indexes ORDER BY bytes DESC,key LIMIT 10
  ) ranked_indexes
 )
 SELECT pg_catalog.jsonb_build_object(
  'database',d.datname,'logicalBytes',pg_catalog.pg_database_size(d.datid),'connections',d.numbackends,
  'transactionsCommitted',d.xact_commit,'transactionsRolledBack',d.xact_rollback,
  'blocksRead',d.blks_read,'blocksHit',d.blks_hit,'deadlocks',d.deadlocks,'temporaryBytes',d.temp_bytes,
  'statsResetAt',d.stats_reset,'tuplesReturned',d.tup_returned,'tuplesFetched',d.tup_fetched,
  'tuplesInserted',d.tup_inserted,'tuplesUpdated',d.tup_updated,'tuplesDeleted',d.tup_deleted,
  'blocksReadMs',CASE WHEN settings.io THEN d.blk_read_time END,
  'blockWriteMs',CASE WHEN settings.io THEN d.blk_write_time END,
  'tables',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(t) ORDER BY t."totalBytes" DESC,t.key) FROM table_page t),'[]'::jsonb),
  'storage',pg_catalog.jsonb_build_object(
   'tables',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(t) ORDER BY t."totalBytes" DESC,t.key) FROM table_page t),'[]'::jsonb),
   'indexes',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(i) ORDER BY i.bytes DESC,i.key) FROM index_page i),'[]'::jsonb),
   'topRelations',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(t) ORDER BY t.bytes DESC,t.key) FROM top_relations t),'[]'::jsonb),
   'coverage',pg_catalog.jsonb_build_object('tablesTotal',(SELECT count(*) FROM tables),'tablesReturned',(SELECT count(*) FROM table_page),
    'indexesTotal',(SELECT count(*) FROM indexes),'indexesReturned',(SELECT count(*) FROM index_page),
    'truncated',(SELECT count(*)>100 FROM tables) OR (SELECT count(*)>100 FROM indexes))),
  'maintenance',pg_catalog.jsonb_build_object(
   'status',CASE WHEN full_stats THEN 'ok' ELSE 'partial' END,
   'reason',CASE WHEN full_stats THEN '' ELSE 'Native owner lacks full session statistics; vacuum and analyze progress coverage is incomplete' END,
   'progressVersion',18,'progressVisibility',CASE WHEN full_stats THEN 'complete' ELSE 'partial' END,
   'tables',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(t) ORDER BY t."totalBytes" DESC,t.key) FROM table_page t),'[]'::jsonb),
   'vacuumProgress',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(v) ORDER BY v.pid) FROM vacuum_page v),'[]'::jsonb),
   'analyzeProgress',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(v) ORDER BY v.pid) FROM analyze_page v),'[]'::jsonb),
   'databaseXidAge',(SELECT pg_catalog.age(datfrozenxid) FROM pg_catalog.pg_database WHERE datname=pg_catalog.current_database()),
   'autovacuumFreezeMaxAge',pg_catalog.current_setting('autovacuum_freeze_max_age')::bigint,
   'truncated',(SELECT count(*)>100 FROM tables)
    OR (SELECT count(*)>100 FROM pg_catalog.pg_stat_progress_vacuum WHERE datid=d.datid)
    OR (SELECT count(*)>100 FROM pg_catalog.pg_stat_progress_analyze WHERE datid=d.datid)),
  'durability',pg_catalog.jsonb_build_object(
   'status',CASE WHEN full_stats THEN 'ok' ELSE 'partial' END,
   'reason',CASE WHEN full_stats THEN '' ELSE 'Native owner lacks full session statistics; replication state and lag may be unavailable' END,
   'replicationVisibility',CASE WHEN full_stats THEN 'complete' ELSE 'partial' END,
   'wal',(SELECT pg_catalog.jsonb_build_object('records',wal_records,'fullPageImages',wal_fpi,'bytes',wal_bytes,
    'buffersFull',wal_buffers_full,
    'writes',(SELECT sum(writes) FROM pg_catalog.pg_stat_io WHERE object='wal'),
    'syncs',(SELECT sum(fsyncs) FROM pg_catalog.pg_stat_io WHERE object='wal'),
    'writeMs',CASE WHEN settings.wal_io THEN (SELECT sum(write_time) FROM pg_catalog.pg_stat_io WHERE object='wal') END,
    'syncMs',CASE WHEN settings.wal_io THEN (SELECT sum(fsync_time) FROM pg_catalog.pg_stat_io WHERE object='wal') END,
    'ioCoverage','Cluster-wide WAL I/O across backend types; reset times belong to each backend/object/context row',
    'ioStatsResetAt',(SELECT max(stats_reset) FROM pg_catalog.pg_stat_io WHERE object='wal'),
    'statsResetAt',stats_reset) FROM pg_catalog.pg_stat_wal),
   'archiver',(SELECT pg_catalog.jsonb_build_object('archivedCount',archived_count,'failedCount',failed_count,
    'lastArchivedAt',last_archived_time,'lastFailedAt',last_failed_time,'statsResetAt',stats_reset) FROM pg_catalog.pg_stat_archiver),
   'replication',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(r) ORDER BY r.pid) FROM replication r),'[]'::jsonb),
   'replicationSlots',COALESCE((SELECT pg_catalog.jsonb_agg(pg_catalog.to_jsonb(s)) FROM slots s),'[]'::jsonb),
   'truncated',(SELECT count(*)>100 FROM pg_catalog.pg_stat_replication)
    OR (SELECT count(*)>100 FROM pg_catalog.pg_replication_slots WHERE database IS NULL OR database=pg_catalog.current_database())),
  'capabilities',pg_catalog.jsonb_build_object('status',CASE WHEN full_stats THEN 'ok' ELSE 'partial' END,
   'reason',CASE WHEN full_stats THEN '' ELSE 'Native owner lacks full session statistics; restricted fields remain unknown' END,'fullSessionVisibility',full_stats,'activity',CASE WHEN full_stats AND pg_catalog.current_setting('track_activities')::boolean THEN 'available' ELSE 'partial' END,'trackIoTiming',settings.io,
   'trackWalIoTiming',settings.wal_io,'ioTimingReason',CASE WHEN settings.io THEN '' ELSE 'track_io_timing is disabled' END,
   'walTimingReason',CASE WHEN settings.wal_io THEN '' ELSE 'track_wal_io_timing is disabled' END,
   'statementStatistics','unsupported','archiveMode',pg_catalog.current_setting('archive_mode'),
   'walLevel',pg_catalog.current_setting('wal_level'),'inRecovery',pg_catalog.pg_is_in_recovery(),
   'trackActivities',pg_catalog.current_setting('track_activities')::boolean,
   'trackCounts',pg_catalog.current_setting('track_counts')::boolean,'autovacuum',pg_catalog.current_setting('autovacuum')::boolean)
 ) INTO result FROM pg_catalog.pg_stat_database d CROSS JOIN settings WHERE d.datname=pg_catalog.current_database();
 RETURN result;
END $$;

CREATE FUNCTION console_observe.runtime_archive_pending() RETURNS jsonb
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 SELECT jsonb_build_object('pendingObserved',count(*),'truncated',count(*)>100,
 'coverage','First 101 pending records; no complete archive count is inferred')
 FROM(SELECT 1 FROM operations.evidence_archive_outbox WHERE state='pending' ORDER BY record_id LIMIT 101)p
$$;

CREATE FUNCTION console_observe.runtime_provider_metrics() RETURNS SETOF jsonb
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 SELECT to_jsonb(m) FROM operations.provider_admission_metrics() m
$$;

CREATE FUNCTION console_observe.runtime_provider_recovery() RETURNS jsonb
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 WITH sampled AS MATERIALIZED (
  SELECT id,CASE WHEN network IN('mainnet','preprod','preview') THEN network ELSE 'unknown' END AS network,
   state,attempts,next_retry_at,created_at,updated_at,escalated_at,resolved_at
  FROM operations.provider_session_recovery_episodes
  ORDER BY (resolved_at IS NULL) DESC,updated_at DESC,id DESC LIMIT 101
 ), selected AS MATERIALIZED (
  SELECT * FROM sampled ORDER BY (resolved_at IS NULL) DESC,updated_at DESC,id DESC LIMIT 100
 ), summaries AS (
  SELECT network,count(*) FILTER(WHERE resolved_at IS NULL) AS open_episodes,
   count(*) FILTER(WHERE state='connecting') AS connecting,
   count(*) FILTER(WHERE state='retrying') AS retrying,
   count(*) FILTER(WHERE resolved_at IS NULL AND escalated_at IS NOT NULL) AS escalated,
   count(*) FILTER(WHERE resolved_at IS NOT NULL) AS resolved,
   sum(attempts)::text AS attempts
  FROM selected GROUP BY network
 ), detail AS MATERIALIZED (
  SELECT * FROM selected ORDER BY (resolved_at IS NULL) DESC,updated_at DESC,id DESC LIMIT 20
 ), documents AS (
  SELECT e.id,e.resolved_at,e.updated_at,
   jsonb_build_object('id',e.id::text,'network',e.network,'provider','ogmios','state',e.state,
    'attempts',e.attempts::text,'createdAt',e.created_at,'updatedAt',e.updated_at,
    'nextRetryAt',CASE WHEN e.resolved_at IS NULL AND e.state<>'connecting' AND e.next_retry_at>'epoch'::timestamptz THEN e.next_retry_at END,
    'escalatedAt',e.escalated_at,'resolvedAt',e.resolved_at,
    'lastFailureCode',a.last_failure,'attemptsTruncated',a.more OR e.attempts>a.retained,
    'recentAttempts',a.items) AS document,
   a.more OR e.attempts>a.retained AS attempts_truncated
  FROM detail e CROSS JOIN LATERAL (
   WITH candidates AS MATERIALIZED (
    SELECT token,started_at,finished_at,outcomes FROM operations.provider_session_recovery_attempts
    WHERE episode_id=e.id ORDER BY token DESC LIMIT 6
   ), recent AS MATERIALIZED (SELECT * FROM candidates ORDER BY token DESC LIMIT 5)
   SELECT (SELECT count(*)>5 FROM candidates) AS more,(SELECT count(*) FROM recent) AS retained,
    coalesce((SELECT jsonb_agg(jsonb_build_object('startedAt',started_at,'finishedAt',finished_at,
      'outcomes',ARRAY(SELECT kind FROM unnest(outcomes) AS kind
       WHERE kind IN('ready','throttled','transport','auth','protocol','release_failed','close_failed','abandoned')))
      ORDER BY token DESC) FROM recent),'[]'::jsonb) AS items,
    (SELECT kind FROM recent CROSS JOIN LATERAL unnest(outcomes) WITH ORDINALITY AS outcome(kind,n)
     WHERE kind IN('throttled','transport','auth','protocol','release_failed','close_failed','abandoned')
     ORDER BY token DESC,n DESC LIMIT 1) AS last_failure
  ) a
 ), deferred AS MATERIALIZED (
  SELECT run_at FROM operations.indexer_jobs
  WHERE finished_at IS NULL AND last_error='provider temporarily unavailable; retry scheduled'
  ORDER BY run_at,id LIMIT 101
 ), deferred_selected AS (SELECT run_at FROM deferred ORDER BY run_at LIMIT 100)
 SELECT jsonb_build_object('schemaVersion',1,'empty',NOT EXISTS(SELECT FROM selected),
  'scope','latest-100-episodes','episodeLimit',100,'episodeDetailsLimit',20,'attemptLimit',5,
  'truncated',(SELECT count(*)>20 FROM sampled) OR coalesce((SELECT bool_or(attempts_truncated) FROM documents),false)
   OR (SELECT count(*)>100 FROM deferred),
  'summary',coalesce((SELECT jsonb_agg(jsonb_build_object('network',network,'provider','ogmios',
   'openEpisodes',open_episodes,'connecting',connecting,'retrying',retrying,'escalated',escalated,
   'resolved',resolved,'attempts',attempts) ORDER BY network) FROM summaries),'[]'::jsonb),
  'episodes',coalesce((SELECT jsonb_agg(document ORDER BY (resolved_at IS NULL) DESC,updated_at DESC,id DESC) FROM documents),'[]'::jsonb),
  'providerDeferredJobs',jsonb_build_object('observed',(SELECT count(*) FROM deferred_selected),'limit',100,
   'truncated',(SELECT count(*)>100 FROM deferred),'nextRetryAt',(SELECT min(run_at) FROM deferred_selected)),
  'physicalClosureProved',false,'billingKnown',false)
$$;

CREATE FUNCTION operations.accepted_datum_pending(ref text, hash text) RETURNS boolean
    LANGUAGE sql STABLE
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 SELECT EXISTS(SELECT FROM operations.accepted_unavailable_datums a
 WHERE a.outref=ref AND a.datum_hash=hash
 AND NOT EXISTS(SELECT FROM catalogue.chain_history_datums d WHERE d.hash=a.datum_hash))
$$;

CREATE FUNCTION operations.evidence_archive_datum_hot_mirror() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
DECLARE raw bytea; expected text;
BEGIN
 IF NEW.cbor IS NOT NULL AND NEW.archive_record_id IS NOT NULL THEN
  raw:=decode(NEW.cbor,'hex');
  SELECT payload_sha256 INTO expected FROM operations.evidence_archive_records WHERE id=NEW.archive_record_id AND kind='datum' AND hash=NEW.hash;
  IF expected IS NULL OR octet_length(raw) NOT BETWEEN 1 AND 8000000 OR encode(sha256(raw),'hex')<>expected THEN RAISE EXCEPTION 'revived datum conflicts with immutable archive evidence'; END IF;
  UPDATE operations.evidence_archive_records SET hot_payload=raw WHERE id=NEW.archive_record_id;
 END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION operations.evidence_archive_manifest_immutable() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$ BEGIN RAISE EXCEPTION 'immutable archive manifest or recovery reference'; END $$;

CREATE FUNCTION operations.evidence_archive_operational_receipt(p jsonb) RETURNS jsonb
    LANGUAGE sql IMMUTABLE
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 SELECT (p-'match'-'metadata') || CASE WHEN jsonb_typeof(p->'match')='object' THEN
 jsonb_build_object('evidenceReceipt',jsonb_strip_nulls(jsonb_build_object(
  'outref',(p->'match'->>'transaction_id')||'#'||(p->'match'->>'output_index'),
  'datumHash',p->'match'->>'datum_hash',
  'created',p->'match'->'created_at',
  'spent',p->'match'->'spent_at'
 ))) ELSE '{}'::jsonb END
$$;

CREATE FUNCTION operations.evidence_archive_pinned(target_id bigint) RETURNS boolean
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 WITH RECURSIVE ancestors(id) AS (
  SELECT target_id
  UNION SELECT d.parent_id FROM operations.evidence_archive_dependencies d JOIN ancestors a ON a.id=d.child_id
 ) SELECT EXISTS(SELECT FROM operations.evidence_archive_pins p JOIN ancestors a ON a.id=p.record_id)
 OR EXISTS(SELECT FROM operations.evidence_archive_records r JOIN ancestors a ON a.id=r.id WHERE (
 (r.context->>'reason'='configuration' OR EXISTS(SELECT FROM operations.evidence_archive_observations ob WHERE ob.record_id=r.id AND ob.context->>'reason'='configuration'))
  OR EXISTS(SELECT FROM catalogue.chain_history_outputs o WHERE (o.transaction_id=r.context->>'transactionId' OR o.outref=r.context->>'outref' OR r.kind='datum' AND o.body->>'datum_hash'=r.hash) AND o.spent_slot IS NULL)
  OR EXISTS(SELECT FROM catalogue.chain_history_transactions t WHERE t.reference_inputs IS NOT NULL AND t.reference_inputs @> jsonb_build_array(jsonb_build_object('txHash',r.context->>'transactionId')))
  OR EXISTS(SELECT FROM operations.indexer_jobs j WHERE (j.finished_at IS NULL OR EXISTS(SELECT FROM operations.queue_failures f WHERE f.job_id=j.id AND f.resolved_at IS NULL)) AND (j.waiting_datum_hash=r.hash OR j.payload->'match'->>'datum_hash'=r.hash OR j.payload->>'txHash'=r.context->>'transactionId' OR j.payload->>'kind' IN('chain-metadata-repair','history-replay','chain-replay','sync-market-policy')))
  OR EXISTS(SELECT FROM operations.index_sync_failures f WHERE f.resolved_at IS NULL AND (f.body->>'datumHash'=r.hash OR f.entity_key=r.context->>'outref'))
  OR EXISTS(SELECT FROM operations.chain_metadata_repair WHERE state<>'complete')
  OR EXISTS(SELECT FROM authorizer.loyalty_quotes WHERE network=r.network AND expires_at>now() AND revoked_at IS NULL)
  OR EXISTS(SELECT FROM authorizer.loyalty_candidates WHERE network=r.network AND status='pending')
  OR EXISTS(SELECT FROM authorizer.fee_authorizations WHERE network=r.network AND state IN('pending','authorized'))
 ))
$$;

CREATE FUNCTION operations.evidence_archive_record_immutable() RETURNS trigger
    LANGUAGE plpgsql
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$ BEGIN
 IF ROW(NEW.network,NEW.kind,NEW.hash,NEW.metadata,NEW.context,NEW.payload_sha256,NEW.payload_bytes) IS DISTINCT FROM ROW(OLD.network,OLD.kind,OLD.hash,OLD.metadata,OLD.context,OLD.payload_sha256,OLD.payload_bytes)
 OR (OLD.manifest_sha256 IS NOT NULL AND ROW(NEW.manifest_sha256,NEW.locator) IS DISTINCT FROM ROW(OLD.manifest_sha256,OLD.locator)) THEN
  RAISE EXCEPTION 'immutable archive record identity';
 END IF;
 RETURN NEW;
END $$;

CREATE FUNCTION operations.evidence_archive_write_guard() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$ BEGIN
 PERFORM id FROM operations.evidence_archive_guard WHERE id=1 FOR SHARE;
 RETURN NULL;
END $$;

CREATE FUNCTION operations.maintenance_acquire(p_kind text, p_owner text) RETURNS TABLE(kind text, owner text, token bigint, started_at timestamp with time zone)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
BEGIN
 IF p_kind IS NULL OR p_kind NOT IN('migration','replay','repair') OR p_owner IS NULL OR p_owner !~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$' THEN RAISE EXCEPTION 'invalid maintenance identity'; END IF;
 IF NOT pg_try_advisory_xact_lock(1095191378) THEN RETURN; END IF;
 RETURN QUERY UPDATE operations.platform_change_fence f SET kind=p_kind,owner=p_owner,token=f.token+1,started_at=clock_timestamp()
 WHERE f.singleton AND f.kind=''
 RETURNING f.kind,f.owner,f.token,f.started_at;
END $_$;

CREATE FUNCTION operations.maintenance_assert_owner(p_kind text, p_owner text, p_token bigint) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
BEGIN
 IF p_kind IS NULL OR p_kind NOT IN('migration','replay','repair') OR p_owner IS NULL OR p_owner !~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$' OR p_token IS NULL OR p_token<1 OR NOT pg_try_advisory_xact_lock(1095191378) THEN RAISE EXCEPTION 'maintenance owner is unavailable'; END IF;
 PERFORM 1 FROM operations.platform_change_fence f WHERE f.singleton AND f.kind=p_kind AND f.owner=p_owner AND f.token=p_token FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'maintenance owner differs'; END IF;
END $_$;

CREATE FUNCTION operations.maintenance_fence() RETURNS TABLE(kind text, owner text, token bigint, started_at timestamp with time zone)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 SELECT f.kind,f.owner,f.token,f.started_at FROM operations.platform_change_fence f WHERE f.singleton;
$$;

CREATE FUNCTION operations.maintenance_recover(p_kind text, p_owner text, p_token bigint, p_receipt text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE changed integer;
BEGIN
 IF p_kind IS NULL OR p_kind NOT IN('migration','replay','repair') OR p_owner IS NULL OR p_owner !~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$' OR p_token IS NULL OR p_token<1 OR p_receipt IS NULL OR p_receipt !~ '^[0-9a-f]{64}$' THEN RAISE EXCEPTION 'reviewed maintenance identity and recovery receipt are required'; END IF;
 IF NOT pg_try_advisory_xact_lock(1095191378) THEN RETURN false; END IF;
 UPDATE operations.platform_change_fence f SET kind='',owner='',started_at=NULL
 WHERE f.singleton AND f.kind=p_kind AND f.owner=p_owner AND f.token=p_token;
 GET DIAGNOSTICS changed=ROW_COUNT;
 IF changed<>1 THEN RETURN false; END IF;
 INSERT INTO operations.platform_change_recoveries(kind,owner,token,receipt_sha256) VALUES(p_kind,p_owner,p_token,p_receipt);
 RETURN true;
END $_$;

CREATE FUNCTION operations.maintenance_release(p_kind text, p_owner text, p_token bigint) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE changed integer;
BEGIN
 IF p_kind IS NULL OR p_kind NOT IN('migration','replay','repair') OR p_owner IS NULL OR p_owner !~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$' OR p_token IS NULL OR p_token<1 THEN RAISE EXCEPTION 'invalid maintenance identity'; END IF;
 IF NOT pg_try_advisory_xact_lock(1095191378) THEN RETURN false; END IF;
 UPDATE operations.platform_change_fence f SET kind='',owner='',started_at=NULL
 WHERE f.singleton AND f.kind=p_kind AND f.owner=p_owner AND f.token=p_token;
 GET DIAGNOSTICS changed=ROW_COUNT;
 RETURN changed=1;
END $_$;

CREATE FUNCTION operations.operator_accept_datum_record(p_ref text, p_hash text, p_address text, p_cohort text, p_evidence text, p_evidence_sha256 text, p_has_bytes boolean) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE retained jsonb; existing operations.accepted_unavailable_datums; evidence_ref text; bytes_present boolean;
BEGIN
 IF p_ref IS NULL OR p_ref !~ '^[0-9a-f]{64}#(0|[1-9][0-9]*)$' OR p_hash IS NULL OR p_hash !~ '^[0-9a-f]{64}$' OR p_address IS NULL OR p_address NOT LIKE 'addr1%' OR length(p_address)>200 OR p_cohort IS NULL OR length(p_cohort) NOT BETWEEN 1 AND 128 OR p_evidence IS NULL OR p_evidence NOT LIKE 'https://linear.app/%' OR length(p_evidence)>1024 OR p_evidence_sha256 IS NULL OR p_evidence_sha256 !~ '^[0-9a-f]{64}$' OR p_has_bytes IS NULL THEN RAISE EXCEPTION 'invalid accepted datum target or review'; END IF;
 SELECT body INTO retained FROM catalogue.chain_history_outputs WHERE outref=p_ref;
 IF NOT FOUND OR (retained->>'transaction_id')||'#'||(retained->>'output_index') IS DISTINCT FROM p_ref OR retained->>'address' IS DISTINCT FROM p_address OR retained->>'datum_hash' IS DISTINCT FROM p_hash THEN RAISE EXCEPTION 'accepted datum retained identity differs'; END IF;
 IF NOT EXISTS(SELECT FROM operations.index_sync_failures WHERE id='market-datum:'||p_ref AND chain='cardano' AND pipeline='market' AND entity_type='market_datum' AND entity_key=p_ref AND venue_address=p_address AND body->>'datumHash'=p_hash) THEN RAISE EXCEPTION 'accepted datum lacks retained failure evidence'; END IF;
 SELECT EXISTS(SELECT FROM catalogue.chain_history_datums WHERE hash=p_hash AND cbor IS NOT NULL) INTO bytes_present;
 IF bytes_present<>p_has_bytes THEN RAISE EXCEPTION 'accepted datum bytes changed; repeat verification'; END IF;
 evidence_ref:=p_evidence||' sha256:'||p_evidence_sha256;
 SELECT * INTO existing FROM operations.accepted_unavailable_datums WHERE outref=p_ref;
 IF FOUND THEN
  IF ROW(existing.datum_hash,existing.address,existing.cohort,existing.evidence) IS DISTINCT FROM ROW(p_hash,p_address,p_cohort,evidence_ref) THEN RAISE EXCEPTION 'conflicting accepted entry'; END IF;
  RETURN;
 END IF;
 INSERT INTO operations.accepted_unavailable_datums(outref,datum_hash,address,cohort,evidence,revealed_at) VALUES(p_ref,p_hash,p_address,p_cohort,evidence_ref,CASE WHEN bytes_present THEN now() ELSE NULL END);
END $_$;

CREATE FUNCTION operations.operator_accept_datums(p_entries jsonb, p_cohort text, p_evidence text, p_evidence_sha256 text, p_owner text, p_token bigint) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
DECLARE refs text[]; entry jsonb; live boolean;
BEGIN
 IF p_entries IS NULL OR jsonb_typeof(p_entries)<>'array' OR jsonb_array_length(p_entries) NOT BETWEEN 1 AND 10000 OR octet_length(p_entries::text)>8000000 THEN RAISE EXCEPTION 'invalid accepted datum batch'; END IF;
 PERFORM operations.operator_assert_repair(p_owner,p_token);
 SELECT array_agg(e->>'outref') INTO refs FROM jsonb_array_elements(p_entries) e;
 FOR live IN SELECT active FROM operations.operator_lock_datum_claims(refs) LOOP
  IF live THEN RAISE EXCEPTION 'accepted entry has an active queue claim; wait for ordinary completion'; END IF;
 END LOOP;
 FOR entry IN SELECT * FROM jsonb_array_elements(p_entries) LOOP
  IF jsonb_typeof(entry)<>'object' OR jsonb_typeof(entry->'hasBytes') IS DISTINCT FROM 'boolean' THEN RAISE EXCEPTION 'invalid accepted datum entry'; END IF;
  PERFORM operations.operator_accept_datum_record(entry->>'outref',entry->>'hash',entry->>'address',p_cohort,p_evidence,p_evidence_sha256,(entry->>'hasBytes')::boolean);
 END LOOP;
END $$;

CREATE FUNCTION operations.operator_assert_repair(p_owner text, p_token bigint) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
BEGIN
 IF p_owner='' AND p_token=0 AND session_user=pg_get_userbyid((SELECT relowner FROM pg_class WHERE oid='application.loyalty_programs'::regclass)) THEN RETURN; END IF;
 PERFORM operations.maintenance_assert_owner('repair',p_owner,p_token);
END $$;

CREATE FUNCTION operations.operator_lock_datum_claims(p_refs text[]) RETURNS TABLE(active boolean)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
BEGIN
 IF p_refs IS NULL OR cardinality(p_refs) NOT BETWEEN 1 AND 10000 OR EXISTS(SELECT FROM unnest(p_refs) r WHERE r IS NULL OR r !~ '^[0-9a-f]{64}#(0|[1-9][0-9]*)$') THEN RAISE EXCEPTION 'invalid accepted datum references'; END IF;
 RETURN QUERY SELECT COALESCE(j.locked_until>clock_timestamp(),false) FROM operations.indexer_jobs j WHERE j.finished_at IS NULL AND ((j.queue='market-indexer-item' AND j.idempotency_key IN(SELECT 'market-datum:'||unnest(p_refs))) OR j.waiting_datum_outref IN(SELECT unnest(p_refs)) OR ((j.payload->'match'->>'transaction_id')||'#'||(j.payload->'match'->>'output_index') IN(SELECT unnest(p_refs)))) ORDER BY j.id FOR UPDATE OF j;
END $_$;

CREATE FUNCTION operations.operator_loyalty_point(p_program text, p_network text, p_slot bigint, p_hash text, p_rewind boolean, p_owner text, p_token bigint) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE actual bigint; actual_hash text; activation bigint; activation_hash text;
BEGIN
 IF p_program IS NULL OR length(p_program) NOT BETWEEN 1 AND 120 OR p_network IS NULL OR p_network NOT IN('mainnet','preprod','preview') OR p_slot IS NULL OR p_slot<1 OR p_hash IS NULL OR p_hash !~ '^[0-9a-f]{64}$' OR p_rewind IS NULL THEN RAISE EXCEPTION 'invalid loyalty command target'; END IF;
 PERFORM operations.operator_assert_repair(p_owner,p_token);
 SELECT slot,block_hash INTO actual,actual_hash FROM operations.chain_history_cursor WHERE chain='cardano' FOR UPDATE;
 IF NOT FOUND OR actual<>p_slot OR actual_hash<>p_hash THEN RAISE EXCEPTION 'history cursor advanced; recheck the activation point'; END IF;
 IF p_rewind THEN
  SELECT activation_slot,loyalty_programs.activation_hash INTO activation,activation_hash FROM application.loyalty_programs WHERE id=p_program AND network=p_network AND enabled AND health='suspended' FOR UPDATE;
  IF NOT FOUND THEN RAISE EXCEPTION 'rewind requires the enabled suspended program'; END IF;
  IF p_slot<activation THEN RAISE EXCEPTION 'rewind point precedes immutable program activation'; END IF;
  IF p_slot=activation AND p_hash<>activation_hash THEN RAISE EXCEPTION 'immutable program activation block was rolled back'; END IF;
  DELETE FROM application.loyalty_credits WHERE network=p_network AND slot>p_slot;
  UPDATE authorizer.loyalty_candidates SET status='pending',stable_slot=NULL,stable_hash=NULL WHERE network=p_network AND stable_slot>p_slot;
  UPDATE application.loyalty_programs SET health='suspended',stable_slot=p_slot,stable_hash=p_hash,stable_updated_at=NULL WHERE network=p_network AND enabled;
  UPDATE application.loyalty_programs SET health='healthy',stable_updated_at=clock_timestamp() WHERE id=p_program AND network=p_network;
 ELSE
  INSERT INTO application.loyalty_programs(id,network,activation_slot,activation_hash,enabled,health,stable_slot,stable_hash,stable_updated_at) VALUES(p_program,p_network,p_slot,p_hash,true,'healthy',p_slot,p_hash,clock_timestamp());
 END IF;
END $_$;

CREATE FUNCTION operations.operator_pin_reader(p_network text, p_owner text, p_ids bigint[]) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE total integer; cold boolean; wrong boolean; pin_role name;
BEGIN
 IF p_network IS NULL OR p_network NOT IN('mainnet','preprod','preview') OR p_owner IS NULL OR p_owner !~ '^reader:[0-9a-f]{32}$' OR p_ids IS NULL OR cardinality(p_ids) NOT BETWEEN 1 AND 8192 OR EXISTS(SELECT FROM unnest(p_ids) id WHERE id IS NULL OR id<1) THEN RAISE EXCEPTION 'invalid operator reader pin'; END IF;
 PERFORM id FROM operations.evidence_archive_guard WHERE id=1 FOR SHARE;
 IF (SELECT count(*) FROM operations.evidence_archive_records WHERE id=ANY(p_ids) AND network=p_network AND kind='datum' AND legacy_datum_hash=hash)<>(SELECT count(DISTINCT id) FROM unnest(p_ids) id) THEN RAISE EXCEPTION 'operator reader pin identity differs'; END IF;
 WITH RECURSIVE deps(id) AS(SELECT unnest(p_ids) UNION SELECT d.child_id FROM operations.evidence_archive_dependencies d JOIN deps p ON d.parent_id=p.id), bounded AS(SELECT id FROM deps LIMIT 8193)
 SELECT count(*),bool_or(r.hot_payload IS NULL),bool_or(r.network<>p_network) INTO total,cold,wrong FROM bounded b JOIN operations.evidence_archive_records r ON r.id=b.id;
 IF total>8192 OR cold OR wrong THEN RAISE EXCEPTION 'operator reader dependency needs verified hydration or exceeds bound'; END IF;
 INSERT INTO operations.operator_archive_readers(owner,role_name) VALUES(p_owner,session_user) ON CONFLICT DO NOTHING;
 SELECT role_name INTO pin_role FROM operations.operator_archive_readers WHERE owner=p_owner FOR UPDATE;
 IF pin_role<>session_user THEN RAISE EXCEPTION 'operator reader owner differs'; END IF;
 INSERT INTO operations.evidence_archive_pins(owner_kind,owner_id,record_id) SELECT 'reader',p_owner,id FROM unnest(p_ids) id ON CONFLICT DO NOTHING;
END $_$;

CREATE FUNCTION operations.operator_queue_kick(p_pipeline text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
DECLARE affected bigint; queue_name text;
BEGIN
 IF p_pipeline IS NULL OR p_pipeline NOT IN('chain','market') THEN RAISE EXCEPTION 'pipeline must be chain or market'; END IF;
 queue_name:=CASE WHEN p_pipeline='chain' THEN 'chain-indexer-discover' ELSE 'market-indexer' END;
 INSERT INTO operations.indexer_jobs(queue,payload,idempotency_key,run_at) VALUES(queue_name,jsonb_build_object('kind',p_pipeline||'-start'),p_pipeline||'-start',now()) ON CONFLICT(idempotency_key) WHERE idempotency_key IS NOT NULL AND finished_at IS NULL DO NOTHING;
 GET DIAGNOSTICS affected=ROW_COUNT;
 RETURN affected=1;
END $$;

CREATE FUNCTION operations.operator_release_reader(p_owner text) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
BEGIN
 IF p_owner IS NULL OR p_owner !~ '^reader:[0-9a-f]{32}$' THEN RAISE EXCEPTION 'invalid operator reader owner'; END IF;
 PERFORM owner FROM operations.operator_archive_readers WHERE owner=p_owner AND role_name=session_user FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'operator reader owner differs'; END IF;
 DELETE FROM operations.evidence_archive_pins WHERE owner_kind='reader' AND owner_id=p_owner;
 DELETE FROM operations.operator_archive_readers WHERE owner=p_owner AND role_name=session_user;
END $_$;

CREATE FUNCTION operations.operator_restore_datum(p_network text, p_id bigint, p_cbor text) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE r operations.evidence_archive_records; raw bytea; affected bigint;
BEGIN
 IF p_network IS NULL OR p_network NOT IN('mainnet','preprod','preview') OR p_id IS NULL OR p_id<1 OR p_cbor IS NULL OR length(p_cbor) NOT BETWEEN 2 AND 16000000 OR p_cbor !~ '^([0-9a-f]{2})+$' THEN RAISE EXCEPTION 'invalid operator datum restoration'; END IF;
 PERFORM id FROM operations.evidence_archive_guard WHERE id=1 FOR SHARE;
 SELECT * INTO r FROM operations.evidence_archive_records WHERE id=p_id AND network=p_network AND kind='datum' AND legacy_datum_hash=hash;
 IF NOT FOUND THEN RAISE EXCEPTION 'operator archive datum identity differs'; END IF;
 raw:=decode(p_cbor,'hex');
 IF octet_length(raw)<>r.payload_bytes OR encode(sha256(raw),'hex')<>r.payload_sha256 THEN RAISE EXCEPTION 'operator archive original bytes differ'; END IF;
 INSERT INTO catalogue.chain_history_datums(hash,cbor) VALUES(r.hash,p_cbor) ON CONFLICT DO NOTHING;
 UPDATE catalogue.chain_history_datums SET cbor=p_cbor,archive_record_id=p_id WHERE hash=r.hash AND (cbor IS NULL OR decode(cbor,'hex')=raw) AND (archive_record_id IS NULL OR archive_record_id=p_id);
 GET DIAGNOSTICS affected=ROW_COUNT;
 IF affected<>1 THEN RAISE EXCEPTION 'operator archive hot datum conflicts'; END IF;
END $_$;

CREATE FUNCTION operations.provider_admission_cooldown(p_network text, p_provider text, p_port text, p_ms integer) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
BEGIN
 IF p_ms NOT BETWEEN 1000 AND 60000 THEN RAISE EXCEPTION 'invalid provider cooldown'; END IF;
 UPDATE operations.provider_admission_ports SET cooldown_until=greatest(cooldown_until,clock_timestamp()+make_interval(secs=>p_ms/1000.0)) WHERE network=p_network AND provider=p_provider AND port_id=p_port;
END $$;

CREATE FUNCTION operations.provider_admission_metrics() RETURNS TABLE(network text, provider text, requests_admitted bigint, requests_rejected bigint, sessions_admitted bigint, sessions_rejected bigint, active_sessions bigint, waiting_sessions bigint, blocked_expired_sessions bigint, protocol_calls bigint, protocol_messages bigint, stream_events bigint, billing_known boolean)
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 SELECT p.network,p.provider,sum(p.requests_admitted)::bigint,sum(p.requests_rejected)::bigint,sum(p.sessions_admitted)::bigint,sum(p.sessions_rejected)::bigint,
 count(*) FILTER(WHERE p.lease_owner<>'' AND p.expires_at>clock_timestamp()),
 (SELECT count(*) FROM operations.provider_admission_waiters w WHERE w.network=p.network AND w.provider=p.provider AND w.expires_at>clock_timestamp()),
 count(*) FILTER(WHERE p.lease_owner<>'' AND p.expires_at<=clock_timestamp()),
 sum(p.protocol_calls)::bigint,sum(p.protocol_messages)::bigint,sum(p.stream_events)::bigint,false
 FROM operations.provider_admission_ports p GROUP BY p.network,p.provider
$$;

CREATE FUNCTION operations.provider_admission_record(p_network text, p_provider text, p_port text, p_kind text, p_count integer) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
BEGIN
 IF p_kind NOT IN ('call','message','stream_event') OR p_count NOT BETWEEN 1 AND 1000 THEN RAISE EXCEPTION 'invalid provider metric'; END IF;
 UPDATE operations.provider_admission_ports SET protocol_calls=protocol_calls+CASE WHEN p_kind='call' THEN p_count ELSE 0 END,
 protocol_messages=protocol_messages+CASE WHEN p_kind='message' THEN p_count ELSE 0 END,
 stream_events=stream_events+CASE WHEN p_kind='stream_event' THEN p_count ELSE 0 END WHERE network=p_network AND provider=p_provider AND port_id=p_port;
 IF NOT FOUND THEN RAISE EXCEPTION 'provider admission not configured'; END IF;
END $$;

CREATE FUNCTION operations.provider_ogmios_session_admit(p_action text, p_network text, p_provider text, p_port text, p_owner text, p_class smallint, p_token bigint, p_wait_ms integer, p_hold_ms integer, p_grace_ms integer) RETURNS TABLE(allowed boolean, token bigint, usable_ms integer, retry_after_ms integer, recovery boolean)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE s operations.provider_admission_ports; e operations.provider_session_recovery_episodes; legacy record; at timestamptz; next_owner text; retry timestamptz;
BEGIN
 IF p_action IS NULL OR p_action NOT IN ('take','check','release','cancel') OR p_network IS NULL OR p_network NOT IN ('mainnet','preprod','preview') OR p_provider IS DISTINCT FROM 'ogmios' OR p_port IS NULL OR p_port !~ '^[a-f0-9]{64}$' OR p_owner IS NULL OR p_owner !~ '^[a-f0-9]{32}$' OR p_class IS NULL OR p_class NOT BETWEEN 0 AND 4 OR p_token IS NULL OR p_token<0 OR p_wait_ms IS NULL OR p_wait_ms NOT BETWEEN 1 AND 15000 OR p_hold_ms IS NULL OR p_hold_ms NOT BETWEEN 100 AND 8000 OR p_grace_ms IS NULL OR p_grace_ms NOT BETWEEN 2000 AND 5000 THEN RAISE EXCEPTION 'invalid Ogmios session admission'; END IF;
 PERFORM operations.provider_session_recovery_prune();
 INSERT INTO operations.provider_admission_ports(network,provider,port_id) VALUES(p_network,p_provider,p_port) ON CONFLICT DO NOTHING;
 SELECT * INTO s FROM operations.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'provider port network mismatch'; END IF;
 SELECT * INTO e FROM operations.provider_session_recovery_episodes WHERE network=p_network AND provider=p_provider AND port_id=p_port AND resolved_at IS NULL FOR UPDATE;
 at:=clock_timestamp(); allowed:=false; token:=s.lease_token; usable_ms:=0; retry_after_ms:=100; recovery:=e.id IS NOT NULL;
 IF p_action='check' THEN
  allowed:=s.lease_owner=p_owner AND s.lease_token=p_token AND s.usable_until>at;
  IF allowed THEN usable_ms:=greatest(1,floor(extract(epoch FROM s.usable_until-at)*1000)::integer); END IF;
  RETURN NEXT; RETURN;
 END IF;
 IF p_action='cancel' THEN
  DELETE FROM operations.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND owner=p_owner;
  allowed:=true; RETURN NEXT; RETURN;
 END IF;
 IF p_action='release' THEN
  IF s.lease_owner=p_owner AND s.lease_token=p_token THEN
   IF e.id IS NOT NULL THEN
    -- Preserve an occupied logical tombstone during backoff. The original
    -- conservative routine cannot use an empty slot to bypass this episode.
    IF e.candidate_token=p_token AND NOT EXISTS(SELECT FROM operations.provider_session_recovery_attempts a WHERE a.episode_id=e.id AND a.token=p_token AND cardinality(a.outcomes)>0) THEN
     PERFORM operations.provider_session_recovery_failure(e.id,p_token,'abandoned');
    END IF;
    UPDATE operations.provider_admission_ports SET usable_until=at,expires_at=at+make_interval(secs=>p_grace_ms/1000.0) WHERE network=p_network AND provider=p_provider AND port_id=p_port;
   ELSE
    UPDATE operations.provider_admission_ports SET lease_owner='',usable_until=at,expires_at=at+make_interval(secs=>p_grace_ms/1000.0) WHERE network=p_network AND provider=p_provider AND port_id=p_port;
   END IF;
   allowed:=true;
  END IF;
  RETURN NEXT; RETURN;
 END IF;
 -- Healthy/no-episode turns retain the exact existing validation/fair queue.
 IF e.id IS NULL AND NOT(s.lease_owner<>'' AND s.expires_at<=at) THEN
  SELECT * INTO legacy FROM operations.provider_session_admit_conservative(p_action,p_network,p_provider,p_port,p_owner,p_class,p_token,p_wait_ms,p_hold_ms,p_grace_ms);
  allowed:=legacy.allowed; token:=legacy.token; usable_ms:=legacy.usable_ms; retry_after_ms:=legacy.retry_after_ms;
  RETURN NEXT; RETURN;
 END IF;
 -- Register the bounded waiter through the legacy fair queue while the old
 -- owner remains fenced. Never clear it in a separate transaction.
 IF s.lease_owner='' THEN RAISE EXCEPTION 'provider recovery lost its logical owner'; END IF;
 SELECT * INTO legacy FROM operations.provider_session_admit_conservative('take',p_network,p_provider,p_port,p_owner,p_class,p_token,p_wait_ms,p_hold_ms,p_grace_ms);
 IF legacy.allowed THEN RAISE EXCEPTION 'provider recovery bypassed its logical fence'; END IF;
 IF NOT EXISTS(SELECT FROM operations.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND owner=p_owner AND expires_at>clock_timestamp()) THEN
  retry_after_ms:=legacy.retry_after_ms; RETURN NEXT; RETURN;
 END IF;
 at:=clock_timestamp(); retry:=greatest(s.expires_at,s.cooldown_until,coalesce(e.next_retry_at,'epoch'));
 IF retry>at THEN retry_after_ms:=greatest(1,least(300000,ceil(extract(epoch FROM retry-at)*1000)::integer)); RETURN NEXT; RETURN; END IF;
 SELECT owner INTO next_owner FROM operations.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND expires_at>at ORDER BY (work_class-s.last_class+4)%5,sequence LIMIT 1;
 IF next_owner IS DISTINCT FROM p_owner THEN RETURN NEXT; RETURN; END IF;
 IF e.id IS NULL THEN
  INSERT INTO operations.provider_session_recovery_episodes(network,provider,port_id,predecessor_owner,predecessor_token,state,next_retry_at) VALUES(p_network,p_provider,p_port,s.lease_owner,s.lease_token,'retrying',at) RETURNING * INTO e;
 ELSIF e.candidate_token=s.lease_token AND EXISTS(SELECT FROM operations.provider_session_recovery_attempts a WHERE a.episode_id=e.id AND a.token=s.lease_token AND cardinality(a.outcomes)=0) THEN
  PERFORM operations.provider_session_recovery_failure(e.id,s.lease_token,'abandoned');
  SELECT * INTO e FROM operations.provider_session_recovery_episodes WHERE id=e.id;
  retry_after_ms:=greatest(1,least(300000,ceil(extract(epoch FROM e.next_retry_at-clock_timestamp())*1000)::integer));
  RETURN NEXT; RETURN;
 END IF;
 UPDATE operations.provider_admission_ports SET lease_owner='' WHERE network=p_network AND provider=p_provider AND port_id=p_port;
 SELECT * INTO legacy FROM operations.provider_session_admit_conservative('take',p_network,p_provider,p_port,p_owner,p_class,p_token,p_wait_ms,p_hold_ms,p_grace_ms);
 IF NOT legacy.allowed THEN
  UPDATE operations.provider_admission_ports SET lease_owner=s.lease_owner,usable_until=s.usable_until,expires_at=s.expires_at WHERE network=p_network AND provider=p_provider AND port_id=p_port;
  retry_after_ms:=legacy.retry_after_ms; RETURN NEXT; RETURN;
 END IF;
 INSERT INTO operations.provider_session_recovery_attempts(episode_id,token,owner) VALUES(e.id,legacy.token,p_owner);
 UPDATE operations.provider_session_recovery_episodes SET attempts=attempts+1,state='connecting',candidate_owner=p_owner,candidate_token=legacy.token,updated_at=clock_timestamp() WHERE id=e.id;
 allowed:=true; token:=legacy.token; usable_ms:=legacy.usable_ms; retry_after_ms:=0; recovery:=true; RETURN NEXT;
END $_$;

CREATE FUNCTION operations.provider_ogmios_session_outcome(p_network text, p_provider text, p_port text, p_owner text, p_token bigint, p_kind text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE s operations.provider_admission_ports; e operations.provider_session_recovery_episodes; a operations.provider_session_recovery_attempts;
BEGIN
 IF p_network IS NULL OR p_network NOT IN ('mainnet','preprod','preview') OR p_provider IS DISTINCT FROM 'ogmios' OR p_port IS NULL OR p_port !~ '^[a-f0-9]{64}$' OR p_owner IS NULL OR p_owner !~ '^[a-f0-9]{32}$' OR p_token IS NULL OR p_token<1 OR p_kind IS NULL OR p_kind NOT IN ('ready','throttled','transport','auth','protocol','release_failed','close_failed') THEN RAISE EXCEPTION 'invalid provider session outcome'; END IF;
 SELECT * INTO s FROM operations.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 IF NOT FOUND OR s.lease_owner<>p_owner OR s.lease_token<>p_token THEN RETURN false; END IF;
 SELECT * INTO e FROM operations.provider_session_recovery_episodes WHERE network=p_network AND provider=p_provider AND port_id=p_port AND resolved_at IS NULL FOR UPDATE;
 IF p_kind='ready' THEN
  IF s.usable_until<=clock_timestamp() THEN RETURN false; END IF;
  IF e.id IS NULL THEN RETURN true; END IF;
  IF e.candidate_owner<>p_owner OR e.candidate_token<>p_token THEN RETURN false; END IF;
  SELECT * INTO a FROM operations.provider_session_recovery_attempts WHERE episode_id=e.id AND token=p_token FOR UPDATE;
  IF NOT FOUND OR cardinality(a.outcomes)>0 THEN RETURN false; END IF;
  UPDATE operations.provider_session_recovery_attempts SET outcomes=ARRAY['ready'],finished_at=clock_timestamp() WHERE episode_id=e.id AND token=p_token;
  UPDATE operations.provider_session_recovery_episodes SET state='resolved',resolved_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=e.id;
  RETURN true;
 END IF;
 IF e.id IS NULL THEN
  INSERT INTO operations.provider_session_recovery_episodes(network,provider,port_id,predecessor_owner,predecessor_token,state,attempts,candidate_owner,candidate_token) VALUES(p_network,p_provider,p_port,p_owner,p_token,'connecting',1,p_owner,p_token) RETURNING * INTO e;
  INSERT INTO operations.provider_session_recovery_attempts(episode_id,token,owner) VALUES(e.id,p_token,p_owner);
 END IF;
 IF e.candidate_owner<>p_owner OR e.candidate_token<>p_token THEN RETURN false; END IF;
 PERFORM operations.provider_session_recovery_failure(e.id,p_token,p_kind);
 RETURN true;
END $_$;

CREATE FUNCTION operations.provider_request_reserve(p_network text, p_provider text, p_port text, p_class smallint, p_limit integer) RETURNS TABLE(allowed boolean, retry_after_ms integer)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
DECLARE state operations.provider_admission_ports; at timestamptz; used timestamptz[]; low_used timestamptz[]; ingest_used timestamptz[]; foreground_used timestamptz[]; retry timestamptz;
BEGIN
 IF p_provider NOT IN ('kupo','utxorpc') OR p_class NOT BETWEEN 0 AND 4 OR p_limit NOT BETWEEN 1 AND 5 THEN RAISE EXCEPTION 'invalid provider admission request'; END IF;
 INSERT INTO operations.provider_admission_ports(network,provider,port_id) VALUES(p_network,p_provider,p_port) ON CONFLICT DO NOTHING;
 SELECT * INTO state FROM operations.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'provider port network mismatch'; END IF;
 at:=clock_timestamp();
 SELECT coalesce(array_agg(t ORDER BY t),'{}') INTO used FROM unnest(state.request_times) t WHERE t>at-interval '1 second';
 SELECT coalesce(array_agg(t ORDER BY t),'{}') INTO low_used FROM unnest(state.public_times) t WHERE t>at-interval '1 second';
 SELECT coalesce(array_agg(t ORDER BY t),'{}') INTO ingest_used FROM unnest(state.ingestion_times) t WHERE t>at-interval '1 second';
 SELECT coalesce(array_agg(t ORDER BY t),'{}') INTO foreground_used FROM unnest(state.foreground_times) t WHERE t>at-interval '1 second';
 retry:=at;
 IF cardinality(used)>=p_limit THEN retry:=greatest(retry,used[1]+interval '1 second'); END IF;
 -- Anonymous and read-only batch traffic cannot exhaust the two request
 -- positions reserved for continuous ingestion/fresh transaction work.
 IF p_class>=3 AND cardinality(low_used)>=greatest(1,p_limit-2) THEN retry:=greatest(retry,low_used[1]+interval '1 second'); END IF;
 -- Reserve one position for ingestion even when public fresh-query routes
 -- use the transaction class; ingestion also leaves one foreground position.
 IF p_class=0 AND cardinality(ingest_used)>=greatest(1,p_limit-1) THEN retry:=greatest(retry,ingest_used[1]+interval '1 second'); END IF;
 IF p_class<>0 AND cardinality(foreground_used)>=greatest(1,p_limit-1) THEN retry:=greatest(retry,foreground_used[1]+interval '1 second'); END IF;
 retry:=greatest(retry,state.cooldown_until);
 allowed:=retry<=at;
 UPDATE operations.provider_admission_ports SET request_times=CASE WHEN allowed THEN array_append(used,at) ELSE used END,
 public_times=CASE WHEN allowed AND p_class>=3 THEN array_append(low_used,at) ELSE low_used END,
 ingestion_times=CASE WHEN allowed AND p_class=0 THEN array_append(ingest_used,at) ELSE ingest_used END,
 foreground_times=CASE WHEN allowed AND p_class<>0 THEN array_append(foreground_used,at) ELSE foreground_used END,
 requests_admitted=requests_admitted+CASE WHEN allowed THEN 1 ELSE 0 END,
 protocol_calls=protocol_calls+CASE WHEN allowed THEN 1 ELSE 0 END,
 requests_rejected=requests_rejected+CASE WHEN allowed THEN 0 ELSE 1 END
 WHERE network=p_network AND provider=p_provider AND port_id=p_port;
 retry_after_ms:=CASE WHEN allowed THEN 0 ELSE greatest(1,ceil(extract(epoch FROM retry-at)*1000)::integer) END;
 RETURN NEXT;
END $$;

CREATE FUNCTION operations.provider_session_admit(p_action text, p_network text, p_provider text, p_port text, p_owner text, p_class smallint, p_token bigint, p_wait_ms integer, p_hold_ms integer, p_grace_ms integer) RETURNS TABLE(allowed boolean, token bigint, usable_ms integer, retry_after_ms integer)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE s operations.provider_admission_ports; e operations.provider_session_recovery_episodes; legacy record; at timestamptz;
BEGIN
 IF p_action IS NULL OR p_action NOT IN ('take','check','release','cancel') OR p_network IS NULL OR p_network NOT IN ('mainnet','preprod','preview') OR p_provider IS NULL OR p_provider NOT IN ('ogmios','utxorpc') OR p_port IS NULL OR p_port !~ '^[a-f0-9]{64}$' OR p_owner IS NULL OR p_owner !~ '^[a-f0-9]{32}$' OR p_class IS NULL OR p_class NOT BETWEEN 0 AND 4 OR p_token IS NULL OR p_token<0 OR p_wait_ms IS NULL OR p_wait_ms NOT BETWEEN 1 AND 15000 OR p_hold_ms IS NULL OR p_hold_ms NOT BETWEEN 100 AND 8000 OR p_grace_ms IS NULL OR p_grace_ms NOT BETWEEN 2000 AND 5000 THEN RAISE EXCEPTION 'invalid provider session admission'; END IF;
 INSERT INTO operations.provider_admission_ports(network,provider,port_id) VALUES(p_network,p_provider,p_port) ON CONFLICT DO NOTHING;
 SELECT * INTO s FROM operations.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'provider port network mismatch'; END IF;
 IF p_provider='ogmios' AND p_action IN ('take','release') THEN
  SELECT * INTO e FROM operations.provider_session_recovery_episodes WHERE network=p_network AND provider=p_provider AND port_id=p_port AND resolved_at IS NULL;
  IF FOUND THEN
   at:=clock_timestamp(); allowed:=false; token:=s.lease_token; usable_ms:=0;
   retry_after_ms:=greatest(100,least(300000,ceil(extract(epoch FROM greatest(s.expires_at,s.cooldown_until,e.next_retry_at)-at)*1000)::integer));
   RETURN NEXT; RETURN;
  END IF;
 END IF;
 SELECT * INTO legacy FROM operations.provider_session_admit_conservative(p_action,p_network,p_provider,p_port,p_owner,p_class,p_token,p_wait_ms,p_hold_ms,p_grace_ms);
 allowed:=legacy.allowed; token:=legacy.token; usable_ms:=legacy.usable_ms; retry_after_ms:=legacy.retry_after_ms; RETURN NEXT;
END $_$;

CREATE FUNCTION operations.provider_session_admit_conservative(p_action text, p_network text, p_provider text, p_port text, p_owner text, p_class smallint, p_token bigint, p_wait_ms integer, p_hold_ms integer, p_grace_ms integer) RETURNS TABLE(allowed boolean, token bigint, usable_ms integer, retry_after_ms integer)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE state operations.provider_admission_ports; at timestamptz; next_owner text; waiting integer;
BEGIN
 IF p_provider NOT IN ('ogmios','utxorpc') OR p_owner !~ '^[a-f0-9]{32}$' OR p_class NOT BETWEEN 0 AND 4 OR p_action NOT IN ('take','check','release','cancel') OR p_wait_ms NOT BETWEEN 1 AND 15000 OR p_hold_ms NOT BETWEEN 100 AND 8000 OR p_grace_ms NOT BETWEEN 2000 AND 5000 THEN RAISE EXCEPTION 'invalid provider session admission'; END IF;
 INSERT INTO operations.provider_admission_ports(network,provider,port_id) VALUES(p_network,p_provider,p_port) ON CONFLICT DO NOTHING;
 SELECT * INTO state FROM operations.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'provider port network mismatch'; END IF;
 at:=clock_timestamp(); allowed:=false; token:=state.lease_token; usable_ms:=0; retry_after_ms:=100;
 IF p_action='check' THEN
  allowed:=state.lease_owner=p_owner AND state.lease_token=p_token AND state.usable_until>at;
  IF allowed THEN usable_ms:=greatest(1,floor(extract(epoch FROM state.usable_until-at)*1000)::integer); END IF;
  RETURN NEXT; RETURN;
 END IF;
 IF p_action='cancel' THEN
  DELETE FROM operations.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND owner=p_owner;
  allowed:=true; RETURN NEXT; RETURN;
 END IF;
 IF p_action='release' THEN
  IF state.lease_owner=p_owner AND state.lease_token=p_token THEN
   UPDATE operations.provider_admission_ports SET lease_owner='',usable_until=at,expires_at=at+make_interval(secs=>p_grace_ms/1000.0) WHERE network=p_network AND provider=p_provider AND port_id=p_port;
   allowed:=true;
  END IF;
  RETURN NEXT; RETURN;
 END IF;
 DELETE FROM operations.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND expires_at<=at;
 IF NOT EXISTS(SELECT FROM operations.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND owner=p_owner) THEN
  SELECT count(*) INTO waiting FROM operations.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port;
  IF waiting>=32 OR (p_class=4 AND (SELECT count(*) FROM operations.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND work_class=4)>=8) THEN
   UPDATE operations.provider_admission_ports SET sessions_rejected=sessions_rejected+1 WHERE network=p_network AND provider=p_provider AND port_id=p_port;
   retry_after_ms:=1000; RETURN NEXT; RETURN;
  END IF;
  INSERT INTO operations.provider_admission_waiters(network,provider,port_id,owner,work_class,expires_at) VALUES(p_network,p_provider,p_port,p_owner,p_class,at+make_interval(secs=>p_wait_ms/1000.0));
 END IF;
 -- Expiry fences the holder; it is not proof that a frozen or partitioned
 -- process's upstream socket closed. Reuse requires its orderly release or
 -- an owner-confirmed physical-termination receipt, never a runtime takeover.
 IF state.lease_owner<>'' AND state.expires_at<=at THEN
  retry_after_ms:=1000; RETURN NEXT; RETURN;
 END IF;
 IF state.expires_at>at OR state.cooldown_until>at THEN
  retry_after_ms:=greatest(1,least(250,ceil(extract(epoch FROM greatest(state.expires_at,state.cooldown_until)-at)*1000)::integer));
  RETURN NEXT; RETURN;
 END IF;
 -- Round robin between work classes, FIFO within each class. A public burst
 -- cannot win every reconnect; classes that are waiting take a bounded turn.
 SELECT owner INTO next_owner FROM operations.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port
 ORDER BY (work_class-state.last_class+4)%5,sequence LIMIT 1;
 IF next_owner<>p_owner THEN RETURN NEXT; RETURN; END IF;
 UPDATE operations.provider_admission_ports SET lease_token=lease_token+1,lease_owner=p_owner,lease_class=p_class,last_class=p_class,
 usable_until=at+make_interval(secs=>p_hold_ms/1000.0),expires_at=at+make_interval(secs=>(p_hold_ms+p_grace_ms)/1000.0),sessions_admitted=sessions_admitted+1
 WHERE network=p_network AND provider=p_provider AND port_id=p_port RETURNING lease_token INTO token;
 DELETE FROM operations.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND owner=p_owner;
 allowed:=true; usable_ms:=p_hold_ms; retry_after_ms:=0; RETURN NEXT;
END $_$;

CREATE FUNCTION operations.provider_session_confirm_terminated(p_network text, p_provider text, p_port text, p_owner text, p_token bigint, p_peer_closed boolean, p_confirmation text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
BEGIN
 IF p_peer_closed IS DISTINCT FROM true OR p_confirmation IS NULL OR p_confirmation !~ '^[a-f0-9]{64}$' THEN RAISE EXCEPTION 'physical termination confirmation is required'; END IF;
 PERFORM 1 FROM operations.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 IF p_provider='ogmios' AND EXISTS(SELECT FROM operations.provider_session_recovery_episodes WHERE network=p_network AND provider=p_provider AND port_id=p_port AND resolved_at IS NULL) THEN RETURN false; END IF;
 RETURN operations.provider_session_confirm_terminated_conservative(p_network,p_provider,p_port,p_owner,p_token,p_peer_closed,p_confirmation);
END $_$;

CREATE FUNCTION operations.provider_session_confirm_terminated_conservative(p_network text, p_provider text, p_port text, p_owner text, p_token bigint, p_peer_closed boolean, p_confirmation text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE state operations.provider_admission_ports; at timestamptz;
BEGIN
 IF p_peer_closed IS DISTINCT FROM true OR p_confirmation IS NULL OR p_confirmation !~ '^[a-f0-9]{64}$' THEN RAISE EXCEPTION 'physical termination confirmation is required'; END IF;
 SELECT * INTO state FROM operations.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 at:=clock_timestamp();
 IF NOT FOUND OR state.lease_owner<>p_owner OR state.lease_token<>p_token OR state.lease_owner='' OR state.expires_at>at THEN RETURN false; END IF;
 INSERT INTO operations.provider_session_recoveries(network,provider,port_id,token,owner,confirmation_sha256,confirming_role) VALUES(p_network,p_provider,p_port,p_token,p_owner,p_confirmation,session_user);
 UPDATE operations.provider_admission_ports SET lease_owner='',usable_until=at,expires_at=at+interval '2 seconds' WHERE network=p_network AND provider=p_provider AND port_id=p_port;
 RETURN true;
END $_$;

CREATE FUNCTION operations.provider_session_recovery_delay(p_attempts bigint) RETURNS integer
    LANGUAGE sql IMMUTABLE
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 SELECT CASE WHEN p_attempts>=8 THEN 300000 ELSE (1000::bigint << greatest(0,least(6,p_attempts-1))::integer)::integer END
$$;

CREATE FUNCTION operations.provider_session_recovery_failure(p_episode bigint, p_token bigint, p_kind text) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
DECLARE e operations.provider_session_recovery_episodes; a operations.provider_session_recovery_attempts; at timestamptz; retry timestamptz; escalate boolean;
BEGIN
 IF p_kind IS NULL OR p_kind NOT IN ('throttled','transport','auth','protocol','release_failed','close_failed','abandoned') THEN RAISE EXCEPTION 'invalid provider recovery outcome'; END IF;
 SELECT * INTO e FROM operations.provider_session_recovery_episodes WHERE id=p_episode AND resolved_at IS NULL FOR UPDATE;
 IF NOT FOUND OR e.candidate_token<>p_token THEN RAISE EXCEPTION 'provider recovery candidate changed'; END IF;
 SELECT * INTO a FROM operations.provider_session_recovery_attempts WHERE episode_id=e.id AND token=p_token FOR UPDATE;
 IF NOT FOUND OR 'ready'=ANY(a.outcomes) THEN RAISE EXCEPTION 'provider recovery attempt changed'; END IF;
 IF p_kind=ANY(a.outcomes) THEN RETURN; END IF;
 at:=clock_timestamp();
 retry:=coalesce(a.finished_at,at)+make_interval(secs=>operations.provider_session_recovery_delay(e.attempts)/1000.0);
 IF p_kind='throttled' THEN
  retry:=greatest(retry,at+interval '30 seconds');
  UPDATE operations.provider_admission_ports SET cooldown_until=greatest(cooldown_until,at+interval '30 seconds') WHERE network=e.network AND provider=e.provider AND port_id=e.port_id;
 END IF;
 escalate:=e.attempts>=8 OR p_kind IN ('auth','protocol') OR e.escalated_at IS NOT NULL;
 IF escalate THEN retry:=greatest(retry,coalesce(a.finished_at,at)+interval '5 minutes'); END IF;
 UPDATE operations.provider_session_recovery_attempts SET outcomes=array_append(outcomes,p_kind),finished_at=coalesce(finished_at,at) WHERE episode_id=e.id AND token=p_token;
 UPDATE operations.provider_session_recovery_episodes SET state=CASE WHEN escalate THEN 'escalated' ELSE 'retrying' END,
 next_retry_at=greatest(next_retry_at,retry),escalated_at=CASE WHEN escalate THEN coalesce(escalated_at,at) ELSE escalated_at END,updated_at=at WHERE id=e.id;
END $$;

CREATE FUNCTION operations.provider_session_recovery_metrics() RETURNS TABLE(network text, provider text, open_episodes bigint, connecting bigint, retrying bigint, escalated bigint, resolved bigint, attempts bigint, physical_closure_proved boolean, billing_known boolean)
    LANGUAGE sql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
 SELECT e.network,e.provider,count(*) FILTER(WHERE e.resolved_at IS NULL),count(*) FILTER(WHERE e.state='connecting'),count(*) FILTER(WHERE e.state='retrying'),count(*) FILTER(WHERE e.resolved_at IS NULL AND e.escalated_at IS NOT NULL),count(*) FILTER(WHERE e.resolved_at IS NOT NULL),coalesce(sum(e.attempts),0)::bigint,false,false FROM operations.provider_session_recovery_episodes e GROUP BY e.network,e.provider
$$;

CREATE FUNCTION operations.provider_session_recovery_prune() RETURNS integer
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $$
DECLARE removed integer;
BEGIN
 WITH picked AS (SELECT id FROM operations.provider_session_recovery_episodes WHERE resolved_at<clock_timestamp()-interval '30 days' ORDER BY resolved_at,id FOR UPDATE SKIP LOCKED LIMIT 32),
 deleted AS (DELETE FROM operations.provider_session_recovery_episodes e USING picked p WHERE e.id=p.id RETURNING e.id)
 SELECT count(*)::integer INTO removed FROM deleted;
 RETURN removed;
END $$;

CREATE TABLE application.loyalty_credits (
    program_id text NOT NULL,
    network text NOT NULL,
    body_hash text NOT NULL,
    actor text NOT NULL,
    slot bigint NOT NULL,
    block_hash text NOT NULL
);

CREATE TABLE application.loyalty_programs (
    id text NOT NULL,
    network text NOT NULL,
    activation_slot bigint NOT NULL,
    activation_hash text NOT NULL,
    enabled boolean DEFAULT false NOT NULL,
    health text DEFAULT 'awaiting-activation'::text NOT NULL,
    stable_slot bigint DEFAULT 0 NOT NULL,
    stable_hash text DEFAULT ''::text NOT NULL,
    stable_updated_at timestamp with time zone,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT loyalty_programs_activation_hash_check CHECK ((activation_hash ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT loyalty_programs_activation_slot_check CHECK ((activation_slot >= 0)),
    CONSTRAINT loyalty_programs_health_check CHECK ((health = ANY (ARRAY['awaiting-activation'::text, 'healthy'::text, 'suspended'::text]))),
    CONSTRAINT loyalty_programs_id_check CHECK (((length(id) >= 1) AND (length(id) <= 120))),
    CONSTRAINT loyalty_programs_network_check CHECK ((network = ANY (ARRAY['mainnet'::text, 'preprod'::text, 'preview'::text])))
);

CREATE TABLE application.media (
    object_bucket text NOT NULL CHECK (length(object_bucket) BETWEEN 3 AND 63),
    id text NOT NULL,
    content_type text NOT NULL,
    object_key text,
    object_version_id text,
    content_hash text,
    size_bytes bigint
);

CREATE TABLE application.request_rate_limits (
    key text NOT NULL,
    window_start bigint NOT NULL,
    hits bigint NOT NULL,
    CONSTRAINT request_rate_limits_hits_check CHECK ((hits > 0))
);

CREATE TABLE application.signed_write_receipts (
    id text NOT NULL,
    created_at bigint NOT NULL
);

CREATE TABLE authorizer.fee_authorizations (
    network text NOT NULL,
    body_hash text NOT NULL,
    quote_id text NOT NULL,
    state text NOT NULL,
    wallet_cbor text NOT NULL,
    signed_cbor text,
    authorization_witness text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    lease_token text,
    lease_until timestamp with time zone,
    CONSTRAINT fee_authorizations_body_hash_check CHECK ((body_hash ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT fee_authorizations_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'authorized'::text, 'submitted'::text])))
);

CREATE TABLE authorizer.loyalty_candidates (
    network text NOT NULL,
    body_hash text NOT NULL,
    program_id text NOT NULL,
    quote_id text NOT NULL,
    actor text NOT NULL,
    identity_verified boolean NOT NULL,
    action text NOT NULL,
    expires_at_slot bigint NOT NULL,
    status text DEFAULT 'pending'::text NOT NULL,
    stable_slot bigint,
    stable_hash text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT loyalty_candidates_body_hash_check CHECK ((body_hash ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT loyalty_candidates_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'confirmed'::text, 'failed'::text, 'invalidated'::text])))
);

CREATE TABLE authorizer.loyalty_challenges (
    id text NOT NULL,
    network text NOT NULL,
    payment_address text NOT NULL,
    signing_address text NOT NULL,
    actor text NOT NULL,
    message text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    consumed_at timestamp with time zone
);

CREATE TABLE authorizer.loyalty_payment_challenges (
    id text NOT NULL,
    network text NOT NULL,
    session_hash text NOT NULL,
    actor text NOT NULL,
    active_payment_address text NOT NULL,
    holding_address text NOT NULL,
    message text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    consumed_at timestamp with time zone
);

CREATE TABLE authorizer.loyalty_payment_receipts (
    id text NOT NULL,
    network text NOT NULL,
    session_hash text NOT NULL,
    actor text NOT NULL,
    active_payment_address text NOT NULL,
    holding_address text NOT NULL,
    payment_key_hash text NOT NULL,
    expires_at timestamp with time zone NOT NULL
);

CREATE TABLE authorizer.loyalty_quotes (
    id text NOT NULL,
    program_id text NOT NULL,
    network text NOT NULL,
    release_id text NOT NULL,
    payment_address text NOT NULL,
    actor text NOT NULL,
    identity_verified boolean NOT NULL,
    action text NOT NULL,
    asset_count integer NOT NULL,
    operation_fingerprint text NOT NULL,
    confirmed_count bigint NOT NULL,
    tier integer NOT NULL,
    service_lovelace bigint NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    expires_at_slot bigint NOT NULL,
    body_hash text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    holder_snapshot jsonb DEFAULT '{}'::jsonb NOT NULL,
    benefits_config_version text DEFAULT ''::text NOT NULL,
    revoked_at timestamp with time zone,
    CONSTRAINT loyalty_quotes_asset_count_check CHECK (((asset_count >= 1) AND (asset_count <= 10))),
    CONSTRAINT loyalty_quotes_body_hash_check CHECK ((body_hash ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT loyalty_quotes_confirmed_count_check CHECK ((confirmed_count >= 0)),
    CONSTRAINT loyalty_quotes_service_lovelace_check CHECK ((service_lovelace >= 0)),
    CONSTRAINT loyalty_quotes_tier_check CHECK (((tier >= 0) AND (tier <= 3)))
);

CREATE TABLE authorizer.loyalty_sessions (
    token_hash text NOT NULL,
    network text NOT NULL,
    payment_address text NOT NULL,
    actor text NOT NULL,
    expires_at timestamp with time zone NOT NULL
);

CREATE TABLE catalogue.activity (
    chain text NOT NULL,
    id text NOT NULL,
    policy_id text NOT NULL,
    unit text,
    at_ms bigint DEFAULT 0 NOT NULL,
    kind text NOT NULL,
    body jsonb NOT NULL
);

CREATE TABLE catalogue.activity_members (
    chain text NOT NULL,
    activity_id text NOT NULL,
    role text NOT NULL,
    payout_index integer NOT NULL,
    unit text NOT NULL,
    policy_id text NOT NULL,
    quantity text NOT NULL,
    CONSTRAINT activity_members_check CHECK (((quantity ~ '^[1-9][0-9]{0,23}$'::text) AND ((quantity)::numeric <=
CASE
    WHEN (role = 'offered'::text) THEN '18446744073709551615'::numeric
    ELSE '4722366482869645213440'::numeric
END))),
    CONSTRAINT activity_members_check1 CHECK ((((role = 'requested-policy'::text) AND (unit = ''::text)) OR ((unit ~ '^[a-f0-9]{56}([a-f0-9]{2}){0,32}$'::text) AND ("left"(unit, 56) = policy_id)))),
    CONSTRAINT activity_members_payout_index_check CHECK ((payout_index >= '-1'::integer)),
    CONSTRAINT activity_members_policy_id_check CHECK ((policy_id ~ '^[a-f0-9]{56}$'::text)),
    CONSTRAINT activity_members_role_check CHECK ((role = ANY (ARRAY['offered'::text, 'requested'::text, 'requested-policy'::text, 'traded'::text])))
);

CREATE TABLE catalogue.assets (
    chain text NOT NULL,
    unit text NOT NULL,
    policy_id text NOT NULL,
    asset_name text DEFAULT ''::text NOT NULL,
    quantity text,
    complete boolean,
    fetched_at bigint DEFAULT 0 NOT NULL,
    created_at_slot bigint,
    name text,
    collection_stem text DEFAULT ''::text NOT NULL,
    image text,
    body jsonb NOT NULL
);

CREATE TABLE catalogue.chain_history_assets (
    unit text NOT NULL,
    policy_id text NOT NULL,
    quantity numeric NOT NULL,
    first_slot bigint NOT NULL,
    updated_slot bigint NOT NULL,
    metadata jsonb DEFAULT '{}'::jsonb NOT NULL,
    metadata_positions jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT chain_history_assets_quantity_check CHECK ((quantity >= (0)::numeric))
);

CREATE TABLE catalogue.chain_history_datums (
    hash text NOT NULL,
    cbor text,
    archive_record_id bigint,
    CONSTRAINT chain_history_datum_recovery CHECK (((cbor IS NOT NULL) OR (archive_record_id IS NOT NULL)))
);

CREATE TABLE catalogue.chain_history_outputs (
    outref text NOT NULL,
    transaction_id text NOT NULL,
    output_index integer NOT NULL,
    address text NOT NULL,
    created_slot bigint NOT NULL,
    spent_slot bigint,
    spend_tx text,
    units text[] NOT NULL,
    body jsonb NOT NULL,
    created_tx_index integer,
    spent_tx_index integer,
    CONSTRAINT chain_history_outputs_created_tx_index_check CHECK ((created_tx_index >= 0)),
    CONSTRAINT chain_history_outputs_spent_tx_index_check CHECK ((spent_tx_index >= 0))
);

CREATE TABLE catalogue.chain_history_transactions (
    transaction_id text NOT NULL,
    slot bigint NOT NULL,
    outputs jsonb NOT NULL,
    reference_inputs jsonb,
    transaction_index integer,
    spends_inputs boolean DEFAULT false NOT NULL,
    required_extra_signatories jsonb,
    spending_inputs jsonb,
    spending_redeemers jsonb,
    transaction_mint jsonb,
    minting_redeemers jsonb,
    validity_interval jsonb,
    transaction_fee text,
    CONSTRAINT chain_history_transactions_minting_redeemers_check CHECK (((minting_redeemers IS NULL) OR (jsonb_typeof(minting_redeemers) = 'object'::text))),
    CONSTRAINT chain_history_transactions_reference_inputs_check CHECK (((reference_inputs IS NULL) OR (jsonb_typeof(reference_inputs) = 'array'::text))),
    CONSTRAINT chain_history_transactions_required_extra_signatories_check CHECK (((required_extra_signatories IS NULL) OR (jsonb_typeof(required_extra_signatories) = 'array'::text))),
    CONSTRAINT chain_history_transactions_spending_inputs_check CHECK (((spending_inputs IS NULL) OR (jsonb_typeof(spending_inputs) = 'array'::text))),
    CONSTRAINT chain_history_transactions_spending_redeemers_check CHECK (((spending_redeemers IS NULL) OR (jsonb_typeof(spending_redeemers) = 'object'::text))),
    CONSTRAINT chain_history_transactions_transaction_fee_check CHECK (((transaction_fee IS NULL) OR ((transaction_fee ~ '^(0|[1-9][0-9]{0,19})$'::text) AND ((transaction_fee)::numeric <= '18446744073709551615'::numeric)))),
    CONSTRAINT chain_history_transactions_transaction_index_check CHECK ((transaction_index >= 0)),
    CONSTRAINT chain_history_transactions_transaction_mint_check CHECK (((transaction_mint IS NULL) OR (jsonb_typeof(transaction_mint) = 'object'::text))),
    CONSTRAINT chain_history_transactions_validity_interval_check CHECK (((validity_interval IS NULL) OR (jsonb_typeof(validity_interval) = 'object'::text)))
);

CREATE TABLE catalogue.collections (
    chain text NOT NULL,
    policy_id text NOT NULL,
    title text DEFAULT ''::text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    logo text DEFAULT ''::text NOT NULL,
    banner text DEFAULT ''::text NOT NULL,
    socials jsonb DEFAULT '{}'::jsonb NOT NULL,
    owner_address text DEFAULT ''::text NOT NULL,
    owner_stake_key text DEFAULT ''::text NOT NULL,
    royalty_bps integer,
    title_owner_set boolean,
    media_owner_set boolean,
    cms_revision bigint DEFAULT 0 NOT NULL,
    floor_lovelace text,
    best_bid_lovelace text,
    asset_count integer,
    nft_count integer,
    on_chain_asset_count integer,
    metadata_standard text,
    first_mint_at text,
    last_mint_at text,
    assets_complete boolean,
    catalog_epoch integer,
    last_synced_at text,
    sync_status text,
    catalog_etag text,
    catalog_cursor_slot bigint,
    policy_locked boolean,
    volume_lovelace text,
    catalog_retryable_errors integer,
    catalog_gap_parked boolean,
    catalog_window jsonb,
    updated_at bigint DEFAULT 0 NOT NULL,
    body jsonb NOT NULL,
    CONSTRAINT collections_royalty_bps_range CHECK (((royalty_bps IS NULL) OR ((royalty_bps >= 0) AND (royalty_bps <= 10000))))
);

CREATE TABLE catalogue.listings (
    chain text NOT NULL,
    id text NOT NULL,
    collection_policy_id text NOT NULL,
    unit text NOT NULL,
    seller text DEFAULT ''::text NOT NULL,
    seller_stake text,
    price_num numeric DEFAULT 0 NOT NULL,
    listed_at_ms bigint DEFAULT 0 NOT NULL,
    needs_meta boolean DEFAULT false NOT NULL,
    run_id text DEFAULT ''::text NOT NULL,
    body jsonb NOT NULL
);

CREATE TABLE catalogue.market_order_members (
    chain text NOT NULL,
    document_kind text NOT NULL,
    document_id text NOT NULL,
    order_id text NOT NULL,
    role text NOT NULL,
    payout_index integer NOT NULL,
    unit text NOT NULL,
    policy_id text NOT NULL,
    quantity text NOT NULL,
    CONSTRAINT market_order_members_check CHECK (((quantity ~ '^[1-9][0-9]{0,23}$'::text) AND ((quantity)::numeric <=
CASE
    WHEN (role = 'offered'::text) THEN '18446744073709551615'::numeric
    ELSE '4722366482869645213440'::numeric
END))),
    CONSTRAINT market_order_members_check1 CHECK ((((role = 'requested-policy'::text) AND (unit = ''::text)) OR ((unit ~ '^[a-f0-9]{56}([a-f0-9]{2}){0,32}$'::text) AND ("left"(unit, 56) = policy_id)))),
    CONSTRAINT market_order_members_document_kind_check CHECK ((document_kind = ANY (ARRAY['listings'::text, 'offers'::text]))),
    CONSTRAINT market_order_members_payout_index_check CHECK ((payout_index >= '-1'::integer)),
    CONSTRAINT market_order_members_policy_id_check CHECK ((policy_id ~ '^[a-f0-9]{56}$'::text)),
    CONSTRAINT market_order_members_role_check CHECK ((role = ANY (ARRAY['offered'::text, 'requested'::text, 'requested-policy'::text])))
);

CREATE VIEW catalogue.market_listing_assets WITH (security_invoker='true') AS
 SELECT l.chain,
    l.id,
    l.collection_policy_id,
    l.unit,
    l.seller,
    l.seller_stake,
    l.price_num,
    l.listed_at_ms,
    l.needs_meta,
    l.run_id,
    l.body
   FROM catalogue.listings l
  WHERE (NOT (l.body ? 'marketOrder'::text))
UNION ALL
 SELECT l.chain,
    l.id,
    m.policy_id AS collection_policy_id,
    m.unit,
    l.seller,
    l.seller_stake,
    l.price_num,
    l.listed_at_ms,
    l.needs_meta,
    l.run_id,
    (((l.body - ARRAY['name'::text, 'image'::text, 'files'::text, 'description'::text, 'traits'::text]) || jsonb_build_object('orderId', m.order_id, 'projectionId', ((l.id || ':'::text) || m.unit), 'priceScope',
        CASE
            WHEN catalogue.market_order_scalar_nft_price(l.body) THEN 'asset'::text
            ELSE 'order'::text
        END, 'collectionPolicyId', m.policy_id, 'asset', jsonb_build_object('unit', m.unit, 'policyId', m.policy_id, 'assetName', substr(m.unit, 57), 'quantity', m.quantity), 'name', COALESCE(NULLIF(a.name, ''::text), substr(m.unit, 57)), 'image', COALESCE(a.image, ''::text))) || jsonb_strip_nulls(jsonb_build_object('files', (a.body -> 'files'::text), 'description', (a.body -> 'description'::text), 'traits', (a.body -> 'traits'::text)))) AS body
   FROM ((catalogue.market_order_members m
     JOIN catalogue.listings l ON (((l.chain = m.chain) AND (l.id = m.document_id))))
     LEFT JOIN catalogue.assets a ON (((a.chain = l.chain) AND (a.unit = m.unit))))
  WHERE ((m.document_kind = 'listings'::text) AND (m.role = 'offered'::text) AND (l.body ? 'marketOrder'::text));

CREATE VIEW catalogue.market_listing_cards WITH (security_invoker='true') AS
 SELECT l.chain,
    l.id,
    COALESCE(p.collection_policy_id, l.collection_policy_id) AS collection_policy_id,
    COALESCE(p.unit, l.unit) AS unit,
    l.seller,
    l.seller_stake,
    l.price_num,
    l.listed_at_ms,
    l.needs_meta,
    l.run_id,
    COALESCE(p.body, l.body) AS body
   FROM (catalogue.listings l
     LEFT JOIN LATERAL ( SELECT projected.unit,
            projected.collection_policy_id,
            projected.body
           FROM (catalogue.market_listing_assets projected
             JOIN catalogue.assets a ON (((a.chain = projected.chain) AND (a.unit = projected.unit))))
          WHERE ((projected.chain = l.chain) AND (projected.id = l.id) AND (l.body ? 'marketOrder'::text) AND (a.quantity = '1'::text) AND ("left"(lower(a.asset_name), 8) <> ALL (ARRAY['000643b0'::text, '0014df10'::text, '001bc280'::text])))
          ORDER BY projected.unit
         LIMIT 1) p ON ((l.body ? 'marketOrder'::text)))
  WHERE ((NOT (l.body ? 'marketOrder'::text)) OR (p.unit IS NOT NULL));

CREATE TABLE catalogue.offers (
    chain text NOT NULL,
    id text NOT NULL,
    policy_id text NOT NULL,
    unit text DEFAULT ''::text NOT NULL,
    kind text NOT NULL,
    run_id text DEFAULT ''::text NOT NULL,
    amount_lovelace text DEFAULT '0'::text NOT NULL,
    body jsonb NOT NULL
);

CREATE VIEW catalogue.market_offer_targets WITH (security_invoker='true') AS
 SELECT o.chain,
    o.id,
    o.policy_id,
    o.unit,
    o.kind,
    o.run_id,
    o.amount_lovelace,
    o.body
   FROM catalogue.offers o
  WHERE (NOT (o.body ? 'marketOrder'::text))
UNION ALL
 SELECT o.chain,
    o.id,
    m.policy_id,
    m.unit,
        CASE
            WHEN (m.unit = ''::text) THEN 'collection'::text
            ELSE 'asset'::text
        END AS kind,
    o.run_id,
    o.amount_lovelace,
    (((o.body - 'assetName'::text) || jsonb_build_object('orderId', ((o.body -> 'marketOrder'::text) ->> 'orderId'::text), 'projectionId', ((o.id || ':'::text) ||
        CASE
            WHEN (m.unit = ''::text) THEN ('policy:'::text || m.policy_id)
            ELSE m.unit
        END), 'priceScope',
        CASE
            WHEN catalogue.market_order_scalar_nft_price(o.body) THEN 'asset'::text
            ELSE 'order'::text
        END, 'policyId', m.policy_id, 'kind',
        CASE
            WHEN (m.unit = ''::text) THEN 'collection'::text
            ELSE 'asset'::text
        END)) ||
        CASE
            WHEN (m.unit <> ''::text) THEN jsonb_build_object('assetName', substr(m.unit, 57))
            ELSE '{}'::jsonb
        END) AS body
   FROM (( SELECT DISTINCT market_order_members.chain,
            market_order_members.document_id,
            market_order_members.unit,
            market_order_members.policy_id
           FROM catalogue.market_order_members
          WHERE ((market_order_members.document_kind = 'offers'::text) AND (market_order_members.role = ANY (ARRAY['requested'::text, 'requested-policy'::text])))) m
     JOIN catalogue.offers o ON (((o.chain = m.chain) AND (o.id = m.document_id))))
  WHERE (o.body ? 'marketOrder'::text);

CREATE TABLE catalogue.sale_members (
    chain text NOT NULL,
    sale_id text NOT NULL,
    unit text NOT NULL,
    policy_id text NOT NULL,
    quantity text NOT NULL,
    CONSTRAINT sale_members_check CHECK ((policy_id = "left"(unit, 56))),
    CONSTRAINT sale_members_quantity_check CHECK (((quantity ~ '^[1-9][0-9]{0,23}$'::text) AND ((quantity)::numeric <= '4722366482869645213440'::numeric))),
    CONSTRAINT sale_members_unit_check CHECK ((unit ~ '^[a-f0-9]{56}([a-f0-9]{2}){0,32}$'::text))
);

CREATE TABLE catalogue.sales (
    chain text NOT NULL,
    id text NOT NULL,
    collection_policy_id text NOT NULL,
    unit text NOT NULL,
    sold_at_ms bigint DEFAULT 0 NOT NULL,
    price_lovelace text DEFAULT '0'::text NOT NULL,
    body jsonb NOT NULL
);

CREATE VIEW catalogue.market_sale_assets WITH (security_invoker='true') AS
 SELECT s.chain,
    s.id,
    s.collection_policy_id,
    s.unit,
    s.sold_at_ms,
    s.price_lovelace,
    s.body
   FROM catalogue.sales s
  WHERE (COALESCE((s.body ->> 'priceScope'::text), ''::text) <> 'order'::text)
UNION ALL
 SELECT s.chain,
    s.id,
    m.policy_id AS collection_policy_id,
    m.unit,
    s.sold_at_ms,
    s.price_lovelace,
    ((s.body - ARRAY['name'::text, 'image'::text]) || jsonb_build_object('projectionId', ((s.id || ':'::text) || m.unit), 'collectionPolicyId', m.policy_id, 'asset', jsonb_build_object('unit', m.unit, 'policyId', m.policy_id, 'assetName', substr(m.unit, 57), 'quantity', m.quantity), 'name', COALESCE(NULLIF(a.name, ''::text), substr(m.unit, 57)), 'image', COALESCE(a.image, ''::text))) AS body
   FROM ((catalogue.sale_members m
     JOIN catalogue.sales s ON (((s.chain = m.chain) AND (s.id = m.sale_id))))
     LEFT JOIN catalogue.assets a ON (((a.chain = s.chain) AND (a.unit = m.unit))))
  WHERE ((s.body ->> 'priceScope'::text) = 'order'::text);

CREATE VIEW catalogue.market_sale_cards WITH (security_invoker='true') AS
 SELECT s.chain,
    s.id,
    s.collection_policy_id,
    COALESCE(p.unit, s.unit) AS unit,
    s.sold_at_ms,
    s.price_lovelace,
    (COALESCE(p.body, s.body) || jsonb_build_object('collectionPolicyId', s.collection_policy_id)) AS body
   FROM (catalogue.sales s
     LEFT JOIN LATERAL ( SELECT projected.unit,
            projected.body
           FROM (catalogue.market_sale_assets projected
             JOIN catalogue.assets a ON (((a.chain = projected.chain) AND (a.unit = projected.unit))))
          WHERE ((projected.chain = s.chain) AND (projected.id = s.id) AND ((s.body ->> 'priceScope'::text) = 'order'::text) AND (a.quantity = '1'::text) AND ("left"(lower(a.asset_name), 8) <> ALL (ARRAY['000643b0'::text, '0014df10'::text, '001bc280'::text])))
          ORDER BY projected.unit
         LIMIT 1) p ON (((s.body ->> 'priceScope'::text) = 'order'::text)))
  WHERE ((COALESCE((s.body ->> 'priceScope'::text), ''::text) <> 'order'::text) OR (p.unit IS NOT NULL));

CREATE TABLE catalogue.market_volume_totals (
    chain text NOT NULL,
    policy_id text NOT NULL,
    volume_lovelace numeric DEFAULT 0 NOT NULL
);

CREATE TABLE catalogue.spent_market_outputs (
    outref text NOT NULL,
    spend_tx text NOT NULL,
    spent_slot bigint NOT NULL
);

CREATE TABLE console_auth.attempts (
    client_hash text NOT NULL,
    window_start timestamp with time zone NOT NULL,
    attempts integer NOT NULL,
    CONSTRAINT attempts_attempts_check CHECK (((attempts >= 1) AND (attempts <= 8))),
    CONSTRAINT attempts_client_hash_check CHECK ((client_hash ~ '^[0-9a-f]{64}$'::text))
);

CREATE TABLE console_auth.sessions (
    token_hash text NOT NULL,
    credential_version text NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT sessions_credential_version_check CHECK ((credential_version ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT sessions_token_hash_check CHECK ((token_hash ~ '^[0-9a-f]{64}$'::text))
);

CREATE VIEW console_observe.catalog_summary AS
 SELECT chain,
    count(*) AS policies,
    count(*) FILTER (WHERE assets_complete) AS complete,
    count(*) FILTER (WHERE (assets_complete IS NOT TRUE)) AS incomplete,
    COALESCE(sum(catalog_retryable_errors), (0)::bigint) AS retryable_errors,
    count(*) FILTER (WHERE catalog_gap_parked) AS parked
   FROM catalogue.collections
  GROUP BY chain;

CREATE TABLE operations.block_cursors (
    chain text NOT NULL,
    height integer NOT NULL,
    slot bigint NOT NULL,
    block_hash text NOT NULL,
    updated_at bigint NOT NULL
);

CREATE VIEW console_observe.cursors AS
 SELECT chain,
    height,
    slot,
    updated_at
   FROM operations.block_cursors;

CREATE VIEW console_observe.database_indexes AS
 SELECT (((s.schemaname)::text || '.'::text) || (s.indexrelname)::text) AS key,
    (((s.schemaname)::text || '.'::text) || (s.relname)::text) AS "tableKey",
    s.schemaname,
    s.relname,
    s.indexrelname,
    pg_relation_size((s.indexrelid)::regclass) AS bytes,
    s.idx_scan AS scans,
    s.idx_tup_read AS "tuplesRead",
    s.idx_tup_fetch AS "tuplesFetched",
    i.indisvalid AS valid,
    i.indisready AS ready,
    i.indisunique AS "unique",
    i.indisprimary AS "primary"
   FROM (pg_stat_user_indexes s
     JOIN pg_index i ON ((i.indexrelid = s.indexrelid)))
  WHERE (s.schemaname = ANY (ARRAY['catalogue'::name,'application'::name,'operations'::name,'authorizer'::name,'console_auth'::name,'console_observe'::name]));

CREATE VIEW console_observe.database_summary AS
 SELECT current_database() AS database,
    pg_database_size(current_database()) AS "logicalBytes",
    numbackends AS connections,
    xact_commit AS "transactionsCommitted",
    xact_rollback AS "transactionsRolledBack",
    blks_read AS "blocksRead",
    blks_hit AS "blocksHit",
    deadlocks,
    temp_bytes AS "temporaryBytes",
    stats_reset AS "statsResetAt"
   FROM pg_stat_database
  WHERE (datname = current_database());

CREATE VIEW console_observe.database_tables AS
 SELECT (((s.schemaname)::text || '.'::text) || (s.relname)::text) AS key,
    s.schemaname,
    s.relname,
    s.n_live_tup AS "estimatedLiveRows",
    s.n_dead_tup AS "estimatedDeadRows",
    s.last_autovacuum AS "lastAutovacuum",
    s.last_autoanalyze AS "lastAutoanalyze",
    pg_total_relation_size((s.relid)::regclass) AS "totalBytes",
    pg_relation_size((s.relid)::regclass) AS "tableBytes",
    pg_indexes_size((s.relid)::regclass) AS "indexBytes",
        CASE
            WHEN (c.reltoastrelid = (0)::oid) THEN (0)::bigint
            ELSE pg_total_relation_size((c.reltoastrelid)::regclass)
        END AS "toastBytes",
    s.seq_scan AS "sequentialScans",
    s.seq_tup_read AS "sequentialRowsRead",
    s.idx_scan AS "indexScans",
    s.idx_tup_fetch AS "indexRowsFetched",
    s.n_tup_ins AS inserts,
    s.n_tup_upd AS updates,
    s.n_tup_del AS deletes,
    s.n_tup_hot_upd AS "hotUpdates",
    s.n_mod_since_analyze AS "modifiedSinceAnalyze",
    s.n_ins_since_vacuum AS "insertsSinceVacuum",
    s.last_vacuum AS "lastVacuum",
    s.last_analyze AS "lastAnalyze",
    s.vacuum_count AS "vacuumCount",
    s.autovacuum_count AS "autovacuumCount",
    s.analyze_count AS "analyzeCount",
    s.autoanalyze_count AS "autoanalyzeCount",
        CASE
            WHEN (c.relfrozenxid <> '0'::xid) THEN age(c.relfrozenxid)
            ELSE NULL::integer
        END AS "xidAge"
   FROM (pg_stat_user_tables s
     JOIN pg_class c ON ((c.oid = s.relid)))
  WHERE (s.schemaname = ANY (ARRAY['catalogue'::name,'application'::name,'operations'::name,'authorizer'::name,'console_auth'::name,'console_observe'::name]));

CREATE TABLE operations.accepted_unavailable_datums (
    chain text DEFAULT 'cardano'::text NOT NULL,
    outref text NOT NULL,
    datum_hash text NOT NULL,
    address text NOT NULL,
    cohort text NOT NULL,
    evidence text NOT NULL,
    accepted_at timestamp with time zone DEFAULT now() NOT NULL,
    revealed_at timestamp with time zone,
    CONSTRAINT accepted_unavailable_datums_address_check CHECK ((length(address) > 0)),
    CONSTRAINT accepted_unavailable_datums_chain_check CHECK ((chain = 'cardano'::text)),
    CONSTRAINT accepted_unavailable_datums_cohort_check CHECK ((length(cohort) > 0)),
    CONSTRAINT accepted_unavailable_datums_datum_hash_check CHECK ((datum_hash ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT accepted_unavailable_datums_evidence_check CHECK ((length(evidence) > 0)),
    CONSTRAINT accepted_unavailable_datums_outref_check CHECK ((outref ~ '^[0-9a-f]{64}#[0-9]+$'::text))
);

CREATE VIEW console_observe.pipeline_accepted_datums AS
 SELECT outref,
    datum_hash,
    cohort,
    accepted_at,
    revealed_at,
    (NOT (EXISTS ( SELECT
           FROM catalogue.chain_history_datums d
          WHERE (d.hash = a.datum_hash)))) AS pending
   FROM operations.accepted_unavailable_datums a;

CREATE TABLE operations.index_sync_failures (
    id text NOT NULL,
    chain text NOT NULL,
    pipeline text NOT NULL,
    entity_type text NOT NULL,
    entity_key text NOT NULL,
    reason text NOT NULL,
    retryable boolean NOT NULL,
    attempts integer NOT NULL,
    first_failed_at bigint NOT NULL,
    last_failed_at bigint NOT NULL,
    resolved_at bigint,
    policy_id text,
    policy_shard smallint,
    venue_address text,
    body jsonb NOT NULL
);

CREATE TABLE operations.indexer_jobs (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    queue text NOT NULL,
    payload jsonb NOT NULL,
    idempotency_key text,
    run_at timestamp with time zone DEFAULT now() NOT NULL,
    locked_until timestamp with time zone,
    claim_token bigint DEFAULT 0 NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    max_attempts integer DEFAULT 6 NOT NULL,
    last_error text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    finished_at timestamp with time zone,
    recovery_attempt integer DEFAULT 0 NOT NULL,
    waiting_datum_hash text,
    waiting_datum_outref text,
    detail_pruned_at timestamp with time zone,
    CONSTRAINT indexer_jobs_recovery_attempt_check CHECK (((recovery_attempt >= 0) AND (recovery_attempt <= 3))),
    CONSTRAINT indexer_jobs_waiting_datum_hash_check CHECK (((waiting_datum_hash IS NULL) OR (waiting_datum_hash ~ '^[0-9a-f]{64}$'::text))),
    CONSTRAINT indexer_jobs_waiting_datum_outref_check CHECK (((waiting_datum_outref IS NULL) OR (waiting_datum_outref ~ '^[0-9a-f]{64}#[0-9]+$'::text)))
);

CREATE TABLE operations.queue_failures (
    job_id uuid NOT NULL,
    queue text NOT NULL,
    payload jsonb NOT NULL,
    idempotency_key text,
    failed_at timestamp with time zone DEFAULT now() NOT NULL,
    resolved_at timestamp with time zone,
    parked_at timestamp with time zone,
    detail_pruned_at timestamp with time zone
);

CREATE VIEW console_observe.failures AS
 WITH queue_identities AS (
         SELECT f.job_id,
            f.queue,
            f.failed_at,
            f.parked_at,
            j.attempts,
            j.recovery_attempt,
            (EXISTS ( SELECT
                   FROM console_observe.pipeline_accepted_datums a
                  WHERE ((a.outref = COALESCE(j.waiting_datum_outref,
                        CASE
                            WHEN ((j.queue = 'market-indexer-item'::text) AND (j.idempotency_key ~~ 'market-datum:%'::text)) THEN SUBSTRING(j.idempotency_key FROM 14)
                            ELSE NULL::text
                        END)) AND (a.datum_hash = COALESCE(j.waiting_datum_hash,
                        CASE
                            WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                            ELSE NULL::text
                        END)) AND a.pending))) AS dormant,
                CASE
                    WHEN ((f.payload ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text) THEN (f.payload ->> 'policy'::text)
                    ELSE NULL::text
                END AS policy_id,
                CASE
                    WHEN ((f.payload ->> 'unit'::text) ~ '^[0-9a-f]{56,120}$'::text) THEN (f.payload ->> 'unit'::text)
                    ELSE NULL::text
                END AS unit,
                CASE
                    WHEN ((f.payload ->> 'address'::text) ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text) THEN (f.payload ->> 'address'::text)
                    ELSE NULL::text
                END AS venue_address
           FROM (operations.queue_failures f
             JOIN operations.indexer_jobs j ON ((j.id = f.job_id)))
          WHERE (f.resolved_at IS NULL)
        )
 SELECT ('sync:'::text || index_sync_failures.id) AS key,
    'sync'::text AS source,
    index_sync_failures.chain,
    index_sync_failures.pipeline,
    NULL::text AS queue,
    index_sync_failures.entity_type,
    index_sync_failures.entity_key,
    (index_sync_failures.retryable AND (NOT ((index_sync_failures.chain = 'cardano'::text) AND (index_sync_failures.pipeline = 'market'::text) AND (index_sync_failures.entity_type = 'market_datum'::text) AND (EXISTS ( SELECT
           FROM console_observe.pipeline_accepted_datums a
          WHERE ((a.outref = index_sync_failures.entity_key) AND (a.datum_hash = (index_sync_failures.body ->> 'datumHash'::text)) AND a.pending)))))) AS retryable,
    false AS parked,
    index_sync_failures.attempts,
    index_sync_failures.first_failed_at,
    index_sync_failures.last_failed_at,
    index_sync_failures.resolved_at,
    index_sync_failures.policy_id,
    index_sync_failures.policy_shard,
    index_sync_failures.venue_address,
    NULL::bigint AS parked_at,
        CASE
            WHEN ((index_sync_failures.chain = 'cardano'::text) AND (index_sync_failures.pipeline = 'market'::text) AND (index_sync_failures.entity_type = 'market_datum'::text) AND (EXISTS ( SELECT
               FROM console_observe.pipeline_accepted_datums a
              WHERE ((a.outref = index_sync_failures.entity_key) AND (a.datum_hash = (index_sync_failures.body ->> 'datumHash'::text)) AND a.pending)))) THEN 'datum_accepted_unavailable'::text
            WHEN (index_sync_failures.reason = ANY (ARRAY['unsupported_market_output'::text, 'datum_missing'::text, 'datum_unavailable'::text, 'provider_unavailable'::text, 'history_unavailable'::text])) THEN index_sync_failures.reason
            ELSE 'indexing_failure'::text
        END AS reason
   FROM operations.index_sync_failures
  WHERE (index_sync_failures.resolved_at IS NULL)
UNION ALL
 SELECT ('queue:'::text || (queue_identities.job_id)::text) AS key,
    'queue'::text AS source,
        CASE
            WHEN ((queue_identities.queue ~~ 'chain-indexer%'::text) OR (queue_identities.queue ~~ 'market-indexer%'::text)) THEN 'cardano'::text
            ELSE NULL::text
        END AS chain,
        CASE
            WHEN (queue_identities.queue ~~ 'chain-indexer%'::text) THEN 'chain'::text
            WHEN (queue_identities.queue ~~ 'market-indexer%'::text) THEN 'market'::text
            ELSE 'queue'::text
        END AS pipeline,
    queue_identities.queue,
        CASE
            WHEN (queue_identities.unit IS NOT NULL) THEN 'asset'::text
            WHEN (queue_identities.policy_id IS NOT NULL) THEN 'policy'::text
            WHEN (queue_identities.venue_address IS NOT NULL) THEN 'venue'::text
            ELSE 'job'::text
        END AS entity_type,
    COALESCE(queue_identities.unit, queue_identities.policy_id, queue_identities.venue_address, (queue_identities.job_id)::text) AS entity_key,
    ((NOT queue_identities.dormant) AND (queue_identities.parked_at IS NULL) AND (queue_identities.recovery_attempt < 3)) AS retryable,
    ((NOT queue_identities.dormant) AND ((queue_identities.parked_at IS NOT NULL) OR (queue_identities.recovery_attempt >= 3))) AS parked,
    queue_identities.attempts,
    (floor((EXTRACT(epoch FROM queue_identities.failed_at) * (1000)::numeric)))::bigint AS first_failed_at,
    (floor((EXTRACT(epoch FROM queue_identities.failed_at) * (1000)::numeric)))::bigint AS last_failed_at,
    NULL::bigint AS resolved_at,
    queue_identities.policy_id,
    NULL::smallint AS policy_shard,
    queue_identities.venue_address,
    (floor((EXTRACT(epoch FROM queue_identities.parked_at) * (1000)::numeric)))::bigint AS parked_at,
        CASE
            WHEN queue_identities.dormant THEN 'datum_accepted_unavailable'::text
            WHEN ((queue_identities.parked_at IS NOT NULL) OR (queue_identities.recovery_attempt >= 3)) THEN 'queue_parked'::text
            ELSE 'queue_retryable'::text
        END AS reason
   FROM queue_identities;

CREATE VIEW console_observe.failure_summary AS
 SELECT pipeline,
    count(*) AS unresolved,
    count(*) FILTER (WHERE retryable) AS retryable,
    count(*) FILTER (WHERE parked) AS parked,
    count(*) FILTER (WHERE ((NOT retryable) AND (NOT parked) AND (reason <> 'datum_accepted_unavailable'::text))) AS permanent,
    count(*) FILTER (WHERE (source = 'sync'::text)) AS "syncFailures",
    count(*) FILTER (WHERE (source = 'queue'::text)) AS "queueFailures",
    count(*) FILTER (WHERE (reason = 'datum_accepted_unavailable'::text)) AS dormant
   FROM console_observe.failures
  GROUP BY pipeline;

CREATE TABLE console_observe.history (
    section text NOT NULL,
    sampled_at timestamp with time zone NOT NULL,
    data jsonb NOT NULL,
    CONSTRAINT history_data_check CHECK ((octet_length((data)::text) <= 16384)),
    CONSTRAINT history_sampled_at_check CHECK ((sampled_at = date_trunc('minute'::text, sampled_at))),
    CONSTRAINT history_section_check CHECK ((section = ANY (ARRAY['pipeline'::text, 'kubernetes'::text, 'database'::text, 'databaseActivity'::text, 'exporter'::text, 'backups'::text])))
);

CREATE TABLE operations.chain_history_cursor (
    chain text NOT NULL,
    height bigint NOT NULL,
    slot bigint NOT NULL,
    block_hash text NOT NULL,
    watch_hash text NOT NULL,
    covered_slot bigint NOT NULL,
    started_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at bigint NOT NULL
);

CREATE VIEW console_observe.history_cursors AS
 SELECT chain,
    height,
    slot,
    covered_slot,
    started_at,
    updated_at
   FROM operations.chain_history_cursor;

CREATE VIEW console_observe.pipeline_dormant_hashes AS
 SELECT DISTINCT datum_hash
   FROM console_observe.pipeline_accepted_datums a
  WHERE (pending AND (NOT (EXISTS ( SELECT
           FROM (operations.indexer_jobs j
             LEFT JOIN operations.queue_failures f ON ((f.job_id = j.id)))
          WHERE ((j.queue = ANY (ARRAY['chain-indexer-discover'::text, 'chain-indexer-policy'::text, 'chain-indexer-asset'::text, 'market-indexer'::text, 'market-indexer-item'::text])) AND (COALESCE(j.waiting_datum_hash,
                CASE
                    WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                    ELSE NULL::text
                END) = a.datum_hash) AND ((j.finished_at IS NULL) OR ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL))) AND (NOT (EXISTS ( SELECT
                   FROM console_observe.pipeline_accepted_datums a_1
                  WHERE ((a_1.outref = COALESCE(j.waiting_datum_outref,
                        CASE
                            WHEN ((j.queue = 'market-indexer-item'::text) AND (j.idempotency_key ~~ 'market-datum:%'::text)) THEN SUBSTRING(j.idempotency_key FROM 14)
                            ELSE NULL::text
                        END)) AND (a_1.datum_hash = COALESCE(j.waiting_datum_hash,
                        CASE
                            WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                            ELSE NULL::text
                        END)) AND a_1.pending)))))))) AND (NOT (EXISTS ( SELECT
           FROM operations.index_sync_failures s
          WHERE ((s.chain = 'cardano'::text) AND (s.pipeline = 'market'::text) AND (s.entity_type = 'market_datum'::text) AND (s.resolved_at IS NULL) AND s.retryable AND ((s.body ->> 'datumHash'::text) = a.datum_hash) AND (NOT (EXISTS ( SELECT
                   FROM console_observe.pipeline_accepted_datums exact
                  WHERE ((exact.outref = s.entity_key) AND (exact.datum_hash = a.datum_hash) AND exact.pending)))))))));

CREATE VIEW console_observe.pipeline_jobs AS
 WITH safe AS (
         SELECT (j.id)::text AS key,
            j.queue,
            j.waiting_datum_hash,
                CASE
                    WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                    ELSE 'other'::text
                END AS work_kind,
                CASE
                    WHEN ((j.payload ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text) THEN (j.payload ->> 'policy'::text)
                    ELSE NULL::text
                END AS policy_id,
                CASE
                    WHEN ((j.payload ->> 'unit'::text) ~ '^[0-9a-f]{56,120}$'::text) THEN (j.payload ->> 'unit'::text)
                    ELSE NULL::text
                END AS unit,
                CASE
                    WHEN ((j.payload ->> 'address'::text) ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text) THEN (j.payload ->> 'address'::text)
                    ELSE NULL::text
                END AS address,
                CASE
                    WHEN ((length((j.payload ->> 'window'::text)) >= 1) AND (length((j.payload ->> 'window'::text)) <= 512)) THEN (j.payload ->> 'window'::text)
                    ELSE NULL::text
                END AS window_id,
                CASE
                    WHEN ((j.payload ->> 'stream'::text) = ANY (ARRAY['created'::text, 'spent'::text])) THEN (j.payload ->> 'stream'::text)
                    ELSE NULL::text
                END AS stream,
                CASE
                    WHEN ((j.payload ->> 'epoch'::text) ~ '^[0-9]{1,18}$'::text) THEN ((j.payload ->> 'epoch'::text))::bigint
                    ELSE NULL::bigint
                END AS epoch,
            COALESCE(j.waiting_datum_hash,
                CASE
                    WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                    ELSE NULL::text
                END) AS datum_hash,
            j.attempts,
            j.max_attempts,
            j.recovery_attempt,
            j.run_at,
            j.locked_until,
            j.created_at,
            j.finished_at,
            f.failed_at,
            f.parked_at,
                CASE
                    WHEN (((j.finished_at IS NULL) OR ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL))) AND (EXISTS ( SELECT
                       FROM console_observe.pipeline_accepted_datums a
                      WHERE ((a.outref = COALESCE(j.waiting_datum_outref,
                            CASE
                                WHEN ((j.queue = 'market-indexer-item'::text) AND (j.idempotency_key ~~ 'market-datum:%'::text)) THEN SUBSTRING(j.idempotency_key FROM 14)
                                ELSE NULL::text
                            END)) AND (a.datum_hash = COALESCE(j.waiting_datum_hash,
                            CASE
                                WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                                ELSE NULL::text
                            END)) AND a.pending)))) THEN 'dormant'::text
                    WHEN ((j.finished_at IS NULL) AND (j.locked_until > now())) THEN 'leased'::text
                    WHEN ((j.finished_at IS NULL) AND (j.attempts >= j.max_attempts)) THEN 'exhausted'::text
                    WHEN ((j.finished_at IS NULL) AND (j.run_at > now())) THEN 'delayed'::text
                    WHEN (j.finished_at IS NULL) THEN 'ready'::text
                    WHEN ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL) AND ((f.parked_at IS NOT NULL) OR (j.recovery_attempt >= 3))) THEN 'parked'::text
                    WHEN ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL)) THEN 'retryable'::text
                    WHEN (f.job_id IS NOT NULL) THEN 'resolved'::text
                    ELSE 'complete'::text
                END AS state
           FROM (operations.indexer_jobs j
             LEFT JOIN operations.queue_failures f ON ((f.job_id = j.id)))
          WHERE (j.queue = ANY (ARRAY['chain-indexer-discover'::text, 'chain-indexer-policy'::text, 'chain-indexer-asset'::text, 'market-indexer'::text, 'market-indexer-item'::text]))
        )
 SELECT key,
    queue,
    waiting_datum_hash,
    work_kind,
    policy_id,
    unit,
    address,
    window_id,
    stream,
    epoch,
    datum_hash,
    attempts,
    max_attempts,
    recovery_attempt,
    run_at,
    locked_until,
    created_at,
    finished_at,
    failed_at,
    parked_at,
    state,
        CASE
            WHEN (work_kind = 'chain-discover'::text) THEN 'history'::text
            WHEN (work_kind = 'chain-metadata-repair'::text) THEN 'repair'::text
            WHEN (queue ~~ 'market-%'::text) THEN 'market'::text
            ELSE 'catalog'::text
        END AS stage
   FROM safe;

CREATE TABLE operations.datum_lookup_state (
    hash text NOT NULL,
    misses integer DEFAULT 0 NOT NULL,
    next_remote_at timestamp with time zone DEFAULT '-infinity'::timestamp with time zone NOT NULL,
    lease_until timestamp with time zone,
    lease_token bigint DEFAULT 0 NOT NULL,
    failure_kind text,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT datum_lookup_state_failure_kind_check CHECK ((failure_kind = ANY (ARRAY['missing'::text, 'outage'::text]))),
    CONSTRAINT datum_lookup_state_hash_check CHECK ((hash ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT datum_lookup_state_misses_check CHECK ((misses >= 0))
);

CREATE VIEW console_observe.pipeline_datums AS
 SELECT d.hash AS key,
        CASE
            WHEN (EXISTS ( SELECT
               FROM console_observe.pipeline_dormant_hashes a
              WHERE (a.datum_hash = d.hash))) THEN 'dormant'::text
            WHEN (d.lease_until > now()) THEN 'leased'::text
            WHEN (d.failure_kind = 'outage'::text) THEN 'outage'::text
            WHEN (d.next_remote_at > now()) THEN 'delayed'::text
            ELSE 'ready'::text
        END AS state,
    d.misses,
        CASE
            WHEN isfinite(d.next_remote_at) THEN d.next_remote_at
            ELSE NULL::timestamp with time zone
        END AS next_remote_at,
    d.lease_until,
    d.failure_kind,
    d.updated_at,
    true AS gate_present
   FROM operations.datum_lookup_state d
UNION ALL
 SELECT DISTINCT j.datum_hash AS key,
        CASE
            WHEN (EXISTS ( SELECT
               FROM console_observe.pipeline_dormant_hashes a
              WHERE (a.datum_hash = j.datum_hash))) THEN 'dormant'::text
            ELSE 'unknown'::text
        END AS state,
    NULL::integer AS misses,
    NULL::timestamp with time zone AS next_remote_at,
    NULL::timestamp with time zone AS lease_until,
    NULL::text AS failure_kind,
    NULL::timestamp with time zone AS updated_at,
    false AS gate_present
   FROM console_observe.pipeline_jobs j
  WHERE ((j.waiting_datum_hash IS NOT NULL) AND (j.finished_at IS NULL) AND (NOT (EXISTS ( SELECT
           FROM operations.datum_lookup_state d
          WHERE (d.hash = j.datum_hash)))))
UNION ALL
 SELECT DISTINCT a.datum_hash AS key,
    'dormant'::text AS state,
    NULL::integer AS misses,
    NULL::timestamp with time zone AS next_remote_at,
    NULL::timestamp with time zone AS lease_until,
    NULL::text AS failure_kind,
    NULL::timestamp with time zone AS updated_at,
    false AS gate_present
   FROM console_observe.pipeline_dormant_hashes a
  WHERE ((NOT (EXISTS ( SELECT
           FROM operations.datum_lookup_state d
          WHERE (d.hash = a.datum_hash)))) AND (NOT (EXISTS ( SELECT
           FROM console_observe.pipeline_jobs j
          WHERE ((j.waiting_datum_hash = a.datum_hash) AND (j.finished_at IS NULL))))));

CREATE VIEW console_observe.pipeline_policies AS
 SELECT policy_id AS key,
        CASE
            WHEN (policy_id ~ '^[0-9a-f]{56}$'::text) THEN (((('x'::text || "left"(policy_id, 2)))::bit(8))::integer % 4)
            ELSE NULL::integer
        END AS shard,
        CASE
            WHEN catalog_gap_parked THEN 'parked'::text
            WHEN assets_complete THEN 'complete'::text
            ELSE 'incomplete'::text
        END AS state,
    catalog_cursor_slot,
    catalog_epoch,
    catalog_retryable_errors,
    assets_complete,
    catalog_gap_parked,
        CASE
            WHEN ((length((catalog_window ->> 'id'::text)) >= 1) AND (length((catalog_window ->> 'id'::text)) <= 512)) THEN (catalog_window ->> 'id'::text)
            ELSE NULL::text
        END AS window_id
   FROM catalogue.collections c
  WHERE ((chain = 'cardano'::text) AND (policy_id ~ '^[0-9a-f]{56}$'::text));

CREATE TABLE operations.market_resync_windows (
    chain text NOT NULL,
    address text NOT NULL,
    policy_id text NOT NULL,
    body jsonb NOT NULL
);

CREATE VIEW console_observe.pipeline_resync AS
 SELECT policy_id AS key,
    address AS aux,
        CASE
            WHEN ((body ->> 'epoch'::text) ~ '^[0-9]{1,18}$'::text) THEN ((body ->> 'epoch'::text))::bigint
            ELSE NULL::bigint
        END AS epoch,
        CASE
            WHEN ((body ->> 'targetSlot'::text) ~ '^[0-9]{1,18}$'::text) THEN ((body ->> 'targetSlot'::text))::bigint
            ELSE NULL::bigint
        END AS target_slot,
        CASE
            WHEN ((body ->> 'createdSlot'::text) ~ '^[0-9]{1,18}$'::text) THEN ((body ->> 'createdSlot'::text))::bigint
            ELSE NULL::bigint
        END AS created_slot,
        CASE
            WHEN ((body ->> 'spentSlot'::text) ~ '^[0-9]{1,18}$'::text) THEN ((body ->> 'spentSlot'::text))::bigint
            ELSE NULL::bigint
        END AS spent_slot,
        CASE
            WHEN ((length((body ->> 'createdWindow'::text)) >= 1) AND (length((body ->> 'createdWindow'::text)) <= 512)) THEN (body ->> 'createdWindow'::text)
            ELSE NULL::text
        END AS created_window,
        CASE
            WHEN ((length((body ->> 'spentWindow'::text)) >= 1) AND (length((body ->> 'spentWindow'::text)) <= 512)) THEN (body ->> 'spentWindow'::text)
            ELSE NULL::text
        END AS spent_window
   FROM operations.market_resync_windows
  WHERE ((chain = 'cardano'::text) AND (policy_id ~ '^[0-9a-f]{56}$'::text) AND (address ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text));

CREATE TABLE operations.discover_addresses (
    chain text NOT NULL,
    address text NOT NULL,
    body jsonb NOT NULL
);

CREATE VIEW console_observe.pipeline_venues AS
 SELECT address AS key,
        CASE
            WHEN ((body ->> 'createdSlot'::text) ~ '^[0-9]{1,18}$'::text) THEN ((body ->> 'createdSlot'::text))::bigint
            ELSE NULL::bigint
        END AS created_slot,
        CASE
            WHEN ((body ->> 'spentSlot'::text) ~ '^[0-9]{1,18}$'::text) THEN ((body ->> 'spentSlot'::text))::bigint
            ELSE NULL::bigint
        END AS spent_slot,
        CASE
            WHEN ((body ->> 'targetSlot'::text) ~ '^[0-9]{1,18}$'::text) THEN ((body ->> 'targetSlot'::text))::bigint
            ELSE NULL::bigint
        END AS target_slot,
        CASE
            WHEN ((body ->> 'leaseUntil'::text) ~ '^[0-9]{1,18}$'::text) THEN ((body ->> 'leaseUntil'::text))::bigint
            ELSE NULL::bigint
        END AS lease_until,
        CASE
            WHEN ((length((body ->> 'createdWindow'::text)) >= 1) AND (length((body ->> 'createdWindow'::text)) <= 512)) THEN (body ->> 'createdWindow'::text)
            ELSE NULL::text
        END AS created_window,
        CASE
            WHEN ((length((body ->> 'spentWindow'::text)) >= 1) AND (length((body ->> 'spentWindow'::text)) <= 512)) THEN (body ->> 'spentWindow'::text)
            ELSE NULL::text
        END AS spent_window
   FROM operations.discover_addresses
  WHERE ((chain = 'cardano'::text) AND (address ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text));

CREATE VIEW console_observe.pipeline_streams AS
 SELECT v.key,
    s.stream AS aux,
    NULL::text AS policy_id,
    s.stream,
        CASE
            WHEN (s.stream = 'created'::text) THEN v.created_slot
            ELSE v.spent_slot
        END AS slot,
    v.target_slot,
        CASE
            WHEN (s.stream = 'created'::text) THEN v.created_window
            ELSE v.spent_window
        END AS window_id,
    'venue'::text AS parent_kind,
    v.key AS parent_key,
    ''::text AS parent_aux
   FROM (console_observe.pipeline_venues v
     CROSS JOIN ( VALUES ('created'::text), ('spent'::text)) s(stream))
UNION ALL
 SELECT r.aux AS key,
    ((s.stream || ':'::text) || r.key) AS aux,
    r.key AS policy_id,
    s.stream,
        CASE
            WHEN (s.stream = 'created'::text) THEN r.created_slot
            ELSE r.spent_slot
        END AS slot,
    r.target_slot,
        CASE
            WHEN (s.stream = 'created'::text) THEN r.created_window
            ELSE r.spent_window
        END AS window_id,
    'resync'::text AS parent_kind,
    r.key AS parent_key,
    r.aux AS parent_aux
   FROM (console_observe.pipeline_resync r
     CROSS JOIN ( VALUES ('created'::text), ('spent'::text)) s(stream));

CREATE TABLE operations.chain_metadata_repair (
    chain text NOT NULL,
    target_height bigint NOT NULL,
    target_slot bigint NOT NULL,
    target_hash text NOT NULL,
    watch_hash text NOT NULL,
    height bigint DEFAULT '-1'::integer NOT NULL,
    slot bigint DEFAULT 0 NOT NULL,
    block_hash text DEFAULT ''::text NOT NULL,
    state text DEFAULT 'scanning'::text NOT NULL,
    projected_unit text DEFAULT ''::text NOT NULL,
    started_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    completed_at timestamp with time zone,
    CONSTRAINT chain_metadata_repair_chain_check CHECK ((chain = 'cardano'::text)),
    CONSTRAINT chain_metadata_repair_state_check CHECK ((state = ANY (ARRAY['scanning'::text, 'projecting'::text, 'complete'::text])))
);

CREATE TABLE operations.work_windows (
    id text NOT NULL,
    pipeline text NOT NULL,
    entity_key text NOT NULL,
    epoch bigint DEFAULT 0 NOT NULL,
    start_slot bigint NOT NULL,
    end_slot bigint NOT NULL,
    pending integer NOT NULL,
    body jsonb NOT NULL,
    completed_at timestamp with time zone,
    detail_pruned_at timestamp with time zone,
    CONSTRAINT work_windows_pending_check CHECK ((pending >= 0)),
    CONSTRAINT work_windows_pipeline_check CHECK ((pipeline = ANY (ARRAY['chain'::text, 'market'::text])))
);

CREATE VIEW console_observe.pipeline_job_links AS
 SELECT j.key,
    j.queue,
    j.waiting_datum_hash,
    j.work_kind,
    j.policy_id,
    j.unit,
    j.address,
    j.window_id,
    j.stream,
    j.epoch,
    j.datum_hash,
    j.attempts,
    j.max_attempts,
    j.recovery_attempt,
    j.run_at,
    j.locked_until,
    j.created_at,
    j.finished_at,
    j.failed_at,
    j.parked_at,
    j.state,
    j.stage,
        CASE
            WHEN (w.id IS NOT NULL) THEN 'window'::text
            WHEN (j.work_kind = 'chain-metadata-repair'::text) THEN
            CASE
                WHEN (EXISTS ( SELECT
                   FROM operations.chain_metadata_repair
                  WHERE (chain_metadata_repair.chain = 'cardano'::text))) THEN 'repair'::text
                ELSE 'stage'::text
            END
            WHEN (j.work_kind = 'chain-discover'::text) THEN
            CASE
                WHEN (EXISTS ( SELECT
                   FROM operations.chain_history_cursor
                  WHERE (chain_history_cursor.chain = 'cardano'::text))) THEN 'history'::text
                ELSE 'stage'::text
            END
            WHEN ((p.key IS NOT NULL) AND (j.stage = 'catalog'::text)) THEN 'policy'::text
            WHEN ((j.work_kind = 'market-window'::text) AND (s.key IS NOT NULL)) THEN 'stream'::text
            ELSE 'unlinked'::text
        END AS parent_kind,
        CASE
            WHEN (w.id IS NOT NULL) THEN j.window_id
            WHEN (j.work_kind = 'chain-metadata-repair'::text) THEN
            CASE
                WHEN (EXISTS ( SELECT
                   FROM operations.chain_metadata_repair
                  WHERE (chain_metadata_repair.chain = 'cardano'::text))) THEN 'cardano'::text
                ELSE 'repair'::text
            END
            WHEN (j.work_kind = 'chain-discover'::text) THEN
            CASE
                WHEN (EXISTS ( SELECT
                   FROM operations.chain_history_cursor
                  WHERE (chain_history_cursor.chain = 'cardano'::text))) THEN 'cardano'::text
                ELSE 'history'::text
            END
            WHEN ((p.key IS NOT NULL) AND (j.stage = 'catalog'::text)) THEN j.policy_id
            WHEN ((j.work_kind = 'market-window'::text) AND (s.key IS NOT NULL)) THEN j.address
            ELSE j.stage
        END AS parent_key,
        CASE
            WHEN ((w.id IS NOT NULL) OR (j.work_kind = ANY (ARRAY['chain-metadata-repair'::text, 'chain-discover'::text])) OR ((j.stage = 'catalog'::text) AND (p.key IS NOT NULL))) THEN ''::text
            WHEN ((j.work_kind = 'market-window'::text) AND (s.key IS NOT NULL)) THEN (j.stream || COALESCE((':'::text || j.policy_id), ''::text))
            ELSE ''::text
        END AS parent_aux
   FROM (((console_observe.pipeline_jobs j
     LEFT JOIN LATERAL ( SELECT work_windows.id
           FROM operations.work_windows
          WHERE (work_windows.id = j.window_id)
         OFFSET 0) w ON (true))
     LEFT JOIN console_observe.pipeline_policies p ON ((p.key = j.policy_id)))
     LEFT JOIN console_observe.pipeline_streams s ON (((s.key = j.address) AND (s.aux = (j.stream || COALESCE((':'::text || j.policy_id), ''::text))))));

CREATE VIEW console_observe.pipeline_windows AS
 WITH safe AS (
         SELECT w.id AS key,
            w.pipeline,
            w.entity_key,
            w.epoch,
            w.start_slot,
            w.end_slot,
            w.pending,
            w.completed_at,
            COALESCE(((w.body -> 'superseded'::text) = 'true'::jsonb), false) AS superseded,
                CASE
                    WHEN ((w.body ->> 'supersededAt'::text) ~ '^[0-9]{1,18}$'::text) THEN ((w.body ->> 'supersededAt'::text))::bigint
                    ELSE NULL::bigint
                END AS superseded_at,
                CASE
                    WHEN ((w.pipeline = 'chain'::text) AND (w.entity_key ~ '^[0-9a-f]{56}$'::text)) THEN w.entity_key
                    WHEN ((w.body ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text) THEN (w.body ->> 'policy'::text)
                    ELSE NULL::text
                END AS policy_id,
                CASE
                    WHEN ((w.pipeline = 'market'::text) AND (w.entity_key ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text)) THEN w.entity_key
                    ELSE NULL::text
                END AS address,
                CASE
                    WHEN ((w.body ->> 'stream'::text) = ANY (ARRAY['created'::text, 'spent'::text])) THEN (w.body ->> 'stream'::text)
                    ELSE NULL::text
                END AS stream
           FROM operations.work_windows w
          WHERE ((length(w.id) >= 1) AND (length(w.id) <= 512))
        )
 SELECT key,
    pipeline,
    entity_key,
    epoch,
    start_slot,
    end_slot,
    pending,
    completed_at,
    superseded,
    superseded_at,
    policy_id,
    address,
    stream,
        CASE
            WHEN ((pipeline = 'chain'::text) AND (EXISTS ( SELECT
               FROM console_observe.pipeline_policies p
              WHERE (p.key = safe.policy_id)))) THEN 'policy'::text
            WHEN ((pipeline = 'market'::text) AND (EXISTS ( SELECT
               FROM console_observe.pipeline_streams s
              WHERE ((s.key = safe.address) AND (s.aux = (safe.stream || COALESCE((':'::text || safe.policy_id), ''::text))))))) THEN 'stream'::text
            ELSE 'unlinked'::text
        END AS parent_kind,
        CASE
            WHEN ((pipeline = 'chain'::text) AND (EXISTS ( SELECT
               FROM console_observe.pipeline_policies p
              WHERE (p.key = safe.policy_id)))) THEN policy_id
            WHEN ((pipeline = 'market'::text) AND (EXISTS ( SELECT
               FROM console_observe.pipeline_streams s
              WHERE ((s.key = safe.address) AND (s.aux = (safe.stream || COALESCE((':'::text || safe.policy_id), ''::text))))))) THEN address
            ELSE
            CASE
                WHEN (pipeline = 'chain'::text) THEN 'catalog'::text
                ELSE 'market'::text
            END
        END AS parent_key,
        CASE
            WHEN ((pipeline = 'market'::text) AND (EXISTS ( SELECT
               FROM console_observe.pipeline_streams s
              WHERE ((s.key = safe.address) AND (s.aux = (safe.stream || COALESCE((':'::text || safe.policy_id), ''::text))))))) THEN (stream || COALESCE((':'::text || policy_id), ''::text))
            ELSE ''::text
        END AS parent_aux
   FROM safe;

CREATE TABLE operations.policy_shards (
    chain text NOT NULL,
    shard smallint NOT NULL,
    after_policy text,
    lease_until bigint DEFAULT 0 NOT NULL,
    idle_until bigint DEFAULT 0 NOT NULL,
    current_policy text,
    CONSTRAINT policy_shards_shard CHECK (((shard >= 0) AND (shard <= 3)))
);

CREATE VIEW console_observe.pipeline_base_nodes AS
 SELECT 'history'::text AS kind,
    h.chain AS key,
    ''::text AS aux,
    'Accepted ledger history'::text AS label,
    'observed'::text AS state,
    jsonb_build_object('acceptedSlot', h.slot, 'coveredSlot', h.covered_slot, 'height', h.height) AS metrics,
    jsonb_build_object('chain', h.chain, 'updatedAt', h.updated_at, 'startedAt', h.started_at) AS details,
    'stage'::text AS parent_kind,
    'history'::text AS parent_key,
    ''::text AS parent_aux,
    (EXISTS ( SELECT
           FROM console_observe.pipeline_job_links j
          WHERE ((j.work_kind = 'chain-discover'::text) AND (j.parent_kind = 'history'::text) AND (j.parent_key = h.chain)))) AS has_children
   FROM operations.chain_history_cursor h
  WHERE (h.chain = 'cardano'::text)
UNION ALL
 SELECT 'repair'::text AS kind,
    r.chain AS key,
    ''::text AS aux,
    'Independent metadata repair'::text AS label,
    r.state,
    jsonb_build_object('slot', r.slot, 'targetSlot', r.target_slot, 'height', r.height, 'targetHeight', r.target_height) AS metrics,
    jsonb_build_object('chain', r.chain, 'updatedAt', r.updated_at, 'startedAt', r.started_at, 'completedAt', r.completed_at) AS details,
    'stage'::text AS parent_kind,
    'repair'::text AS parent_key,
    ''::text AS parent_aux,
    (EXISTS ( SELECT
           FROM console_observe.pipeline_job_links j
          WHERE ((j.work_kind = 'chain-metadata-repair'::text) AND (j.parent_kind = 'repair'::text) AND (j.parent_key = r.chain)))) AS has_children
   FROM operations.chain_metadata_repair r
  WHERE (r.chain = 'cardano'::text)
UNION ALL
 SELECT 'shard'::text AS kind,
    (s.shard)::text AS key,
    ''::text AS aux,
    ('Catalog shard '::text || (s.shard)::text) AS label,
        CASE
            WHEN ((s.current_policy IS NOT NULL) AND ((s.lease_until)::numeric > (EXTRACT(epoch FROM now()) * (1000)::numeric))) THEN 'leased'::text
            WHEN ((s.idle_until)::numeric > (EXTRACT(epoch FROM now()) * (1000)::numeric)) THEN 'delayed'::text
            WHEN (s.current_policy IS NOT NULL) THEN 'ready'::text
            ELSE 'idle'::text
        END AS state,
    jsonb_build_object('shard', s.shard, 'leaseUntil', s.lease_until, 'idleUntil', s.idle_until) AS metrics,
    jsonb_build_object('currentPolicy', s.current_policy, 'afterPolicy', s.after_policy, 'policyExists', (EXISTS ( SELECT
           FROM console_observe.pipeline_policies p
          WHERE (p.key = s.current_policy)))) AS details,
    'stage'::text AS parent_kind,
    'catalog'::text AS parent_key,
    ''::text AS parent_aux,
    (EXISTS ( SELECT
           FROM console_observe.pipeline_policies p
          WHERE (p.shard = s.shard))) AS has_children
   FROM operations.policy_shards s
  WHERE (s.chain = 'cardano'::text)
UNION ALL
 SELECT 'policy'::text AS kind,
    p.key,
    ''::text AS aux,
    p.key AS label,
    p.state,
    jsonb_build_object('cursorSlot', p.catalog_cursor_slot, 'epoch', p.catalog_epoch, 'retryableErrors', p.catalog_retryable_errors) AS metrics,
    jsonb_build_object('policyId', p.key, 'assetsComplete', p.assets_complete, 'gapParked', p.catalog_gap_parked, 'shard', p.shard, 'windowId', p.window_id, 'windowExists', (EXISTS ( SELECT
           FROM console_observe.pipeline_windows w
          WHERE (w.key = p.window_id)))) AS details,
        CASE
            WHEN (EXISTS ( SELECT
               FROM operations.policy_shards s
              WHERE ((s.chain = 'cardano'::text) AND (s.shard = p.shard)))) THEN 'shard'::text
            ELSE 'unlinked'::text
        END AS parent_kind,
        CASE
            WHEN (EXISTS ( SELECT
               FROM operations.policy_shards s
              WHERE ((s.chain = 'cardano'::text) AND (s.shard = p.shard)))) THEN (p.shard)::text
            ELSE 'catalog'::text
        END AS parent_key,
    ''::text AS parent_aux,
    ((EXISTS ( SELECT
           FROM console_observe.pipeline_windows w
          WHERE ((w.policy_id = p.key) AND (w.pipeline = 'chain'::text) AND (w.parent_kind = 'policy'::text) AND (w.parent_key = p.key)))) OR (EXISTS ( SELECT
           FROM console_observe.pipeline_jobs j
          WHERE ((j.policy_id = p.key) AND (j.stage = 'catalog'::text) AND (j.work_kind <> ALL (ARRAY['chain-metadata-repair'::text, 'chain-discover'::text])) AND (NOT (EXISTS ( SELECT
                   FROM operations.work_windows jw
                  WHERE (jw.id = j.window_id)))))))) AS has_children
   FROM console_observe.pipeline_policies p
  WHERE true
UNION ALL
 SELECT 'venue'::text AS kind,
    v.key,
    ''::text AS aux,
    v.key AS label,
        CASE
            WHEN ((v.lease_until)::numeric > (EXTRACT(epoch FROM now()) * (1000)::numeric)) THEN 'leased'::text
            ELSE 'idle'::text
        END AS state,
    jsonb_build_object('createdSlot', v.created_slot, 'spentSlot', v.spent_slot, 'targetSlot', v.target_slot, 'leaseUntil', v.lease_until) AS metrics,
    jsonb_build_object('address', v.key) AS details,
    'stage'::text AS parent_kind,
    'market'::text AS parent_key,
    ''::text AS parent_aux,
    true AS has_children
   FROM console_observe.pipeline_venues v
  WHERE true
UNION ALL
 SELECT 'resync'::text AS kind,
    r.key,
    r.aux,
    ('Policy resync '::text || r.key) AS label,
        CASE
            WHEN ((r.target_slot IS NULL) OR (r.created_slot IS NULL) OR (r.spent_slot IS NULL)) THEN 'unknown'::text
            WHEN ((r.created_slot >= r.target_slot) AND (r.spent_slot >= r.target_slot)) THEN 'complete'::text
            ELSE 'incomplete'::text
        END AS state,
    jsonb_build_object('epoch', r.epoch, 'targetSlot', r.target_slot, 'createdSlot', r.created_slot, 'spentSlot', r.spent_slot) AS metrics,
    jsonb_build_object('policyId', r.key, 'address', r.aux, 'policyExists', (EXISTS ( SELECT
           FROM console_observe.pipeline_policies p
          WHERE (p.key = r.key))), 'venueExists', (EXISTS ( SELECT
           FROM console_observe.pipeline_venues v
          WHERE (v.key = r.aux)))) AS details,
    'stage'::text AS parent_kind,
    'resync'::text AS parent_key,
    ''::text AS parent_aux,
    true AS has_children
   FROM console_observe.pipeline_resync r
  WHERE true
UNION ALL
 SELECT 'stream'::text AS kind,
    s.key,
    s.aux,
    (s.stream || ' outputs'::text) AS label,
        CASE
            WHEN (s.window_id IS NOT NULL) THEN 'active'::text
            WHEN ((s.target_slot IS NOT NULL) AND (s.slot >= s.target_slot)) THEN 'complete'::text
            ELSE 'idle'::text
        END AS state,
    jsonb_build_object('slot', s.slot, 'targetSlot', s.target_slot) AS metrics,
    jsonb_build_object('address', s.key, 'stream', s.stream, 'policyId', s.policy_id, 'windowId', s.window_id, 'windowExists', (EXISTS ( SELECT
           FROM console_observe.pipeline_windows w
          WHERE (w.key = s.window_id)))) AS details,
    s.parent_kind,
    s.parent_key,
    s.parent_aux,
    ((EXISTS ( SELECT
           FROM console_observe.pipeline_windows w
          WHERE ((w.address = s.key) AND (w.parent_kind = 'stream'::text) AND (w.parent_key = s.key) AND (w.parent_aux = s.aux)))) OR (EXISTS ( SELECT
           FROM console_observe.pipeline_job_links j
          WHERE ((j.address = s.key) AND (j.work_kind = 'market-window'::text) AND ((j.stream || COALESCE((':'::text || j.policy_id), ''::text)) = s.aux) AND (j.parent_kind = 'stream'::text) AND (j.parent_key = s.key) AND (j.parent_aux = s.aux))))) AS has_children
   FROM console_observe.pipeline_streams s
  WHERE true
UNION ALL
 SELECT 'window'::text AS kind,
    w.key,
    ''::text AS aux,
    w.key AS label,
        CASE
            WHEN w.superseded THEN 'superseded'::text
            WHEN (w.completed_at IS NOT NULL) THEN 'complete'::text
            ELSE 'active'::text
        END AS state,
    jsonb_build_object('epoch', w.epoch, 'startSlot', w.start_slot, 'endSlot', w.end_slot, 'pending', w.pending) AS metrics,
    jsonb_build_object('pipeline', w.pipeline, 'entityKey', w.entity_key, 'policyId', w.policy_id, 'address', w.address, 'stream', w.stream, 'completedAt', w.completed_at, 'superseded', w.superseded, 'supersededAt', w.superseded_at, 'currentGeneration',
        CASE
            WHEN (w.pipeline = 'chain'::text) THEN ( SELECT (COALESCE(c.catalog_epoch, 0) = w.epoch)
               FROM catalogue.collections c
              WHERE ((c.chain = 'cardano'::text) AND (c.policy_id = w.policy_id)))
            WHEN (w.policy_id IS NOT NULL) THEN ( SELECT (r.epoch = w.epoch)
               FROM console_observe.pipeline_resync r
              WHERE ((r.key = w.policy_id) AND (r.aux = w.address)))
            ELSE NULL::boolean
        END, 'policyExists', (EXISTS ( SELECT
           FROM console_observe.pipeline_policies p
          WHERE (p.key = w.policy_id))), 'venueExists', (EXISTS ( SELECT
           FROM console_observe.pipeline_venues v
          WHERE (v.key = w.address)))) AS details,
    w.parent_kind,
    w.parent_key,
    w.parent_aux,
    (EXISTS ( SELECT
           FROM console_observe.pipeline_jobs j
          WHERE (j.window_id = w.key))) AS has_children
   FROM console_observe.pipeline_windows w
  WHERE true
UNION ALL
 SELECT 'job'::text AS kind,
    j.key,
    ''::text AS aux,
    ((j.work_kind || ' / '::text) || j.key) AS label,
    j.state,
    jsonb_build_object('attempts', j.attempts, 'maxAttempts', j.max_attempts, 'recoveryAttempt', j.recovery_attempt, 'epoch', j.epoch) AS metrics,
    jsonb_build_object('queue', j.queue, 'workKind', j.work_kind, 'policyId', j.policy_id, 'unit', j.unit, 'address', j.address, 'stream', j.stream, 'windowId', j.window_id, 'datumHash', j.datum_hash, 'acceptedUnavailable', (j.state = 'dormant'::text), 'waitingDatum', ((j.waiting_datum_hash IS NOT NULL) AND (j.state = ANY (ARRAY['ready'::text, 'leased'::text, 'delayed'::text]))), 'datumExists', ((EXISTS ( SELECT
           FROM operations.datum_lookup_state d
          WHERE (d.hash = j.datum_hash))) OR (EXISTS ( SELECT
           FROM operations.indexer_jobs waiting
          WHERE ((waiting.queue = ANY (ARRAY['chain-indexer-discover'::text, 'chain-indexer-policy'::text, 'chain-indexer-asset'::text, 'market-indexer'::text, 'market-indexer-item'::text])) AND (waiting.finished_at IS NULL) AND (waiting.waiting_datum_hash IS NOT NULL) AND (waiting.waiting_datum_hash = j.datum_hash))))), 'runAt', j.run_at, 'leaseUntil', j.locked_until, 'createdAt', j.created_at, 'finishedAt', j.finished_at, 'failedAt', j.failed_at, 'parkedAt', j.parked_at, 'windowSuperseded', ( SELECT w.superseded
           FROM console_observe.pipeline_windows w
          WHERE (w.key = j.window_id)), 'linkage',
        CASE
            WHEN (j.parent_kind = 'window'::text) THEN 'window'::text
            WHEN (j.window_id IS NOT NULL) THEN 'missingWindow'::text
            WHEN (j.work_kind = ANY (ARRAY['sync-asset'::text, 'scan-output'::text, 'spend-tx'::text])) THEN 'legacyUnlinked'::text
            ELSE 'direct'::text
        END, 'policyExists', (EXISTS ( SELECT
           FROM console_observe.pipeline_policies p
          WHERE (p.key = j.policy_id))), 'venueExists', (EXISTS ( SELECT
           FROM console_observe.pipeline_venues v
          WHERE (v.key = j.address))), 'windowExists', (EXISTS ( SELECT
           FROM console_observe.pipeline_windows w
          WHERE (w.key = j.window_id)))) AS details,
    j.parent_kind,
    j.parent_key,
    j.parent_aux,
    false AS has_children
   FROM console_observe.pipeline_job_links j
  WHERE true
UNION ALL
 SELECT 'datum'::text AS kind,
    d.key,
    ''::text AS aux,
    d.key AS label,
    d.state,
    jsonb_build_object('misses', d.misses, 'acceptedUnavailable', ( SELECT count(*) AS count
           FROM console_observe.pipeline_accepted_datums a
          WHERE ((a.datum_hash = d.key) AND a.pending))) AS metrics,
    jsonb_build_object('datumHash', d.key, 'acceptedUnavailable', (d.state = 'dormant'::text), 'gatePresent', d.gate_present, 'nextRemoteAt', d.next_remote_at, 'leaseUntil', d.lease_until, 'failureKind', d.failure_kind, 'updatedAt', d.updated_at) AS details,
    'stage'::text AS parent_kind,
    'datum'::text AS parent_key,
    ''::text AS parent_aux,
    (EXISTS ( SELECT
           FROM console_observe.pipeline_jobs j
          WHERE (j.datum_hash = d.key))) AS has_children
   FROM console_observe.pipeline_datums d
  WHERE true;

CREATE VIEW console_observe.pipeline_candidates AS
 SELECT 'job'::text AS kind,
    pipeline_job_links.key,
    pipeline_job_links.policy_id,
    pipeline_job_links.window_id,
    pipeline_job_links.address,
    NULL::text AS pipeline,
    pipeline_job_links.datum_hash,
    ''::text AS aux,
    pipeline_job_links.state,
    pipeline_job_links.parent_kind,
    pipeline_job_links.parent_key,
    pipeline_job_links.parent_aux
   FROM console_observe.pipeline_job_links
UNION ALL
 SELECT 'window'::text AS kind,
    pipeline_windows.key,
    pipeline_windows.policy_id,
    NULL::text AS window_id,
    pipeline_windows.address,
    pipeline_windows.pipeline,
    NULL::text AS datum_hash,
    ''::text AS aux,
        CASE
            WHEN pipeline_windows.superseded THEN 'superseded'::text
            WHEN (pipeline_windows.completed_at IS NOT NULL) THEN 'complete'::text
            ELSE 'active'::text
        END AS state,
    pipeline_windows.parent_kind,
    pipeline_windows.parent_key,
    pipeline_windows.parent_aux
   FROM console_observe.pipeline_windows;

CREATE VIEW console_observe.pipeline_history_candidates AS
 SELECT 'job'::text AS kind,
    j.key,
    ''::text AS aux,
    j.state,
        CASE
            WHEN ((raw.payload ->> 'kind'::text) = 'chain-discover'::text) THEN
            CASE
                WHEN (EXISTS ( SELECT
                   FROM operations.chain_history_cursor
                  WHERE (chain_history_cursor.chain = 'cardano'::text))) THEN 'history'::text
                ELSE 'stage'::text
            END
            ELSE
            CASE
                WHEN (EXISTS ( SELECT
                   FROM operations.chain_metadata_repair
                  WHERE (chain_metadata_repair.chain = 'cardano'::text))) THEN 'repair'::text
                ELSE 'stage'::text
            END
        END AS parent_kind,
        CASE
            WHEN ((raw.payload ->> 'kind'::text) = 'chain-discover'::text) THEN
            CASE
                WHEN (EXISTS ( SELECT
                   FROM operations.chain_history_cursor
                  WHERE (chain_history_cursor.chain = 'cardano'::text))) THEN 'cardano'::text
                ELSE 'history'::text
            END
            ELSE
            CASE
                WHEN (EXISTS ( SELECT
                   FROM operations.chain_metadata_repair
                  WHERE (chain_metadata_repair.chain = 'cardano'::text))) THEN 'cardano'::text
                ELSE 'repair'::text
            END
        END AS parent_key,
    ''::text AS parent_aux,
    (raw.payload ->> 'kind'::text) AS work_kind
   FROM (operations.indexer_jobs raw
     JOIN console_observe.pipeline_jobs j ON ((j.key = (raw.id)::text)))
  WHERE (((raw.payload ->> 'kind'::text) = ANY (ARRAY['chain-discover'::text, 'chain-metadata-repair'::text])) AND (NOT (EXISTS ( SELECT
           FROM operations.work_windows w
          WHERE (w.id = j.window_id)))));

CREATE VIEW console_observe.pipeline_nodes AS
 SELECT pipeline_base_nodes.kind,
    pipeline_base_nodes.key,
    pipeline_base_nodes.aux,
    pipeline_base_nodes.label,
    pipeline_base_nodes.state,
    pipeline_base_nodes.metrics,
    pipeline_base_nodes.details,
    pipeline_base_nodes.parent_kind,
    pipeline_base_nodes.parent_key,
    pipeline_base_nodes.parent_aux,
    pipeline_base_nodes.has_children
   FROM console_observe.pipeline_base_nodes
UNION ALL
 SELECT 'unlinked'::text AS kind,
    s.stage AS key,
    ''::text AS aux,
    'Unlinked / legacy work'::text AS label,
    'unlinked'::text AS state,
    '{}'::jsonb AS metrics,
    jsonb_build_object('reason', 'Persisted work has no existing hierarchical parent') AS details,
    'stage'::text AS parent_kind,
    s.stage AS parent_key,
    ''::text AS parent_aux,
    true AS has_children
   FROM ( VALUES ('catalog'::text), ('market'::text)) s(stage)
  WHERE ((EXISTS ( SELECT
           FROM console_observe.pipeline_job_links j
          WHERE ((j.stage = s.stage) AND (j.parent_kind = 'unlinked'::text) AND (j.parent_key = s.stage)))) OR (EXISTS ( SELECT
           FROM console_observe.pipeline_windows w
          WHERE ((w.parent_kind = 'unlinked'::text) AND (w.parent_key = s.stage)))) OR ((s.stage = 'catalog'::text) AND (EXISTS ( SELECT
           FROM console_observe.pipeline_policies p
          WHERE (NOT (EXISTS ( SELECT
                   FROM operations.policy_shards sh
                  WHERE ((sh.chain = 'cardano'::text) AND (sh.shard = p.shard)))))))));

CREATE VIEW console_observe.pipeline_policy_evidence AS
 SELECT policy_id AS key,
    asset_count AS asset_identities,
    nft_count AS nft_units,
    on_chain_asset_count AS asset_units,
    assets_complete AS catalog_complete
   FROM catalogue.collections
  WHERE ((chain = 'cardano'::text) AND (policy_id ~ '^[0-9a-f]{56}$'::text));

CREATE VIEW console_observe.queue_summary AS
 WITH jobs AS (
         SELECT j.queue,
            j.waiting_datum_hash,
            j.run_at,
                CASE
                    WHEN (EXISTS ( SELECT
                       FROM console_observe.pipeline_accepted_datums a
                      WHERE ((a.outref = COALESCE(j.waiting_datum_outref,
                            CASE
                                WHEN ((j.queue = 'market-indexer-item'::text) AND (j.idempotency_key ~~ 'market-datum:%'::text)) THEN SUBSTRING(j.idempotency_key FROM 14)
                                ELSE NULL::text
                            END)) AND (a.datum_hash = COALESCE(j.waiting_datum_hash,
                            CASE
                                WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                                ELSE NULL::text
                            END)) AND a.pending))) THEN 'dormant'::text
                    WHEN (j.locked_until > now()) THEN 'leased'::text
                    WHEN (j.attempts >= j.max_attempts) THEN 'exhausted'::text
                    WHEN (j.run_at > now()) THEN 'delayed'::text
                    ELSE 'ready'::text
                END AS state
           FROM operations.indexer_jobs j
          WHERE (j.finished_at IS NULL)
        ), counts AS (
         SELECT jobs.queue,
            count(*) AS unfinished,
            count(*) FILTER (WHERE (jobs.state = 'dormant'::text)) AS dormant,
            count(*) FILTER (WHERE (jobs.state = 'ready'::text)) AS ready,
            count(*) FILTER (WHERE (jobs.state = 'leased'::text)) AS leased,
            count(*) FILTER (WHERE (jobs.state = 'delayed'::text)) AS delayed,
            count(*) FILTER (WHERE (jobs.state = 'exhausted'::text)) AS exhausted,
            count(*) FILTER (WHERE ((jobs.waiting_datum_hash IS NOT NULL) AND (jobs.state = ANY (ARRAY['ready'::text, 'delayed'::text, 'leased'::text])))) AS "waitingDatum",
            min(jobs.run_at) FILTER (WHERE (jobs.state = 'ready'::text)) AS "oldestReadyAt",
            EXTRACT(epoch FROM (now() - min(jobs.run_at) FILTER (WHERE (jobs.state = 'ready'::text)))) AS "oldestReadyAgeSeconds"
           FROM jobs
          GROUP BY jobs.queue
        ), failures AS (
         SELECT f_1.queue,
            count(*) FILTER (WHERE ((j.finished_at IS NOT NULL) AND (EXISTS ( SELECT
                   FROM console_observe.pipeline_accepted_datums a
                  WHERE ((a.outref = COALESCE(j.waiting_datum_outref,
                        CASE
                            WHEN ((j.queue = 'market-indexer-item'::text) AND (j.idempotency_key ~~ 'market-datum:%'::text)) THEN SUBSTRING(j.idempotency_key FROM 14)
                            ELSE NULL::text
                        END)) AND (a.datum_hash = COALESCE(j.waiting_datum_hash,
                        CASE
                            WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                            ELSE NULL::text
                        END)) AND a.pending))))) AS dormant_failures,
            count(*) FILTER (WHERE ((NOT (EXISTS ( SELECT
                   FROM console_observe.pipeline_accepted_datums a
                  WHERE ((a.outref = COALESCE(j.waiting_datum_outref,
                        CASE
                            WHEN ((j.queue = 'market-indexer-item'::text) AND (j.idempotency_key ~~ 'market-datum:%'::text)) THEN SUBSTRING(j.idempotency_key FROM 14)
                            ELSE NULL::text
                        END)) AND (a.datum_hash = COALESCE(j.waiting_datum_hash,
                        CASE
                            WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                            ELSE NULL::text
                        END)) AND a.pending)))) AND (f_1.parked_at IS NULL) AND (j.recovery_attempt < 3))) AS "retryableFailures",
            count(*) FILTER (WHERE ((NOT (EXISTS ( SELECT
                   FROM console_observe.pipeline_accepted_datums a
                  WHERE ((a.outref = COALESCE(j.waiting_datum_outref,
                        CASE
                            WHEN ((j.queue = 'market-indexer-item'::text) AND (j.idempotency_key ~~ 'market-datum:%'::text)) THEN SUBSTRING(j.idempotency_key FROM 14)
                            ELSE NULL::text
                        END)) AND (a.datum_hash = COALESCE(j.waiting_datum_hash,
                        CASE
                            WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                            ELSE NULL::text
                        END)) AND a.pending)))) AND ((f_1.parked_at IS NOT NULL) OR (j.recovery_attempt >= 3)))) AS "parkedFailures"
           FROM (operations.queue_failures f_1
             JOIN operations.indexer_jobs j ON ((j.id = f_1.job_id)))
          WHERE (f_1.resolved_at IS NULL)
          GROUP BY f_1.queue
        )
 SELECT COALESCE(c.queue, f.queue) AS queue,
    COALESCE(c.unfinished, (0)::bigint) AS unfinished,
    COALESCE(c.ready, (0)::bigint) AS ready,
    COALESCE(c.leased, (0)::bigint) AS leased,
    COALESCE(c.delayed, (0)::bigint) AS delayed,
    COALESCE(c.exhausted, (0)::bigint) AS exhausted,
    COALESCE(c."waitingDatum", (0)::bigint) AS "waitingDatum",
    c."oldestReadyAt",
    c."oldestReadyAgeSeconds",
    COALESCE(f."retryableFailures", (0)::bigint) AS "retryableFailures",
    COALESCE(f."parkedFailures", (0)::bigint) AS "parkedFailures",
    (COALESCE(c.dormant, (0)::bigint) + COALESCE(f.dormant_failures, (0)::bigint)) AS dormant
   FROM (counts c
     FULL JOIN failures f USING (queue));

CREATE VIEW console_observe.pipeline_stage_summary AS
 WITH history_jobs AS (
         SELECT
                CASE
                    WHEN ((j.payload ->> 'kind'::text) = 'chain-discover'::text) THEN 'history'::text
                    ELSE 'repair'::text
                END AS stage,
                CASE
                    WHEN (((j.finished_at IS NULL) OR ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL))) AND (EXISTS ( SELECT
                       FROM console_observe.pipeline_accepted_datums a
                      WHERE ((a.outref = COALESCE(j.waiting_datum_outref,
                            CASE
                                WHEN ((j.queue = 'market-indexer-item'::text) AND (j.idempotency_key ~~ 'market-datum:%'::text)) THEN SUBSTRING(j.idempotency_key FROM 14)
                                ELSE NULL::text
                            END)) AND (a.datum_hash = COALESCE(j.waiting_datum_hash,
                            CASE
                                WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                                ELSE NULL::text
                            END)) AND a.pending)))) THEN 'dormant'::text
                    WHEN ((j.finished_at IS NULL) AND (j.locked_until > now())) THEN 'leased'::text
                    WHEN ((j.finished_at IS NULL) AND (j.attempts >= j.max_attempts)) THEN 'exhausted'::text
                    WHEN ((j.finished_at IS NULL) AND (j.run_at > now())) THEN 'delayed'::text
                    WHEN (j.finished_at IS NULL) THEN 'ready'::text
                    WHEN ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL) AND ((f.parked_at IS NOT NULL) OR (j.recovery_attempt >= 3))) THEN 'parked'::text
                    WHEN ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL)) THEN 'retryable'::text
                    WHEN (f.job_id IS NOT NULL) THEN 'resolved'::text
                    ELSE 'complete'::text
                END AS state
           FROM (operations.indexer_jobs j
             LEFT JOIN operations.queue_failures f ON ((f.job_id = j.id)))
          WHERE ((j.queue = ANY (ARRAY['chain-indexer-discover'::text, 'chain-indexer-policy'::text, 'chain-indexer-asset'::text, 'market-indexer'::text, 'market-indexer-item'::text])) AND ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-discover'::text, 'chain-metadata-repair'::text])))
        ), datum_states AS (
         SELECT d.state
           FROM console_observe.pipeline_datums d
          WHERE d.gate_present
        )
 SELECT j.stage,
    jsonb_build_object('ready', count(*) FILTER (WHERE (j.state = 'ready'::text)), 'leased', count(*) FILTER (WHERE (j.state = 'leased'::text)), 'delayed', count(*) FILTER (WHERE (j.state = 'delayed'::text)), 'exhausted', count(*) FILTER (WHERE (j.state = 'exhausted'::text)), 'retryable', count(*) FILTER (WHERE (j.state = 'retryable'::text)), 'queueParked', count(*) FILTER (WHERE (j.state = 'parked'::text)), 'dormant', count(*) FILTER (WHERE (j.state = 'dormant'::text))) AS metrics
   FROM history_jobs j
  GROUP BY j.stage
UNION ALL
 SELECT 'catalog'::text AS stage,
    jsonb_build_object('policies', count(*), 'complete', count(*) FILTER (WHERE (pipeline_policies.state = 'complete'::text)), 'incomplete', count(*) FILTER (WHERE (pipeline_policies.state <> 'complete'::text)), 'parked', count(*) FILTER (WHERE (pipeline_policies.state = 'parked'::text))) AS metrics
   FROM console_observe.pipeline_policies
UNION ALL
 SELECT 'market'::text AS stage,
    jsonb_build_object('venues', count(*)) AS metrics
   FROM console_observe.pipeline_venues
UNION ALL
 SELECT 'datum'::text AS stage,
    jsonb_build_object('gates', count(*), 'waitingJobs', ( SELECT count(*) AS count
           FROM operations.indexer_jobs j
          WHERE ((j.queue = ANY (ARRAY['chain-indexer-discover'::text, 'chain-indexer-policy'::text, 'chain-indexer-asset'::text, 'market-indexer'::text, 'market-indexer-item'::text])) AND (j.finished_at IS NULL) AND (j.waiting_datum_hash IS NOT NULL) AND (NOT (EXISTS ( SELECT
                   FROM console_observe.pipeline_accepted_datums a
                  WHERE ((a.outref = COALESCE(j.waiting_datum_outref,
                        CASE
                            WHEN ((j.queue = 'market-indexer-item'::text) AND (j.idempotency_key ~~ 'market-datum:%'::text)) THEN SUBSTRING(j.idempotency_key FROM 14)
                            ELSE NULL::text
                        END)) AND (a.datum_hash = COALESCE(j.waiting_datum_hash,
                        CASE
                            WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                            ELSE NULL::text
                        END)) AND a.pending)))) AND ((j.locked_until > now()) OR (j.attempts < j.max_attempts)))), 'acceptedUnavailable', ( SELECT count(*) AS count
           FROM console_observe.pipeline_accepted_datums
          WHERE pipeline_accepted_datums.pending), 'dormantJobs', ( SELECT COALESCE(sum(queue_summary.dormant), (0)::numeric) AS "coalesce"
           FROM console_observe.queue_summary
          WHERE (queue_summary.queue = ANY (ARRAY['chain-indexer-discover'::text, 'chain-indexer-policy'::text, 'chain-indexer-asset'::text, 'market-indexer'::text, 'market-indexer-item'::text]))), 'leased', count(*) FILTER (WHERE (datum_states.state = 'leased'::text)), 'delayed', count(*) FILTER (WHERE (datum_states.state = 'delayed'::text)), 'outage', count(*) FILTER (WHERE (datum_states.state = 'outage'::text))) AS metrics
   FROM datum_states
UNION ALL
 SELECT 'resync'::text AS stage,
    jsonb_build_object('targets', count(*), 'complete', count(*) FILTER (WHERE ((pipeline_resync.target_slot IS NOT NULL) AND (pipeline_resync.created_slot >= pipeline_resync.target_slot) AND (pipeline_resync.spent_slot >= pipeline_resync.target_slot))), 'incomplete', count(*) FILTER (WHERE ((pipeline_resync.target_slot IS NULL) OR (pipeline_resync.created_slot IS NULL) OR (pipeline_resync.spent_slot IS NULL) OR (pipeline_resync.created_slot < pipeline_resync.target_slot) OR (pipeline_resync.spent_slot < pipeline_resync.target_slot)))) AS metrics
   FROM console_observe.pipeline_resync;

CREATE VIEW console_observe.pipeline_stream_candidates AS
 SELECT 'job'::text AS kind,
    j.key,
    ''::text AS aux,
    j.state,
    'stream'::text AS parent_kind,
    s.key AS parent_key,
    s.aux AS parent_aux
   FROM ((console_observe.pipeline_jobs j
     JOIN console_observe.pipeline_streams s ON (((s.key = j.address) AND (s.aux = (j.stream || COALESCE((':'::text || j.policy_id), ''::text))))))
     LEFT JOIN console_observe.pipeline_policies p ON ((p.key = j.policy_id)))
  WHERE ((j.work_kind = 'market-window'::text) AND (NOT (EXISTS ( SELECT
           FROM operations.work_windows w
          WHERE (w.id = j.window_id)))) AND ((j.stage <> 'catalog'::text) OR (p.key IS NULL)))
UNION ALL
 SELECT 'window'::text AS kind,
    w.key,
    ''::text AS aux,
        CASE
            WHEN w.superseded THEN 'superseded'::text
            WHEN (w.completed_at IS NOT NULL) THEN 'complete'::text
            ELSE 'active'::text
        END AS state,
    'stream'::text AS parent_kind,
    s.key AS parent_key,
    s.aux AS parent_aux
   FROM (console_observe.pipeline_windows w
     JOIN console_observe.pipeline_streams s ON (((s.key = w.address) AND (s.aux = (w.stream || COALESCE((':'::text || w.policy_id), ''::text))))))
  WHERE (w.pipeline = 'market'::text);

CREATE VIEW console_observe.pipeline_stream_jobs AS
 SELECT 'job'::text AS kind,
    key,
    ''::text AS aux,
    state,
    'stream'::text AS parent_kind,
    address AS parent_key,
    (stream || COALESCE((':'::text || policy_id), ''::text)) AS parent_aux
   FROM console_observe.pipeline_jobs j
  WHERE ((work_kind = 'market-window'::text) AND (NOT (EXISTS ( SELECT
           FROM operations.work_windows w
          WHERE (w.id = j.window_id)))) AND ((stage <> 'catalog'::text) OR (NOT (EXISTS ( SELECT
           FROM console_observe.pipeline_policies p
          WHERE (p.key = j.policy_id))))) AND (EXISTS ( SELECT
           FROM console_observe.pipeline_streams s
          WHERE ((s.key = j.address) AND (s.aux = (j.stream || COALESCE((':'::text || j.policy_id), ''::text)))))));

CREATE VIEW console_observe.pipeline_stream_windows AS
 SELECT 'window'::text AS kind,
    id AS key,
    ''::text AS aux,
        CASE
            WHEN COALESCE(((body -> 'superseded'::text) = 'true'::jsonb), false) THEN 'superseded'::text
            WHEN (completed_at IS NOT NULL) THEN 'complete'::text
            ELSE 'active'::text
        END AS state,
    'stream'::text AS parent_kind,
    entity_key AS parent_key,
    (
        CASE
            WHEN ((body ->> 'stream'::text) = ANY (ARRAY['created'::text, 'spent'::text])) THEN (body ->> 'stream'::text)
            ELSE NULL::text
        END || COALESCE((':'::text ||
        CASE
            WHEN ((pipeline = 'chain'::text) AND (entity_key ~ '^[0-9a-f]{56}$'::text)) THEN entity_key
            WHEN ((body ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text) THEN (body ->> 'policy'::text)
            ELSE NULL::text
        END), ''::text)) AS parent_aux
   FROM operations.work_windows w
  WHERE ((pipeline = 'market'::text) AND (entity_key ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text) AND ((length(id) >= 1) AND (length(id) <= 512)) AND (EXISTS ( SELECT
           FROM console_observe.pipeline_streams s
          WHERE ((s.key = w.entity_key) AND (s.aux = (
                CASE
                    WHEN ((w.body ->> 'stream'::text) = ANY (ARRAY['created'::text, 'spent'::text])) THEN (w.body ->> 'stream'::text)
                    ELSE NULL::text
                END || COALESCE((':'::text ||
                CASE
                    WHEN ((w.pipeline = 'chain'::text) AND (w.entity_key ~ '^[0-9a-f]{56}$'::text)) THEN w.entity_key
                    WHEN ((w.body ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text) THEN (w.body ->> 'policy'::text)
                    ELSE NULL::text
                END), ''::text)))))));

CREATE VIEW console_observe.pipeline_unlinked_jobs AS
 SELECT 'job'::text AS kind,
    (j.id)::text AS key,
    ''::text AS aux,
        CASE
            WHEN (((j.finished_at IS NULL) OR ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL))) AND (EXISTS ( SELECT
               FROM console_observe.pipeline_accepted_datums a
              WHERE ((a.outref = COALESCE(j.waiting_datum_outref,
                    CASE
                        WHEN ((j.queue = 'market-indexer-item'::text) AND (j.idempotency_key ~~ 'market-datum:%'::text)) THEN SUBSTRING(j.idempotency_key FROM 14)
                        ELSE NULL::text
                    END)) AND (a.datum_hash = COALESCE(j.waiting_datum_hash,
                    CASE
                        WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                        ELSE NULL::text
                    END)) AND a.pending)))) THEN 'dormant'::text
            WHEN ((j.finished_at IS NULL) AND (j.locked_until > now())) THEN 'leased'::text
            WHEN ((j.finished_at IS NULL) AND (j.attempts >= j.max_attempts)) THEN 'exhausted'::text
            WHEN ((j.finished_at IS NULL) AND (j.run_at > now())) THEN 'delayed'::text
            WHEN (j.finished_at IS NULL) THEN 'ready'::text
            WHEN ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL) AND ((f.parked_at IS NOT NULL) OR (j.recovery_attempt >= 3))) THEN 'parked'::text
            WHEN ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL)) THEN 'retryable'::text
            WHEN (f.job_id IS NOT NULL) THEN 'resolved'::text
            ELSE 'complete'::text
        END AS state,
    'unlinked'::text AS parent_kind,
        CASE
            WHEN (
            CASE
                WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                ELSE 'other'::text
            END = 'chain-discover'::text) THEN 'history'::text
            WHEN (
            CASE
                WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                ELSE 'other'::text
            END = 'chain-metadata-repair'::text) THEN 'repair'::text
            WHEN (j.queue ~~ 'market-%'::text) THEN 'market'::text
            ELSE 'catalog'::text
        END AS parent_key,
    ''::text AS parent_aux,
        CASE
            WHEN (
            CASE
                WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                ELSE 'other'::text
            END = 'chain-discover'::text) THEN 'history'::text
            WHEN (
            CASE
                WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                ELSE 'other'::text
            END = 'chain-metadata-repair'::text) THEN 'repair'::text
            WHEN (j.queue ~~ 'market-%'::text) THEN 'market'::text
            ELSE 'catalog'::text
        END AS stage,
    (j.finished_at IS NULL) AS unfinished
   FROM (operations.indexer_jobs j
     LEFT JOIN LATERAL ( SELECT queue_failures.job_id,
            queue_failures.resolved_at,
            queue_failures.parked_at
           FROM operations.queue_failures
          WHERE (queue_failures.job_id = j.id)
         OFFSET 0) f ON (true))
  WHERE ((j.queue = ANY (ARRAY['chain-indexer-discover'::text, 'chain-indexer-policy'::text, 'chain-indexer-asset'::text, 'market-indexer'::text, 'market-indexer-item'::text])) AND ((j.payload ->> 'kind'::text) IS DISTINCT FROM 'chain-discover'::text) AND ((j.payload ->> 'kind'::text) IS DISTINCT FROM 'chain-metadata-repair'::text) AND (NOT (EXISTS ( SELECT
           FROM operations.work_windows w
          WHERE (w.id =
                CASE
                    WHEN ((length((j.payload ->> 'window'::text)) >= 1) AND (length((j.payload ->> 'window'::text)) <= 512)) THEN (j.payload ->> 'window'::text)
                    ELSE NULL::text
                END)
         OFFSET 0))) AND ((
        CASE
            WHEN (
            CASE
                WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                ELSE 'other'::text
            END = 'chain-discover'::text) THEN 'history'::text
            WHEN (
            CASE
                WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                ELSE 'other'::text
            END = 'chain-metadata-repair'::text) THEN 'repair'::text
            WHEN (j.queue ~~ 'market-%'::text) THEN 'market'::text
            ELSE 'catalog'::text
        END <> 'catalog'::text) OR (NOT (EXISTS ( SELECT
           FROM console_observe.pipeline_policies p
          WHERE (p.key =
                CASE
                    WHEN ((j.payload ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text) THEN (j.payload ->> 'policy'::text)
                    ELSE NULL::text
                END))))) AND (((j.payload ->> 'kind'::text) IS DISTINCT FROM 'market-window'::text) OR (NOT (EXISTS ( SELECT
           FROM console_observe.pipeline_streams st
          WHERE ((st.key =
                CASE
                    WHEN ((j.payload ->> 'address'::text) ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text) THEN (j.payload ->> 'address'::text)
                    ELSE NULL::text
                END) AND (st.aux = (
                CASE
                    WHEN ((j.payload ->> 'stream'::text) = ANY (ARRAY['created'::text, 'spent'::text])) THEN (j.payload ->> 'stream'::text)
                    ELSE NULL::text
                END || COALESCE((':'::text ||
                CASE
                    WHEN ((j.payload ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text) THEN (j.payload ->> 'policy'::text)
                    ELSE NULL::text
                END), ''::text)))))))));

CREATE VIEW console_observe.pipeline_unlinked_policies AS
 SELECT 'policy'::text AS kind,
    key,
    ''::text AS aux,
    state,
    'unlinked'::text AS parent_kind,
    'catalog'::text AS parent_key,
    ''::text AS parent_aux,
    'catalog'::text AS stage
   FROM console_observe.pipeline_policies p
  WHERE (NOT (EXISTS ( SELECT
           FROM operations.policy_shards sh
          WHERE ((sh.chain = 'cardano'::text) AND (sh.shard = p.shard)))));

CREATE VIEW console_observe.pipeline_unlinked_windows AS
 SELECT 'window'::text AS kind,
    key,
    ''::text AS aux,
        CASE
            WHEN superseded THEN 'superseded'::text
            WHEN (completed_at IS NOT NULL) THEN 'complete'::text
            ELSE 'active'::text
        END AS state,
    'unlinked'::text AS parent_kind,
        CASE
            WHEN (pipeline = 'chain'::text) THEN 'catalog'::text
            ELSE 'market'::text
        END AS parent_key,
    ''::text AS parent_aux,
        CASE
            WHEN (pipeline = 'chain'::text) THEN 'catalog'::text
            ELSE 'market'::text
        END AS stage
   FROM console_observe.pipeline_windows w
  WHERE (((pipeline = 'chain'::text) AND (NOT (EXISTS ( SELECT
           FROM console_observe.pipeline_policies p
          WHERE (p.key = w.policy_id))))) OR ((pipeline = 'market'::text) AND (NOT (EXISTS ( SELECT
           FROM console_observe.pipeline_streams st
          WHERE ((st.key = w.address) AND (st.aux = (w.stream || COALESCE((':'::text || w.policy_id), ''::text)))))))));

CREATE VIEW console_observe.pipeline_unlinked_candidates AS
 SELECT pipeline_unlinked_jobs.kind,
    pipeline_unlinked_jobs.key,
    pipeline_unlinked_jobs.aux,
    pipeline_unlinked_jobs.state,
    pipeline_unlinked_jobs.parent_kind,
    pipeline_unlinked_jobs.parent_key,
    pipeline_unlinked_jobs.parent_aux,
    pipeline_unlinked_jobs.stage
   FROM console_observe.pipeline_unlinked_jobs
UNION ALL
 SELECT pipeline_unlinked_policies.kind,
    pipeline_unlinked_policies.key,
    pipeline_unlinked_policies.aux,
    pipeline_unlinked_policies.state,
    pipeline_unlinked_policies.parent_kind,
    pipeline_unlinked_policies.parent_key,
    pipeline_unlinked_policies.parent_aux,
    pipeline_unlinked_policies.stage
   FROM console_observe.pipeline_unlinked_policies
UNION ALL
 SELECT pipeline_unlinked_windows.kind,
    pipeline_unlinked_windows.key,
    pipeline_unlinked_windows.aux,
    pipeline_unlinked_windows.state,
    pipeline_unlinked_windows.parent_kind,
    pipeline_unlinked_windows.parent_key,
    pipeline_unlinked_windows.parent_aux,
    pipeline_unlinked_windows.stage
   FROM console_observe.pipeline_unlinked_windows;

CREATE VIEW console_observe.pipeline_unlinked_failures AS
 SELECT 'job'::text AS kind,
    (f.job_id)::text AS key,
    ''::text AS aux,
        CASE
            WHEN (((j.finished_at IS NULL) OR ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL))) AND (EXISTS ( SELECT
               FROM console_observe.pipeline_accepted_datums a
              WHERE ((a.outref = COALESCE(j.waiting_datum_outref,
                    CASE
                        WHEN ((j.queue = 'market-indexer-item'::text) AND (j.idempotency_key ~~ 'market-datum:%'::text)) THEN SUBSTRING(j.idempotency_key FROM 14)
                        ELSE NULL::text
                    END)) AND (a.datum_hash = COALESCE(j.waiting_datum_hash,
                    CASE
                        WHEN (((j.payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((j.payload -> 'match'::text) ->> 'datum_hash'::text)
                        ELSE NULL::text
                    END)) AND a.pending)))) THEN 'dormant'::text
            WHEN ((j.finished_at IS NULL) AND (j.locked_until > now())) THEN 'leased'::text
            WHEN ((j.finished_at IS NULL) AND (j.attempts >= j.max_attempts)) THEN 'exhausted'::text
            WHEN ((j.finished_at IS NULL) AND (j.run_at > now())) THEN 'delayed'::text
            WHEN (j.finished_at IS NULL) THEN 'ready'::text
            WHEN ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL) AND ((f.parked_at IS NOT NULL) OR (j.recovery_attempt >= 3))) THEN 'parked'::text
            WHEN ((f.job_id IS NOT NULL) AND (f.resolved_at IS NULL)) THEN 'retryable'::text
            WHEN (f.job_id IS NOT NULL) THEN 'resolved'::text
            ELSE 'complete'::text
        END AS state,
    'unlinked'::text AS parent_kind,
        CASE
            WHEN (
            CASE
                WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                ELSE 'other'::text
            END = 'chain-discover'::text) THEN 'history'::text
            WHEN (
            CASE
                WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                ELSE 'other'::text
            END = 'chain-metadata-repair'::text) THEN 'repair'::text
            WHEN (j.queue ~~ 'market-%'::text) THEN 'market'::text
            ELSE 'catalog'::text
        END AS parent_key,
    ''::text AS parent_aux,
        CASE
            WHEN (
            CASE
                WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                ELSE 'other'::text
            END = 'chain-discover'::text) THEN 'history'::text
            WHEN (
            CASE
                WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                ELSE 'other'::text
            END = 'chain-metadata-repair'::text) THEN 'repair'::text
            WHEN (j.queue ~~ 'market-%'::text) THEN 'market'::text
            ELSE 'catalog'::text
        END AS stage,
    (j.finished_at IS NULL) AS unfinished
   FROM (operations.queue_failures f
     JOIN LATERAL ( SELECT indexer_jobs.id,
            indexer_jobs.queue,
            indexer_jobs.payload,
            indexer_jobs.idempotency_key,
            indexer_jobs.run_at,
            indexer_jobs.locked_until,
            indexer_jobs.claim_token,
            indexer_jobs.attempts,
            indexer_jobs.max_attempts,
            indexer_jobs.last_error,
            indexer_jobs.created_at,
            indexer_jobs.finished_at,
            indexer_jobs.recovery_attempt,
            indexer_jobs.waiting_datum_hash,
            indexer_jobs.waiting_datum_outref
           FROM operations.indexer_jobs
          WHERE (indexer_jobs.id = f.job_id)
         OFFSET 0) j ON (true))
  WHERE ((j.finished_at IS NOT NULL) AND (j.queue = ANY (ARRAY['chain-indexer-discover'::text, 'chain-indexer-policy'::text, 'chain-indexer-asset'::text, 'market-indexer'::text, 'market-indexer-item'::text])) AND ((j.payload ->> 'kind'::text) IS DISTINCT FROM 'chain-discover'::text) AND ((j.payload ->> 'kind'::text) IS DISTINCT FROM 'chain-metadata-repair'::text) AND (NOT (EXISTS ( SELECT
           FROM operations.work_windows w
          WHERE (w.id =
                CASE
                    WHEN ((length((j.payload ->> 'window'::text)) >= 1) AND (length((j.payload ->> 'window'::text)) <= 512)) THEN (j.payload ->> 'window'::text)
                    ELSE NULL::text
                END)
         OFFSET 0))) AND ((
        CASE
            WHEN (
            CASE
                WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                ELSE 'other'::text
            END = 'chain-discover'::text) THEN 'history'::text
            WHEN (
            CASE
                WHEN ((j.payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text])) THEN (j.payload ->> 'kind'::text)
                ELSE 'other'::text
            END = 'chain-metadata-repair'::text) THEN 'repair'::text
            WHEN (j.queue ~~ 'market-%'::text) THEN 'market'::text
            ELSE 'catalog'::text
        END <> 'catalog'::text) OR (NOT (EXISTS ( SELECT
           FROM console_observe.pipeline_policies p
          WHERE (p.key =
                CASE
                    WHEN ((j.payload ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text) THEN (j.payload ->> 'policy'::text)
                    ELSE NULL::text
                END))))) AND (((j.payload ->> 'kind'::text) IS DISTINCT FROM 'market-window'::text) OR (NOT (EXISTS ( SELECT
           FROM console_observe.pipeline_streams st
          WHERE ((st.key =
                CASE
                    WHEN ((j.payload ->> 'address'::text) ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text) THEN (j.payload ->> 'address'::text)
                    ELSE NULL::text
                END) AND (st.aux = (
                CASE
                    WHEN ((j.payload ->> 'stream'::text) = ANY (ARRAY['created'::text, 'spent'::text])) THEN (j.payload ->> 'stream'::text)
                    ELSE NULL::text
                END || COALESCE((':'::text ||
                CASE
                    WHEN ((j.payload ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text) THEN (j.payload ->> 'policy'::text)
                    ELSE NULL::text
                END), ''::text)))))))));

CREATE VIEW console_observe.policies AS
 SELECT ((chain || ':'::text) || policy_id) AS key,
    chain,
    policy_id,
    assets_complete,
    catalog_epoch,
    catalog_cursor_slot,
    catalog_retryable_errors,
    catalog_gap_parked
   FROM catalogue.collections;

CREATE VIEW console_observe.repair AS
 SELECT chain,
    state,
    height,
    slot,
    target_height,
    target_slot,
    started_at,
    updated_at,
    completed_at
   FROM operations.chain_metadata_repair;

CREATE VIEW console_observe.resync AS
 SELECT ((((chain || ':'::text) || address) || ':'::text) || policy_id) AS key,
    chain,
    address,
    policy_id,
    (body -> 'epoch'::text) AS epoch,
    (body -> 'targetSlot'::text) AS target_slot,
    (body -> 'createdSlot'::text) AS created_slot,
    (body -> 'spentSlot'::text) AS spent_slot
   FROM operations.market_resync_windows;

CREATE TABLE operations.evidence_archive_batches (
    id uuid DEFAULT gen_random_uuid() NOT NULL,
    network text NOT NULL,
    state text DEFAULT 'pending'::text NOT NULL,
    token bigint DEFAULT 0 NOT NULL,
    lease_until timestamp with time zone,
    attempts integer DEFAULT 0 NOT NULL,
    failure_code text,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    verified_at timestamp with time zone,
    CONSTRAINT evidence_archive_batches_network_check CHECK ((network = ANY (ARRAY['mainnet'::text, 'preprod'::text, 'preview'::text]))),
    CONSTRAINT evidence_archive_batches_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'failed'::text, 'verified'::text])))
);

CREATE VIEW console_observe.runtime_archive_batches AS
 SELECT network,
    state,
    attempts,
    created_at,
    verified_at,
        CASE
            WHEN (state = 'failed'::text) THEN 'archive_operation_failed'::text
            ELSE NULL::text
        END AS failure_code
   FROM operations.evidence_archive_batches;

CREATE TABLE operations.worker_leases (
    name text NOT NULL,
    owner text NOT NULL,
    fence bigint NOT NULL,
    lease_until timestamp with time zone NOT NULL,
    CONSTRAINT worker_leases_fence_check CHECK ((fence > 0))
);

CREATE TABLE operations.worker_processes (
    process_id text NOT NULL,
    network text NOT NULL,
    observed_at timestamp with time zone NOT NULL,
    metrics jsonb NOT NULL
);

CREATE VIEW console_observe.runtime_workers AS
 SELECT network,
    observed_at,
    jsonb_build_object('schemaVersion', (metrics -> 'schemaVersion'::text), 'chainReady', (metrics -> 'chainReady'::text), 'marketReady', (metrics -> 'marketReady'::text), 'ready', (metrics -> 'ready'::text), 'cpuPercent', (metrics -> 'cpuPercent'::text), 'goMemoryBytes', (metrics -> 'goMemoryBytes'::text), 'sqlConnections', (metrics -> 'sqlConnections'::text), 'sqlMaxConnections', (metrics -> 'sqlMaxConnections'::text), 'sourceLeaseLive', ( SELECT (l.lease_until > clock_timestamp())
           FROM operations.worker_leases l
          WHERE (l.name = ('chain-source:'::text || w.network))), 'sourceLeaseUntil', ( SELECT l.lease_until
           FROM operations.worker_leases l
          WHERE (l.name = ('chain-source:'::text || w.network))), 'thisSourceOwner', ( SELECT (l.owner = w.process_id)
           FROM operations.worker_leases l
          WHERE (l.name = ('chain-source:'::text || w.network))), 'archive', jsonb_build_object('enabled', ((metrics -> 'archive'::text) -> 'enabled'::text), 'healthy', ((metrics -> 'archive'::text) -> 'healthy'::text), 'failures', ((metrics -> 'archive'::text) -> 'failures'::text), 'lastSuccess', ((metrics -> 'archive'::text) -> 'lastSuccess'::text))) AS data
   FROM operations.worker_processes w;

CREATE VIEW console_observe.shards AS
 SELECT chain,
    shard,
    after_policy,
    current_policy,
    lease_until,
    idle_until
   FROM operations.policy_shards;

CREATE TABLE console_observe.snapshots (
    section text NOT NULL,
    source text NOT NULL,
    status text NOT NULL,
    sampled_at timestamp with time zone NOT NULL,
    last_success_at timestamp with time zone,
    interval_seconds integer NOT NULL,
    reason text DEFAULT ''::text NOT NULL,
    data jsonb DEFAULT '{}'::jsonb NOT NULL,
    CONSTRAINT snapshots_data_check CHECK ((octet_length((data)::text) <= 2097152)),
    CONSTRAINT snapshots_interval_seconds_check CHECK (((interval_seconds >= 1) AND (interval_seconds <= 3600))),
    CONSTRAINT snapshots_section_check CHECK ((section = ANY (ARRAY['pipeline'::text, 'kubernetes'::text, 'database'::text, 'databaseActivity'::text, 'exporter'::text, 'backups'::text]))),
    CONSTRAINT snapshots_status_check CHECK ((status = ANY (ARRAY['ok'::text, 'partial'::text, 'unavailable'::text, 'unsupported'::text, 'stale'::text])))
);

CREATE TABLE console_observe.sql_observer (
    singleton boolean DEFAULT true NOT NULL,
    owner text NOT NULL,
    fence bigint NOT NULL,
    lease_until timestamp with time zone NOT NULL,
    pipeline_due timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    database_due timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    activity_due timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    history_due timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    cleanup_due timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT sql_observer_fence_check CHECK ((fence > 0)),
    CONSTRAINT sql_observer_owner_check CHECK ((octet_length(owner) = 64)),
    CONSTRAINT sql_observer_singleton_check CHECK (singleton)
);

CREATE VIEW console_observe.venues AS
 SELECT ((chain || ':'::text) || address) AS key,
    chain,
    address,
    (body -> 'createdSlot'::text) AS created_slot,
    (body -> 'spentSlot'::text) AS spent_slot,
    (body -> 'targetSlot'::text) AS target_slot,
    (body -> 'lastStepAt'::text) AS last_step_at,
    (body -> 'leaseUntil'::text) AS lease_until
   FROM operations.discover_addresses;

CREATE VIEW console_observe.window_summary AS
 SELECT pipeline,
    count(*) AS active,
    COALESCE(sum(pending), (0)::bigint) AS pending
   FROM operations.work_windows
  WHERE (completed_at IS NULL)
  GROUP BY pipeline;

CREATE VIEW console_observe.windows AS
 SELECT id AS key,
    pipeline,
    entity_key,
    epoch,
    start_slot,
    end_slot,
    pending,
    completed_at
   FROM operations.work_windows;

CREATE TABLE operations.blockfrost_budget (
    network text NOT NULL,
    day date NOT NULL,
    day_calls integer NOT NULL,
    minute timestamp with time zone NOT NULL,
    minute_calls integer NOT NULL,
    CONSTRAINT blockfrost_budget_day_calls_check CHECK (((day_calls >= 0) AND (day_calls <= 1000))),
    CONSTRAINT blockfrost_budget_minute_calls_check CHECK (((minute_calls >= 0) AND (minute_calls <= 10))),
    CONSTRAINT blockfrost_budget_network_check CHECK ((network = ANY (ARRAY['mainnet'::text, 'preprod'::text, 'preview'::text])))
);

CREATE TABLE operations.evidence_archive_backup_manifests (
    backup_id text NOT NULL,
    manifest_sha256 text NOT NULL
);

CREATE TABLE operations.evidence_archive_backups (
    id text NOT NULL,
    receipt_sha256 text NOT NULL,
    succeeded_at timestamp with time zone NOT NULL,
    retained_until timestamp with time zone NOT NULL,
    CONSTRAINT evidence_archive_backups_check CHECK ((retained_until > succeeded_at)),
    CONSTRAINT evidence_archive_backups_receipt_sha256_check CHECK ((receipt_sha256 ~ '^[0-9a-f]{64}$'::text))
);

CREATE TABLE operations.evidence_archive_dependencies (
    parent_id bigint NOT NULL,
    child_id bigint NOT NULL,
    CONSTRAINT evidence_archive_dependencies_check CHECK ((parent_id <> child_id))
);

CREATE TABLE operations.evidence_archive_guard (
    id integer NOT NULL,
    CONSTRAINT evidence_archive_guard_id_check CHECK ((id = 1))
);

CREATE TABLE operations.evidence_archive_manifests (
    sha256 text NOT NULL,
    body bytea NOT NULL,
    bucket text NOT NULL,
    pack_object text NOT NULL,
    pack_version_id text NOT NULL,
    manifest_object text NOT NULL,
    manifest_version_id text NOT NULL,
    compressed_bytes bigint NOT NULL,
    raw_bytes bigint NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT evidence_archive_manifests_body_check CHECK (((octet_length(body) >= 1) AND (octet_length(body) <= 262144))),
    CONSTRAINT evidence_archive_manifests_check CHECK ((encode(sha256(body), 'hex'::text) = sha256)),
    CONSTRAINT evidence_archive_manifests_compressed_bytes_check CHECK ((compressed_bytes > 0)),
    CONSTRAINT evidence_archive_manifests_raw_bytes_check CHECK (((raw_bytes >= 1) AND (raw_bytes <= 16777216))),
    CONSTRAINT evidence_archive_manifests_sha256_check CHECK ((sha256 ~ '^[0-9a-f]{64}$'::text))
);

CREATE TABLE operations.evidence_archive_observations (
    record_id bigint NOT NULL,
    observation_sha256 text NOT NULL,
    metadata jsonb NOT NULL,
    context jsonb NOT NULL,
    CONSTRAINT evidence_archive_observations_observation_sha256_check CHECK ((observation_sha256 ~ '^[0-9a-f]{64}$'::text))
);

CREATE TABLE operations.evidence_archive_outbox (
    record_id bigint NOT NULL,
    batch_id uuid,
    state text DEFAULT 'pending'::text NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT evidence_archive_outbox_state_check CHECK ((state = ANY (ARRAY['pending'::text, 'verified'::text])))
);

CREATE TABLE operations.evidence_archive_pins (
    owner_kind text NOT NULL,
    owner_id text NOT NULL,
    record_id bigint NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT evidence_archive_pins_owner_kind_check CHECK ((owner_kind = ANY (ARRAY['live-order'::text, 'configuration'::text, 'pending-quote'::text, 'pending-submission'::text, 'replay'::text, 'repair'::text, 'reader'::text])))
);

CREATE TABLE operations.evidence_archive_progress (
    name text NOT NULL,
    cursor bigint DEFAULT 0 NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL
);

CREATE TABLE operations.evidence_archive_records (
    id bigint NOT NULL,
    network text NOT NULL,
    kind text NOT NULL,
    hash text NOT NULL,
    metadata jsonb NOT NULL,
    context jsonb NOT NULL,
    payload_sha256 text NOT NULL,
    payload_bytes integer NOT NULL,
    hot_payload bytea,
    captured_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    manifest_sha256 text,
    locator jsonb,
    legacy_datum_hash text,
    CONSTRAINT evidence_archive_records_check CHECK (((hot_payload IS NULL) OR (encode(sha256(hot_payload), 'hex'::text) = payload_sha256))),
    CONSTRAINT evidence_archive_records_check1 CHECK (((manifest_sha256 IS NULL) = (locator IS NULL))),
    CONSTRAINT evidence_archive_records_check2 CHECK (((hot_payload IS NOT NULL) OR (manifest_sha256 IS NOT NULL))),
    CONSTRAINT evidence_archive_records_check3 CHECK (((legacy_datum_hash IS NULL) OR ((kind = 'datum'::text) AND (legacy_datum_hash = hash)))),
    CONSTRAINT evidence_archive_records_hash_check CHECK ((hash ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT evidence_archive_records_hot_payload_check CHECK (((hot_payload IS NULL) OR ((octet_length(hot_payload) >= 1) AND (octet_length(hot_payload) <= 8000000)))),
    CONSTRAINT evidence_archive_records_kind_check CHECK ((kind = ANY (ARRAY['block'::text, 'transaction'::text, 'transaction-body'::text, 'witness-set'::text, 'auxiliary-data'::text, 'datum'::text]))),
    CONSTRAINT evidence_archive_records_network_check CHECK ((network = ANY (ARRAY['mainnet'::text, 'preprod'::text, 'preview'::text]))),
    CONSTRAINT evidence_archive_records_payload_bytes_check CHECK (((payload_bytes >= 1) AND (payload_bytes <= 8000000))),
    CONSTRAINT evidence_archive_records_payload_sha256_check CHECK ((payload_sha256 ~ '^[0-9a-f]{64}$'::text))
);

ALTER TABLE operations.evidence_archive_records ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME operations.evidence_archive_records_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE operations.evidence_archive_restore_proofs (
    backup_id text NOT NULL,
    manifest_sha256 text NOT NULL,
    proof_sha256 text NOT NULL,
    proven_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT evidence_archive_restore_proofs_proof_sha256_check CHECK ((proof_sha256 ~ '^[0-9a-f]{64}$'::text))
);

CREATE TABLE operations.evidence_archive_selection (
    name text NOT NULL,
    after_hash text DEFAULT ''::text NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL
);

CREATE TABLE operations.home_rollups (
    scope text NOT NULL,
    body jsonb NOT NULL
);

CREATE TABLE operations.index_cursors (
    chain text NOT NULL,
    body jsonb NOT NULL
);

CREATE TABLE operations.mint_discover (
    chain text NOT NULL,
    body jsonb NOT NULL
);

CREATE TABLE operations.operator_archive_readers (
    owner text NOT NULL,
    role_name name NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT operator_archive_readers_owner_check CHECK ((owner ~ '^reader:[0-9a-f]{32}$'::text))
);

CREATE TABLE operations.pipeline_runs (
    chain text NOT NULL,
    pipeline text NOT NULL,
    body jsonb NOT NULL,
    CONSTRAINT pipeline_runs_kind CHECK ((pipeline = ANY (ARRAY['chain'::text, 'market'::text, 'legacy'::text])))
);

CREATE TABLE operations.platform_change_fence (
    singleton boolean DEFAULT true NOT NULL,
    kind text DEFAULT ''::text NOT NULL,
    owner text DEFAULT ''::text NOT NULL,
    token bigint DEFAULT 0 NOT NULL,
    started_at timestamp with time zone,
    CONSTRAINT platform_change_fence_check CHECK ((((kind = ''::text) AND (owner = ''::text) AND (started_at IS NULL)) OR ((kind <> ''::text) AND (owner <> ''::text) AND (started_at IS NOT NULL)))),
    CONSTRAINT platform_change_fence_kind_check CHECK ((kind = ANY (ARRAY[''::text, 'migration'::text, 'replay'::text, 'repair'::text]))),
    CONSTRAINT platform_change_fence_singleton_check CHECK (singleton),
    CONSTRAINT platform_change_fence_token_check CHECK ((token >= 0))
);

CREATE TABLE operations.platform_change_recoveries (
    id bigint NOT NULL,
    recovered_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    kind text NOT NULL,
    owner text NOT NULL,
    token bigint NOT NULL,
    receipt_sha256 text NOT NULL,
    CONSTRAINT platform_change_recoveries_receipt_sha256_check CHECK ((receipt_sha256 ~ '^[0-9a-f]{64}$'::text))
);

ALTER TABLE operations.platform_change_recoveries ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME operations.platform_change_recoveries_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE operations.provider_admission_ports (
    network text NOT NULL,
    provider text NOT NULL,
    port_id text NOT NULL,
    request_times timestamp with time zone[] DEFAULT '{}'::timestamp with time zone[] NOT NULL,
    public_times timestamp with time zone[] DEFAULT '{}'::timestamp with time zone[] NOT NULL,
    ingestion_times timestamp with time zone[] DEFAULT '{}'::timestamp with time zone[] NOT NULL,
    foreground_times timestamp with time zone[] DEFAULT '{}'::timestamp with time zone[] NOT NULL,
    cooldown_until timestamp with time zone DEFAULT '1970-01-01 02:00:00+02'::timestamp with time zone NOT NULL,
    lease_token bigint DEFAULT 0 NOT NULL,
    lease_owner text DEFAULT ''::text NOT NULL,
    lease_class smallint DEFAULT 4 NOT NULL,
    usable_until timestamp with time zone DEFAULT '1970-01-01 02:00:00+02'::timestamp with time zone NOT NULL,
    expires_at timestamp with time zone DEFAULT '1970-01-01 02:00:00+02'::timestamp with time zone NOT NULL,
    last_class smallint DEFAULT 4 NOT NULL,
    requests_admitted bigint DEFAULT 0 NOT NULL,
    requests_rejected bigint DEFAULT 0 NOT NULL,
    sessions_admitted bigint DEFAULT 0 NOT NULL,
    sessions_rejected bigint DEFAULT 0 NOT NULL,
    protocol_calls bigint DEFAULT 0 NOT NULL,
    protocol_messages bigint DEFAULT 0 NOT NULL,
    stream_events bigint DEFAULT 0 NOT NULL,
    CONSTRAINT provider_admission_ports_check CHECK (((cardinality(request_times) <= 5) AND (cardinality(public_times) <= 5) AND (cardinality(ingestion_times) <= 5) AND (cardinality(foreground_times) <= 5))),
    CONSTRAINT provider_admission_ports_last_class_check CHECK (((last_class >= 0) AND (last_class <= 4))),
    CONSTRAINT provider_admission_ports_lease_class_check CHECK (((lease_class >= 0) AND (lease_class <= 4))),
    CONSTRAINT provider_admission_ports_lease_token_check CHECK ((lease_token >= 0)),
    CONSTRAINT provider_admission_ports_network_check CHECK ((network = ANY (ARRAY['mainnet'::text, 'preprod'::text, 'preview'::text]))),
    CONSTRAINT provider_admission_ports_port_id_check CHECK ((port_id ~ '^[a-f0-9]{64}$'::text)),
    CONSTRAINT provider_admission_ports_provider_check CHECK ((provider = ANY (ARRAY['ogmios'::text, 'kupo'::text, 'utxorpc'::text])))
);

CREATE TABLE operations.provider_admission_waiters (
    network text NOT NULL,
    provider text NOT NULL,
    port_id text NOT NULL,
    owner text NOT NULL,
    work_class smallint NOT NULL,
    sequence bigint NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    CONSTRAINT provider_admission_waiters_owner_check CHECK ((owner ~ '^[a-f0-9]{32}$'::text)),
    CONSTRAINT provider_admission_waiters_work_class_check CHECK (((work_class >= 0) AND (work_class <= 4)))
);

ALTER TABLE operations.provider_admission_waiters ALTER COLUMN sequence ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME operations.provider_admission_waiters_sequence_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE operations.provider_session_recoveries (
    network text NOT NULL,
    provider text NOT NULL,
    port_id text NOT NULL,
    token bigint NOT NULL,
    owner text NOT NULL,
    confirmation_sha256 text NOT NULL,
    confirmed_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    confirming_role text NOT NULL,
    CONSTRAINT provider_session_recoveries_confirmation_sha256_check CHECK ((confirmation_sha256 ~ '^[a-f0-9]{64}$'::text))
);

CREATE TABLE operations.provider_session_recovery_attempts (
    episode_id bigint NOT NULL,
    token bigint NOT NULL,
    owner text NOT NULL,
    started_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    finished_at timestamp with time zone,
    outcomes text[] DEFAULT '{}'::text[] NOT NULL,
    CONSTRAINT provider_session_recovery_attempts_outcomes_check CHECK (((cardinality(outcomes) <= 8) AND (outcomes <@ ARRAY['ready'::text, 'throttled'::text, 'transport'::text, 'auth'::text, 'protocol'::text, 'release_failed'::text, 'close_failed'::text, 'abandoned'::text]))),
    CONSTRAINT provider_session_recovery_attempts_owner_check CHECK ((owner ~ '^[a-f0-9]{32}$'::text)),
    CONSTRAINT provider_session_recovery_attempts_token_check CHECK ((token > 0))
);

CREATE TABLE operations.provider_session_recovery_episodes (
    id bigint NOT NULL,
    network text NOT NULL,
    provider text NOT NULL,
    port_id text NOT NULL,
    predecessor_owner text NOT NULL,
    predecessor_token bigint NOT NULL,
    state text NOT NULL,
    attempts bigint DEFAULT 0 NOT NULL,
    candidate_owner text DEFAULT ''::text NOT NULL,
    candidate_token bigint DEFAULT 0 NOT NULL,
    next_retry_at timestamp with time zone DEFAULT '1970-01-01 02:00:00+02'::timestamp with time zone NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    updated_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    escalated_at timestamp with time zone,
    resolved_at timestamp with time zone,
    CONSTRAINT provider_session_recovery_episodes_attempts_check CHECK ((attempts >= 0)),
    CONSTRAINT provider_session_recovery_episodes_candidate_owner_check CHECK (((candidate_owner = ''::text) OR (candidate_owner ~ '^[a-f0-9]{32}$'::text))),
    CONSTRAINT provider_session_recovery_episodes_candidate_token_check CHECK ((candidate_token >= 0)),
    CONSTRAINT provider_session_recovery_episodes_check CHECK (((state = 'resolved'::text) = (resolved_at IS NOT NULL))),
    CONSTRAINT provider_session_recovery_episodes_predecessor_owner_check CHECK ((predecessor_owner ~ '^[a-f0-9]{32}$'::text)),
    CONSTRAINT provider_session_recovery_episodes_predecessor_token_check CHECK ((predecessor_token > 0)),
    CONSTRAINT provider_session_recovery_episodes_provider_check CHECK ((provider = 'ogmios'::text)),
    CONSTRAINT provider_session_recovery_episodes_state_check CHECK ((state = ANY (ARRAY['retrying'::text, 'connecting'::text, 'escalated'::text, 'resolved'::text])))
);

ALTER TABLE operations.provider_session_recovery_episodes ALTER COLUMN id ADD GENERATED ALWAYS AS IDENTITY (
    SEQUENCE NAME operations.provider_session_recovery_episodes_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1
);

CREATE TABLE operations.window_completions (
    window_id text NOT NULL,
    item_key text NOT NULL
);

ALTER TABLE ONLY application.loyalty_credits
    ADD CONSTRAINT loyalty_credits_pkey PRIMARY KEY (program_id, network, body_hash);

ALTER TABLE ONLY application.loyalty_programs
    ADD CONSTRAINT loyalty_programs_id_network_key UNIQUE (id, network);

ALTER TABLE ONLY application.loyalty_programs
    ADD CONSTRAINT loyalty_programs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY application.media
    ADD CONSTRAINT media_pkey PRIMARY KEY (id);

ALTER TABLE ONLY application.request_rate_limits
    ADD CONSTRAINT request_rate_limits_pkey PRIMARY KEY (key);

ALTER TABLE ONLY application.signed_write_receipts
    ADD CONSTRAINT signed_write_receipts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY authorizer.fee_authorizations
    ADD CONSTRAINT fee_authorizations_pkey PRIMARY KEY (network, body_hash);

ALTER TABLE ONLY authorizer.loyalty_candidates
    ADD CONSTRAINT loyalty_candidates_pkey PRIMARY KEY (network, body_hash);

ALTER TABLE ONLY authorizer.loyalty_candidates
    ADD CONSTRAINT loyalty_candidates_quote_id_key UNIQUE (quote_id);

ALTER TABLE ONLY authorizer.loyalty_challenges
    ADD CONSTRAINT loyalty_challenges_pkey PRIMARY KEY (id);

ALTER TABLE ONLY authorizer.loyalty_payment_challenges
    ADD CONSTRAINT loyalty_payment_challenges_pkey PRIMARY KEY (id);

ALTER TABLE ONLY authorizer.loyalty_payment_receipts
    ADD CONSTRAINT loyalty_payment_receipts_network_session_hash_active_paymen_key UNIQUE (network, session_hash, active_payment_address, holding_address);

ALTER TABLE ONLY authorizer.loyalty_payment_receipts
    ADD CONSTRAINT loyalty_payment_receipts_pkey PRIMARY KEY (id);

ALTER TABLE ONLY authorizer.loyalty_quotes
    ADD CONSTRAINT loyalty_quotes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY authorizer.loyalty_sessions
    ADD CONSTRAINT loyalty_sessions_pkey PRIMARY KEY (token_hash);

ALTER TABLE ONLY catalogue.activity_members
    ADD CONSTRAINT activity_members_pkey PRIMARY KEY (chain, activity_id, role, payout_index, unit, policy_id);

ALTER TABLE ONLY catalogue.activity
    ADD CONSTRAINT activity_pkey PRIMARY KEY (chain, id);

ALTER TABLE ONLY catalogue.assets
    ADD CONSTRAINT assets_pkey PRIMARY KEY (chain, unit);

ALTER TABLE ONLY catalogue.chain_history_assets
    ADD CONSTRAINT chain_history_assets_pkey PRIMARY KEY (unit);

ALTER TABLE ONLY catalogue.chain_history_datums
    ADD CONSTRAINT chain_history_datums_pkey PRIMARY KEY (hash);

ALTER TABLE ONLY catalogue.chain_history_outputs
    ADD CONSTRAINT chain_history_outputs_pkey PRIMARY KEY (outref);

ALTER TABLE ONLY catalogue.chain_history_transactions
    ADD CONSTRAINT chain_history_transactions_pkey PRIMARY KEY (transaction_id);

ALTER TABLE ONLY catalogue.collections
    ADD CONSTRAINT collections_pkey PRIMARY KEY (chain, policy_id);

ALTER TABLE ONLY catalogue.listings
    ADD CONSTRAINT listings_pkey PRIMARY KEY (chain, id);

ALTER TABLE ONLY catalogue.market_order_members
    ADD CONSTRAINT market_order_members_pkey PRIMARY KEY (chain, document_kind, document_id, role, payout_index, unit, policy_id);

ALTER TABLE ONLY catalogue.market_volume_totals
    ADD CONSTRAINT market_volume_totals_pkey PRIMARY KEY (chain, policy_id);

ALTER TABLE ONLY catalogue.offers
    ADD CONSTRAINT offers_pkey PRIMARY KEY (chain, id);

ALTER TABLE ONLY catalogue.sale_members
    ADD CONSTRAINT sale_members_pkey PRIMARY KEY (chain, sale_id, unit);

ALTER TABLE ONLY catalogue.sales
    ADD CONSTRAINT sales_pkey PRIMARY KEY (chain, id);

ALTER TABLE ONLY catalogue.spent_market_outputs
    ADD CONSTRAINT spent_market_outputs_pkey PRIMARY KEY (outref);

ALTER TABLE ONLY console_auth.attempts
    ADD CONSTRAINT attempts_pkey PRIMARY KEY (client_hash);

ALTER TABLE ONLY console_auth.sessions
    ADD CONSTRAINT sessions_pkey PRIMARY KEY (token_hash);

ALTER TABLE ONLY console_observe.history
    ADD CONSTRAINT history_pkey PRIMARY KEY (section, sampled_at);

ALTER TABLE ONLY console_observe.snapshots
    ADD CONSTRAINT snapshots_pkey PRIMARY KEY (section);

ALTER TABLE ONLY console_observe.sql_observer
    ADD CONSTRAINT sql_observer_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY operations.accepted_unavailable_datums
    ADD CONSTRAINT accepted_unavailable_datums_pkey PRIMARY KEY (outref);

ALTER TABLE ONLY operations.block_cursors
    ADD CONSTRAINT block_cursors_pkey PRIMARY KEY (chain);

ALTER TABLE ONLY operations.blockfrost_budget
    ADD CONSTRAINT blockfrost_budget_pkey PRIMARY KEY (network);

ALTER TABLE ONLY operations.chain_history_cursor
    ADD CONSTRAINT chain_history_cursor_pkey PRIMARY KEY (chain);

ALTER TABLE ONLY operations.chain_metadata_repair
    ADD CONSTRAINT chain_metadata_repair_pkey PRIMARY KEY (chain);

ALTER TABLE ONLY operations.datum_lookup_state
    ADD CONSTRAINT datum_lookup_state_pkey PRIMARY KEY (hash);

ALTER TABLE ONLY operations.discover_addresses
    ADD CONSTRAINT discover_addresses_pkey PRIMARY KEY (chain, address);

ALTER TABLE ONLY operations.evidence_archive_backup_manifests
    ADD CONSTRAINT evidence_archive_backup_manifests_pkey PRIMARY KEY (backup_id, manifest_sha256);

ALTER TABLE ONLY operations.evidence_archive_backups
    ADD CONSTRAINT evidence_archive_backups_pkey PRIMARY KEY (id);

ALTER TABLE ONLY operations.evidence_archive_batches
    ADD CONSTRAINT evidence_archive_batches_pkey PRIMARY KEY (id);

ALTER TABLE ONLY operations.evidence_archive_dependencies
    ADD CONSTRAINT evidence_archive_dependencies_pkey PRIMARY KEY (parent_id, child_id);

ALTER TABLE ONLY operations.evidence_archive_guard
    ADD CONSTRAINT evidence_archive_guard_pkey PRIMARY KEY (id);

ALTER TABLE ONLY operations.evidence_archive_manifests
    ADD CONSTRAINT evidence_archive_manifests_pkey PRIMARY KEY (sha256);

ALTER TABLE ONLY operations.evidence_archive_observations
    ADD CONSTRAINT evidence_archive_observations_pkey PRIMARY KEY (record_id, observation_sha256);

ALTER TABLE ONLY operations.evidence_archive_outbox
    ADD CONSTRAINT evidence_archive_outbox_pkey PRIMARY KEY (record_id);

ALTER TABLE ONLY operations.evidence_archive_pins
    ADD CONSTRAINT evidence_archive_pins_pkey PRIMARY KEY (owner_kind, owner_id, record_id);

ALTER TABLE ONLY operations.evidence_archive_progress
    ADD CONSTRAINT evidence_archive_progress_pkey PRIMARY KEY (name);

ALTER TABLE ONLY operations.evidence_archive_records
    ADD CONSTRAINT evidence_archive_records_legacy_datum_hash_key UNIQUE (legacy_datum_hash);

ALTER TABLE ONLY operations.evidence_archive_records
    ADD CONSTRAINT evidence_archive_records_network_kind_hash_key UNIQUE (network, kind, hash);

ALTER TABLE ONLY operations.evidence_archive_records
    ADD CONSTRAINT evidence_archive_records_pkey PRIMARY KEY (id);

ALTER TABLE ONLY operations.evidence_archive_restore_proofs
    ADD CONSTRAINT evidence_archive_restore_proofs_pkey PRIMARY KEY (backup_id, manifest_sha256);

ALTER TABLE ONLY operations.evidence_archive_selection
    ADD CONSTRAINT evidence_archive_selection_pkey PRIMARY KEY (name);

ALTER TABLE ONLY operations.home_rollups
    ADD CONSTRAINT home_rollups_pkey PRIMARY KEY (scope);

ALTER TABLE ONLY operations.index_cursors
    ADD CONSTRAINT index_cursors_pkey PRIMARY KEY (chain);

ALTER TABLE ONLY operations.index_sync_failures
    ADD CONSTRAINT index_sync_failures_pkey PRIMARY KEY (id);

ALTER TABLE ONLY operations.indexer_jobs
    ADD CONSTRAINT indexer_jobs_pkey PRIMARY KEY (id);

ALTER TABLE ONLY operations.market_resync_windows
    ADD CONSTRAINT market_resync_windows_pkey PRIMARY KEY (chain, address, policy_id);

ALTER TABLE ONLY operations.mint_discover
    ADD CONSTRAINT mint_discover_pkey PRIMARY KEY (chain);

ALTER TABLE ONLY operations.operator_archive_readers
    ADD CONSTRAINT operator_archive_readers_pkey PRIMARY KEY (owner);

ALTER TABLE ONLY operations.pipeline_runs
    ADD CONSTRAINT pipeline_runs_pkey PRIMARY KEY (chain, pipeline);

ALTER TABLE ONLY operations.platform_change_fence
    ADD CONSTRAINT platform_change_fence_pkey PRIMARY KEY (singleton);

ALTER TABLE ONLY operations.platform_change_recoveries
    ADD CONSTRAINT platform_change_recoveries_pkey PRIMARY KEY (id);

ALTER TABLE ONLY operations.policy_shards
    ADD CONSTRAINT policy_shards_pkey PRIMARY KEY (chain, shard);

ALTER TABLE ONLY operations.provider_admission_ports
    ADD CONSTRAINT provider_admission_ports_pkey PRIMARY KEY (network, provider, port_id);

ALTER TABLE ONLY operations.provider_admission_ports
    ADD CONSTRAINT provider_admission_ports_provider_port_id_key UNIQUE (provider, port_id);

ALTER TABLE ONLY operations.provider_admission_waiters
    ADD CONSTRAINT provider_admission_waiters_pkey PRIMARY KEY (network, provider, port_id, owner);

ALTER TABLE ONLY operations.provider_session_recoveries
    ADD CONSTRAINT provider_session_recoveries_pkey PRIMARY KEY (network, provider, port_id, token);

ALTER TABLE ONLY operations.provider_session_recovery_attempts
    ADD CONSTRAINT provider_session_recovery_attempts_pkey PRIMARY KEY (episode_id, token);

ALTER TABLE ONLY operations.provider_session_recovery_episodes
    ADD CONSTRAINT provider_session_recovery_episodes_pkey PRIMARY KEY (id);

ALTER TABLE ONLY operations.queue_failures
    ADD CONSTRAINT queue_failures_pkey PRIMARY KEY (job_id);

ALTER TABLE ONLY operations.window_completions
    ADD CONSTRAINT window_completions_pkey PRIMARY KEY (window_id, item_key);

ALTER TABLE ONLY operations.work_windows
    ADD CONSTRAINT work_windows_pkey PRIMARY KEY (id);

ALTER TABLE ONLY operations.worker_leases
    ADD CONSTRAINT worker_leases_pkey PRIMARY KEY (name);

ALTER TABLE ONLY operations.worker_processes
    ADD CONSTRAINT worker_processes_pkey PRIMARY KEY (process_id);

CREATE INDEX loyalty_credits_actor ON application.loyalty_credits USING btree (program_id, actor);

CREATE UNIQUE INDEX loyalty_one_enabled_program ON application.loyalty_programs USING btree (network) WHERE enabled;

CREATE UNIQUE INDEX media_content_identity ON application.media USING btree (split_part(object_key, '/'::text, 2), split_part(object_key, '/'::text, 3), content_hash);

CREATE INDEX rate_limits_expiry ON application.request_rate_limits USING btree (window_start);

CREATE INDEX signed_write_receipts_expiry ON application.signed_write_receipts USING btree (created_at);

CREATE UNIQUE INDEX fee_authorizations_quote ON authorizer.fee_authorizations USING btree (quote_id);

CREATE INDEX loyalty_candidates_actor ON authorizer.loyalty_candidates USING btree (program_id, actor, status);

CREATE INDEX loyalty_challenges_expiry ON authorizer.loyalty_challenges USING btree (expires_at);

CREATE INDEX loyalty_payment_challenges_expiry ON authorizer.loyalty_payment_challenges USING btree (expires_at);

CREATE INDEX loyalty_payment_receipts_expiry ON authorizer.loyalty_payment_receipts USING btree (expires_at);

CREATE INDEX loyalty_quotes_expiry ON authorizer.loyalty_quotes USING btree (expires_at);

CREATE INDEX loyalty_sessions_expiry ON authorizer.loyalty_sessions USING btree (expires_at);

CREATE INDEX activity_accepted_tx ON catalogue.activity USING btree (chain, COALESCE((body ->> 'txHash'::text), ''::text), COALESCE(unit, ''::text)) WHERE (kind = 'accept'::text);

CREATE INDEX activity_chain_at ON catalogue.activity USING btree (chain, at_ms DESC);

CREATE INDEX activity_members_policy ON catalogue.activity_members USING btree (chain, policy_id, activity_id);

CREATE INDEX activity_members_unit ON catalogue.activity_members USING btree (chain, unit, activity_id);

CREATE INDEX activity_page_order ON catalogue.activity USING btree (chain, at_ms DESC, id);

CREATE INDEX activity_policy_at ON catalogue.activity USING btree (chain, policy_id, at_ms DESC);

CREATE INDEX activity_suppression ON catalogue.activity USING gin (((body -> 'suppressListingIds'::text)));

CREATE INDEX activity_unit_at ON catalogue.activity USING btree (chain, unit, at_ms DESC, id);

CREATE INDEX assets_policy_fetched ON catalogue.assets USING btree (chain, policy_id, fetched_at DESC);

CREATE INDEX assets_search_name ON catalogue.assets USING gin (name public.gin_trgm_ops) WHERE ((chain = 'cardano'::text) AND (quantity = '1'::text));

CREATE INDEX assets_search_unit ON catalogue.assets USING gin (unit public.gin_trgm_ops) WHERE ((chain = 'cardano'::text) AND (quantity = '1'::text));

CREATE INDEX assets_unit_prefix ON catalogue.assets USING btree (chain, unit);

CREATE INDEX chain_history_address_created ON catalogue.chain_history_outputs USING btree (address, created_slot, outref);

CREATE INDEX chain_history_address_spent ON catalogue.chain_history_outputs USING btree (address, spent_slot, outref) WHERE (spent_slot IS NOT NULL);

CREATE INDEX chain_history_datum_hash ON catalogue.chain_history_outputs USING btree (((body ->> 'datum_hash'::text)));

CREATE INDEX chain_history_live_units ON catalogue.chain_history_outputs USING gin (units) WHERE (spent_slot IS NULL);

CREATE INDEX chain_history_policy_units ON catalogue.chain_history_assets USING btree (policy_id, unit);

CREATE INDEX collections_complete_with_errors ON catalogue.collections USING btree (chain) WHERE ((assets_complete = true) AND (catalog_retryable_errors > 0));

CREATE INDEX collections_indexed_assets ON catalogue.collections USING btree (chain, policy_id) WHERE (on_chain_asset_count > 0);

CREATE INDEX collections_needing_sync ON catalogue.collections USING btree (chain, policy_id) WHERE (assets_complete = false);

CREATE INDEX collections_parked_gaps ON catalogue.collections USING btree (chain, policy_id) WHERE (catalog_gap_parked = true);

CREATE INDEX collections_search_policy ON catalogue.collections USING gin (policy_id public.gin_trgm_ops) WHERE ((chain = 'cardano'::text) AND (COALESCE(nft_count, 0) > 0));

CREATE INDEX collections_search_title ON catalogue.collections USING gin (title public.gin_trgm_ops) WHERE ((chain = 'cardano'::text) AND (COALESCE(nft_count, 0) > 0));

CREATE INDEX evidence_archive_history_references ON catalogue.chain_history_transactions USING gin (reference_inputs jsonb_path_ops) WHERE (reference_inputs IS NOT NULL);

CREATE INDEX evidence_archive_source_transactions ON catalogue.chain_history_outputs USING btree (transaction_id);

CREATE INDEX listings_chain_listed ON catalogue.listings USING btree (chain, listed_at_ms DESC);

CREATE INDEX listings_chain_run ON catalogue.listings USING btree (chain, run_id);

CREATE INDEX listings_chain_unit ON catalogue.listings USING btree (chain, unit);

CREATE INDEX listings_market_owner_key ON catalogue.listings USING btree (((body ->> 'marketOwnerKey'::text)), listed_at_ms DESC, id) WHERE ((chain = 'cardano'::text) AND (body ? 'marketOwnerKey'::text));

CREATE INDEX listings_needs_meta ON catalogue.listings USING btree (chain, listed_at_ms DESC) WHERE (needs_meta = true);

CREATE INDEX listings_page_order ON catalogue.listings USING btree (chain, listed_at_ms DESC, id) WHERE ((seller <> ''::text) AND (price_num > (0)::numeric) AND (price_num = trunc(price_num)) AND (price_num <> ALL (ARRAY['NaN'::numeric, 'Infinity'::numeric, '-Infinity'::numeric])));

CREATE INDEX listings_policy_listed ON catalogue.listings USING btree (chain, collection_policy_id, listed_at_ms DESC);

CREATE INDEX listings_policy_price ON catalogue.listings USING btree (chain, collection_policy_id, price_num);

CREATE INDEX listings_seller_listed ON catalogue.listings USING btree (seller, listed_at_ms DESC);

CREATE INDEX listings_stake_listed ON catalogue.listings USING btree (seller_stake, listed_at_ms DESC) WHERE (seller_stake IS NOT NULL);

CREATE INDEX market_order_members_identity ON catalogue.market_order_members USING btree (chain, order_id);

CREATE INDEX market_order_members_policy ON catalogue.market_order_members USING btree (chain, policy_id, document_kind, document_id);

CREATE INDEX market_order_members_unit ON catalogue.market_order_members USING btree (chain, unit, document_kind, document_id);

CREATE INDEX offers_best_amount ON catalogue.offers USING btree (chain, policy_id, ((amount_lovelace)::numeric) DESC) WHERE (amount_lovelace ~ '^[0-9]+$'::text);

CREATE INDEX offers_chain_kind ON catalogue.offers USING btree (chain, kind);

CREATE INDEX offers_chain_policy ON catalogue.offers USING btree (chain, policy_id);

CREATE INDEX offers_chain_run ON catalogue.offers USING btree (chain, run_id);

CREATE INDEX offers_chain_unit ON catalogue.offers USING btree (chain, unit);

CREATE INDEX offers_created_slot ON catalogue.offers USING btree (chain, (((body ->> 'createdAtSlot'::text))::bigint) DESC, id DESC);

CREATE INDEX offers_created_slot_present ON catalogue.offers USING btree (chain, (((body ->> 'createdAtSlot'::text))::bigint) DESC NULLS LAST, id DESC);

CREATE INDEX offers_wallet_owner_address ON catalogue.offers USING btree (((body ->> 'offeror'::text)), id) WHERE (chain = 'cardano'::text);

CREATE INDEX offers_wallet_owner_key ON catalogue.offers USING btree ((((body -> 'marketOrder'::text) ->> 'makerAuthority'::text)), id) WHERE ((chain = 'cardano'::text) AND (body ? 'marketOrder'::text));

CREATE INDEX sale_members_policy ON catalogue.sale_members USING btree (chain, policy_id, sale_id);

CREATE INDEX sale_members_unit ON catalogue.sale_members USING btree (chain, unit, sale_id);

CREATE INDEX sales_chain_sold ON catalogue.sales USING btree (chain, sold_at_ms DESC);

CREATE INDEX sales_page_order ON catalogue.sales USING btree (chain, sold_at_ms DESC, id);

CREATE INDEX sales_policy_sold ON catalogue.sales USING btree (chain, collection_policy_id, sold_at_ms DESC);

CREATE INDEX sales_unit_sold ON catalogue.sales USING btree (chain, unit, sold_at_ms DESC);

CREATE INDEX console_attempts_expiry ON console_auth.attempts USING btree (window_start);

CREATE INDEX console_sessions_expiry ON console_auth.sessions USING btree (expires_at);

CREATE INDEX history_sampled_at_idx ON console_observe.history USING btree (sampled_at);

CREATE INDEX accepted_unavailable_datums_hash ON operations.accepted_unavailable_datums USING btree (datum_hash);

CREATE INDEX console_archive_batches_observed ON operations.evidence_archive_batches USING btree (created_at DESC, id);

CREATE INDEX console_jobs_address ON operations.indexer_jobs USING btree ((
CASE
    WHEN ((payload ->> 'address'::text) ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text) THEN (payload ->> 'address'::text)
    ELSE NULL::text
END));

CREATE INDEX console_jobs_address_key ON operations.indexer_jobs USING btree ((
CASE
    WHEN ((payload ->> 'address'::text) ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text) THEN (payload ->> 'address'::text)
    ELSE NULL::text
END), ((id)::text));

CREATE INDEX console_jobs_datum ON operations.indexer_jobs USING btree (COALESCE(waiting_datum_hash,
CASE
    WHEN (((payload -> 'match'::text) ->> 'datum_hash'::text) ~ '^[0-9a-f]{64}$'::text) THEN ((payload -> 'match'::text) ->> 'datum_hash'::text)
    ELSE NULL::text
END));

CREATE INDEX console_jobs_history_key ON operations.indexer_jobs USING btree (((payload ->> 'kind'::text)), ((id)::text)) WHERE ((payload ->> 'kind'::text) = ANY (ARRAY['chain-discover'::text, 'chain-metadata-repair'::text]));

CREATE INDEX console_jobs_id_text ON operations.indexer_jobs USING btree (((id)::text));

CREATE INDEX console_jobs_policy ON operations.indexer_jobs USING btree ((
CASE
    WHEN ((payload ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text) THEN (payload ->> 'policy'::text)
    ELSE NULL::text
END));

CREATE INDEX console_jobs_waiting_datum ON operations.indexer_jobs USING btree (waiting_datum_hash) WHERE ((finished_at IS NULL) AND (waiting_datum_hash IS NOT NULL));

CREATE INDEX console_jobs_window ON operations.indexer_jobs USING btree ((
CASE
    WHEN ((length((payload ->> 'window'::text)) >= 1) AND (length((payload ->> 'window'::text)) <= 512)) THEN (payload ->> 'window'::text)
    ELSE NULL::text
END));

CREATE INDEX console_provider_deferred_jobs ON operations.indexer_jobs USING btree (run_at, id) WHERE ((finished_at IS NULL) AND (last_error = 'provider temporarily unavailable; retry scheduled'::text));

CREATE INDEX console_provider_recovery_recent ON operations.provider_session_recovery_episodes USING btree (((resolved_at IS NULL)) DESC, updated_at DESC, id DESC);

CREATE INDEX console_windows_address ON operations.work_windows USING btree ((
CASE
    WHEN ((pipeline = 'market'::text) AND (entity_key ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text)) THEN entity_key
    ELSE NULL::text
END), id);

CREATE INDEX console_windows_market_stream_key ON operations.work_windows USING btree (entity_key, ((
CASE
    WHEN ((body ->> 'stream'::text) = ANY (ARRAY['created'::text, 'spent'::text])) THEN (body ->> 'stream'::text)
    ELSE NULL::text
END || COALESCE((':'::text ||
CASE
    WHEN ((pipeline = 'chain'::text) AND (entity_key ~ '^[0-9a-f]{56}$'::text)) THEN entity_key
    WHEN ((body ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text) THEN (body ->> 'policy'::text)
    ELSE NULL::text
END), ''::text))), id) WHERE ((pipeline = 'market'::text) AND (entity_key ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text) AND ((length(id) >= 1) AND (length(id) <= 512)));

CREATE INDEX console_windows_policy ON operations.work_windows USING btree ((
CASE
    WHEN ((pipeline = 'chain'::text) AND (entity_key ~ '^[0-9a-f]{56}$'::text)) THEN entity_key
    WHEN ((body ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text) THEN (body ->> 'policy'::text)
    ELSE NULL::text
END), id);

CREATE INDEX evidence_archive_batch_recovery ON operations.evidence_archive_batches USING btree (created_at, id) WHERE (state <> 'verified'::text);

CREATE INDEX evidence_archive_dependency_children ON operations.evidence_archive_dependencies USING btree (child_id, parent_id);

CREATE INDEX evidence_archive_observation_transaction ON operations.evidence_archive_observations USING btree (((context ->> 'transactionId'::text)), record_id);

CREATE INDEX evidence_archive_outbox_pending ON operations.evidence_archive_outbox USING btree (record_id) WHERE (state = 'pending'::text);

CREATE INDEX evidence_archive_record_transaction ON operations.evidence_archive_records USING btree (network, ((context ->> 'transactionId'::text)));

CREATE INDEX evidence_archive_retention ON operations.evidence_archive_records USING btree (id) WHERE ((hot_payload IS NOT NULL) AND (manifest_sha256 IS NOT NULL));

CREATE INDEX failures_resolved_history ON operations.queue_failures USING btree (queue, resolved_at, job_id) WHERE (resolved_at IS NOT NULL);

CREATE INDEX failures_unresolved_window ON operations.queue_failures USING btree (((payload ->> 'window'::text))) WHERE (resolved_at IS NULL);

CREATE INDEX indexer_jobs_datum_repair_hash ON operations.indexer_jobs USING btree ((((payload -> 'match'::text) ->> 'datum_hash'::text)), run_at) WHERE ((queue = 'market-indexer-item'::text) AND (finished_at IS NULL));

CREATE INDEX indexer_jobs_datum_repair_history ON operations.indexer_jobs USING btree (idempotency_key, created_at DESC) WHERE ((queue = 'market-indexer-item'::text) AND (idempotency_key ~~ 'market-datum:%'::text));

CREATE INDEX indexer_jobs_detail_retention ON operations.indexer_jobs USING btree (queue, finished_at, id) WHERE ((finished_at IS NOT NULL) AND (detail_pruned_at IS NULL));

CREATE INDEX indexer_jobs_final_claims ON operations.indexer_jobs USING btree (queue, locked_until) WHERE ((finished_at IS NULL) AND (attempts >= max_attempts));

CREATE UNIQUE INDEX indexer_jobs_idempotency ON operations.indexer_jobs USING btree (idempotency_key) WHERE ((idempotency_key IS NOT NULL) AND (finished_at IS NULL));

CREATE INDEX indexer_jobs_ready ON operations.indexer_jobs USING btree (queue, run_at, id) WHERE (finished_at IS NULL);

CREATE INDEX indexer_jobs_waiting_datum_hash ON operations.indexer_jobs USING btree (waiting_datum_hash, run_at) WHERE ((queue = 'market-indexer-item'::text) AND (finished_at IS NULL) AND (waiting_datum_hash IS NOT NULL));

CREATE INDEX jobs_active_window ON operations.indexer_jobs USING btree (((payload ->> 'window'::text))) WHERE (finished_at IS NULL);

CREATE INDEX jobs_finished_history ON operations.indexer_jobs USING btree (queue, finished_at, id) WHERE (finished_at IS NOT NULL);

CREATE UNIQUE INDEX provider_session_recovery_one_open ON operations.provider_session_recovery_episodes USING btree (network, provider, port_id) WHERE (resolved_at IS NULL);

CREATE INDEX provider_session_recovery_retention ON operations.provider_session_recovery_episodes USING btree (resolved_at, id) WHERE (resolved_at IS NOT NULL);

CREATE INDEX queue_failures_detail_retention ON operations.queue_failures USING btree (queue, resolved_at, job_id) WHERE ((resolved_at IS NOT NULL) AND (detail_pruned_at IS NULL));

CREATE INDEX queue_failures_pending ON operations.queue_failures USING btree (queue, failed_at) WHERE ((resolved_at IS NULL) AND (parked_at IS NULL));

CREATE INDEX sync_failures_entity ON operations.index_sync_failures USING btree (chain, pipeline, retryable, entity_type, last_failed_at);

CREATE INDEX sync_failures_gap_retry ON operations.index_sync_failures USING btree (last_failed_at) WHERE ((chain = 'cardano'::text) AND (pipeline = 'chain'::text) AND retryable AND (resolved_at IS NULL) AND (attempts < 24));

CREATE INDEX sync_failures_market_datum_hash ON operations.index_sync_failures USING btree (((body ->> 'datumHash'::text)), last_failed_at) WHERE ((chain = 'cardano'::text) AND (pipeline = 'market'::text) AND (entity_type = 'market_datum'::text) AND retryable AND (resolved_at IS NULL));

CREATE INDEX sync_failures_open_policy ON operations.index_sync_failures USING btree (chain, policy_id) WHERE (retryable AND (resolved_at IS NULL));

CREATE INDEX sync_failures_policy ON operations.index_sync_failures USING btree (chain, pipeline, entity_type, policy_id, retryable);

CREATE INDEX sync_failures_retry ON operations.index_sync_failures USING btree (chain, pipeline, retryable, last_failed_at);

CREATE INDEX sync_failures_shard ON operations.index_sync_failures USING btree (chain, pipeline, retryable, entity_type, policy_shard, last_failed_at);

CREATE INDEX sync_failures_venue ON operations.index_sync_failures USING btree (chain, pipeline, venue_address, retryable);

CREATE INDEX windows_completed_history ON operations.work_windows USING btree (pipeline, completed_at, id) WHERE ((completed_at IS NOT NULL) AND (pending = 0));

CREATE INDEX work_windows_detail_retention ON operations.work_windows USING btree (pipeline, completed_at, id) WHERE ((completed_at IS NOT NULL) AND (detail_pruned_at IS NULL));

CREATE INDEX work_windows_open_entity ON operations.work_windows USING btree (pipeline, entity_key, epoch) WHERE (completed_at IS NULL);

CREATE INDEX work_windows_open_market_policy ON operations.work_windows USING btree (((body ->> 'policy'::text)), epoch) WHERE ((pipeline = 'market'::text) AND (completed_at IS NULL));

CREATE INDEX worker_processes_observed ON operations.worker_processes USING btree (observed_at, process_id);

CREATE STATISTICS operations.console_jobs_stream_selectivity (dependencies, mcv) ON (CASE WHEN (payload ->> 'address'::text) ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text THEN payload ->> 'address'::text ELSE NULL::text END), (CASE WHEN (payload ->> 'kind'::text) = ANY (ARRAY['chain-start'::text, 'chain-discover'::text, 'chain-metadata-repair'::text, 'policy-window'::text, 'sync-asset'::text, 'market-start'::text, 'market-window'::text, 'scan-output'::text, 'spend-tx'::text, 'sync-market-policy'::text]) THEN payload ->> 'kind'::text ELSE 'other'::text END), (CASE WHEN (payload ->> 'stream'::text) = ANY (ARRAY['created'::text, 'spent'::text]) THEN payload ->> 'stream'::text ELSE NULL::text END || COALESCE(':'::text || CASE WHEN (payload ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text THEN payload ->> 'policy'::text ELSE NULL::text END, ''::text)) FROM operations.indexer_jobs;

CREATE STATISTICS operations.console_windows_stream_selectivity (dependencies, mcv) ON (CASE WHEN pipeline = 'market'::text AND entity_key ~ '^addr(_test)?1[0-9a-z]{20,200}$'::text THEN entity_key ELSE NULL::text END), (CASE WHEN (body ->> 'stream'::text) = ANY (ARRAY['created'::text, 'spent'::text]) THEN body ->> 'stream'::text ELSE NULL::text END || COALESCE(':'::text || CASE WHEN pipeline = 'chain'::text AND entity_key ~ '^[0-9a-f]{56}$'::text THEN entity_key WHEN (body ->> 'policy'::text) ~ '^[0-9a-f]{56}$'::text THEN body ->> 'policy'::text ELSE NULL::text END, ''::text)) FROM operations.work_windows;

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON authorizer.fee_authorizations FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON authorizer.loyalty_candidates FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON authorizer.loyalty_quotes FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER activity_members_row AFTER INSERT OR DELETE OR UPDATE ON catalogue.activity FOR EACH ROW EXECUTE FUNCTION catalogue.maintain_activity_members();

CREATE TRIGGER activity_members_truncate AFTER TRUNCATE ON catalogue.activity FOR EACH STATEMENT EXECUTE FUNCTION catalogue.maintain_activity_members();

CREATE TRIGGER evidence_archive_datum_hot_mirror BEFORE INSERT OR UPDATE OF cbor, archive_record_id ON catalogue.chain_history_datums FOR EACH ROW EXECUTE FUNCTION operations.evidence_archive_datum_hot_mirror();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON catalogue.chain_history_datums FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON catalogue.chain_history_outputs FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON catalogue.chain_history_transactions FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON catalogue.listings FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON catalogue.offers FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER listings_members_row AFTER INSERT OR DELETE OR UPDATE ON catalogue.listings FOR EACH ROW EXECUTE FUNCTION catalogue.maintain_market_order_members();

CREATE TRIGGER listings_members_truncate AFTER TRUNCATE ON catalogue.listings FOR EACH STATEMENT EXECUTE FUNCTION catalogue.maintain_market_order_members();

CREATE TRIGGER offers_members_row AFTER INSERT OR DELETE OR UPDATE ON catalogue.offers FOR EACH ROW EXECUTE FUNCTION catalogue.maintain_market_order_members();

CREATE TRIGGER offers_members_truncate AFTER TRUNCATE ON catalogue.offers FOR EACH STATEMENT EXECUTE FUNCTION catalogue.maintain_market_order_members();

CREATE TRIGGER sales_members_row AFTER INSERT OR DELETE OR UPDATE ON catalogue.sales FOR EACH ROW EXECUTE FUNCTION catalogue.maintain_sale_members();

CREATE TRIGGER sales_members_truncate AFTER TRUNCATE ON catalogue.sales FOR EACH STATEMENT EXECUTE FUNCTION catalogue.maintain_sale_members();

CREATE TRIGGER sales_volume_row AFTER INSERT OR DELETE OR UPDATE ON catalogue.sales FOR EACH ROW EXECUTE FUNCTION catalogue.maintain_market_volume();

CREATE TRIGGER sales_volume_truncate AFTER TRUNCATE ON catalogue.sales FOR EACH STATEMENT EXECUTE FUNCTION catalogue.maintain_market_volume();

CREATE TRIGGER evidence_archive_backup_immutable BEFORE DELETE OR UPDATE ON operations.evidence_archive_backups FOR EACH ROW EXECUTE FUNCTION operations.evidence_archive_manifest_immutable();

CREATE TRIGGER evidence_archive_coverage_immutable BEFORE DELETE OR UPDATE ON operations.evidence_archive_backup_manifests FOR EACH ROW EXECUTE FUNCTION operations.evidence_archive_manifest_immutable();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON operations.chain_metadata_repair FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON operations.evidence_archive_backup_manifests FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON operations.evidence_archive_backups FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON operations.evidence_archive_dependencies FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON operations.evidence_archive_observations FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON operations.evidence_archive_pins FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON operations.evidence_archive_records FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON operations.index_sync_failures FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON operations.indexer_jobs FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR DELETE OR UPDATE ON operations.queue_failures FOR EACH STATEMENT EXECUTE FUNCTION operations.evidence_archive_write_guard();

CREATE TRIGGER evidence_archive_manifest_immutable BEFORE DELETE OR UPDATE ON operations.evidence_archive_manifests FOR EACH ROW EXECUTE FUNCTION operations.evidence_archive_manifest_immutable();

CREATE TRIGGER evidence_archive_observation_immutable BEFORE DELETE OR UPDATE ON operations.evidence_archive_observations FOR EACH ROW EXECUTE FUNCTION operations.evidence_archive_manifest_immutable();

CREATE TRIGGER evidence_archive_record_immutable BEFORE UPDATE ON operations.evidence_archive_records FOR EACH ROW EXECUTE FUNCTION operations.evidence_archive_record_immutable();

CREATE TRIGGER evidence_archive_restore_immutable BEFORE DELETE OR UPDATE ON operations.evidence_archive_restore_proofs FOR EACH ROW EXECUTE FUNCTION operations.evidence_archive_manifest_immutable();

ALTER TABLE ONLY application.loyalty_credits
    ADD CONSTRAINT loyalty_credits_network_body_hash_fkey FOREIGN KEY (network, body_hash) REFERENCES authorizer.loyalty_candidates(network, body_hash);

ALTER TABLE ONLY application.loyalty_credits
    ADD CONSTRAINT loyalty_credits_program_id_fkey FOREIGN KEY (program_id) REFERENCES application.loyalty_programs(id);

ALTER TABLE ONLY authorizer.fee_authorizations
    ADD CONSTRAINT fee_authorizations_quote_id_fkey FOREIGN KEY (quote_id) REFERENCES authorizer.loyalty_quotes(id);

ALTER TABLE ONLY authorizer.loyalty_candidates
    ADD CONSTRAINT loyalty_candidates_program_id_fkey FOREIGN KEY (program_id) REFERENCES application.loyalty_programs(id);

ALTER TABLE ONLY authorizer.loyalty_candidates
    ADD CONSTRAINT loyalty_candidates_quote_id_fkey FOREIGN KEY (quote_id) REFERENCES authorizer.loyalty_quotes(id);

ALTER TABLE ONLY authorizer.loyalty_payment_challenges
    ADD CONSTRAINT loyalty_payment_challenges_session_hash_fkey FOREIGN KEY (session_hash) REFERENCES authorizer.loyalty_sessions(token_hash);

ALTER TABLE ONLY authorizer.loyalty_payment_receipts
    ADD CONSTRAINT loyalty_payment_receipts_session_hash_fkey FOREIGN KEY (session_hash) REFERENCES authorizer.loyalty_sessions(token_hash);

ALTER TABLE ONLY authorizer.loyalty_quotes
    ADD CONSTRAINT loyalty_quotes_program_id_fkey FOREIGN KEY (program_id) REFERENCES application.loyalty_programs(id);

ALTER TABLE ONLY catalogue.chain_history_datums
    ADD CONSTRAINT chain_history_datums_archive_record_id_fkey FOREIGN KEY (archive_record_id) REFERENCES operations.evidence_archive_records(id);

ALTER TABLE ONLY operations.evidence_archive_backup_manifests
    ADD CONSTRAINT evidence_archive_backup_manifests_backup_id_fkey FOREIGN KEY (backup_id) REFERENCES operations.evidence_archive_backups(id);

ALTER TABLE ONLY operations.evidence_archive_backup_manifests
    ADD CONSTRAINT evidence_archive_backup_manifests_manifest_sha256_fkey FOREIGN KEY (manifest_sha256) REFERENCES operations.evidence_archive_manifests(sha256);

ALTER TABLE ONLY operations.evidence_archive_dependencies
    ADD CONSTRAINT evidence_archive_dependencies_child_id_fkey FOREIGN KEY (child_id) REFERENCES operations.evidence_archive_records(id);

ALTER TABLE ONLY operations.evidence_archive_dependencies
    ADD CONSTRAINT evidence_archive_dependencies_parent_id_fkey FOREIGN KEY (parent_id) REFERENCES operations.evidence_archive_records(id);

ALTER TABLE ONLY operations.evidence_archive_observations
    ADD CONSTRAINT evidence_archive_observations_record_id_fkey FOREIGN KEY (record_id) REFERENCES operations.evidence_archive_records(id);

ALTER TABLE ONLY operations.evidence_archive_outbox
    ADD CONSTRAINT evidence_archive_outbox_batch_id_fkey FOREIGN KEY (batch_id) REFERENCES operations.evidence_archive_batches(id);

ALTER TABLE ONLY operations.evidence_archive_outbox
    ADD CONSTRAINT evidence_archive_outbox_record_id_fkey FOREIGN KEY (record_id) REFERENCES operations.evidence_archive_records(id);

ALTER TABLE ONLY operations.evidence_archive_pins
    ADD CONSTRAINT evidence_archive_pins_record_id_fkey FOREIGN KEY (record_id) REFERENCES operations.evidence_archive_records(id);

ALTER TABLE ONLY operations.evidence_archive_records
    ADD CONSTRAINT evidence_archive_records_manifest_sha256_fkey FOREIGN KEY (manifest_sha256) REFERENCES operations.evidence_archive_manifests(sha256);

ALTER TABLE ONLY operations.evidence_archive_restore_proofs
    ADD CONSTRAINT evidence_archive_restore_proofs_backup_id_manifest_sha256_fkey FOREIGN KEY (backup_id, manifest_sha256) REFERENCES operations.evidence_archive_backup_manifests(backup_id, manifest_sha256);

ALTER TABLE ONLY operations.provider_admission_waiters
    ADD CONSTRAINT provider_admission_waiters_network_provider_port_id_fkey FOREIGN KEY (network, provider, port_id) REFERENCES operations.provider_admission_ports(network, provider, port_id);

ALTER TABLE ONLY operations.provider_session_recoveries
    ADD CONSTRAINT provider_session_recoveries_network_provider_port_id_fkey FOREIGN KEY (network, provider, port_id) REFERENCES operations.provider_admission_ports(network, provider, port_id);

ALTER TABLE ONLY operations.provider_session_recovery_attempts
    ADD CONSTRAINT provider_session_recovery_attempts_episode_id_fkey FOREIGN KEY (episode_id) REFERENCES operations.provider_session_recovery_episodes(id) ON DELETE CASCADE;

ALTER TABLE ONLY operations.provider_session_recovery_episodes
    ADD CONSTRAINT provider_session_recovery_episode_network_provider_port_id_fkey FOREIGN KEY (network, provider, port_id) REFERENCES operations.provider_admission_ports(network, provider, port_id);

ALTER TABLE ONLY operations.queue_failures
    ADD CONSTRAINT queue_failures_job_id_fkey FOREIGN KEY (job_id) REFERENCES operations.indexer_jobs(id);

ALTER TABLE ONLY operations.window_completions
    ADD CONSTRAINT window_completions_window_id_fkey FOREIGN KEY (window_id) REFERENCES operations.work_windows(id);

-- Fresh identity has its own ledger, never schema_migrations.
CREATE TABLE operations.database_identity (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 identity text NOT NULL CHECK(identity='aggro-render-v1'),
 sha256 text NOT NULL CHECK(sha256 ~ '^[0-9a-f]{64}$'),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

-- A due schedule advances in the same fenced transaction that enqueues its
-- idempotent work item. No visitor request is needed to recover missed work.
CREATE TABLE operations.durable_schedules (
 name text PRIMARY KEY CHECK(length(name) BETWEEN 1 AND 120),
 queue text NOT NULL CHECK(length(queue) BETWEEN 1 AND 120),
 interval_seconds integer NOT NULL CHECK(interval_seconds BETWEEN 1 AND 604800),
 next_run_at timestamptz NOT NULL,
 payload jsonb NOT NULL CHECK(jsonb_typeof(payload)='object' AND pg_column_size(payload)<=65536),
 enabled boolean NOT NULL DEFAULT false,
 generation bigint NOT NULL DEFAULT 0 CHECK(generation>=0),
 last_job_id uuid REFERENCES operations.indexer_jobs(id)
);
CREATE INDEX durable_schedules_due ON operations.durable_schedules(next_run_at,name) WHERE enabled;

-- Independent dumps cover deletion recovery, not the native PITR RPO.
CREATE TABLE operations.backup_runs (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 started_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 completed_at timestamptz,
 database_identity text NOT NULL CHECK(database_identity='aggro-render-v1'),
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','complete','failed')),
 bucket text NOT NULL CHECK(length(bucket) BETWEEN 3 AND 63),
 object_key text NOT NULL CHECK(length(object_key) BETWEEN 1 AND 1024),
 version_id text CHECK(version_id IS NULL OR (length(version_id) BETWEEN 1 AND 1024 AND version_id<>'null')),
 sha256 text CHECK(sha256 IS NULL OR sha256 ~ '^[0-9a-f]{64}$'),
 size_bytes bigint CHECK(size_bytes IS NULL OR size_bytes>0),
 failure_code text CHECK(failure_code IS NULL OR length(failure_code)<=120),
 CHECK(state<>'complete' OR (completed_at IS NOT NULL AND version_id IS NOT NULL AND sha256 IS NOT NULL AND size_bytes IS NOT NULL))
);
CREATE INDEX backup_runs_complete ON operations.backup_runs(completed_at DESC,id) WHERE state='complete';
CREATE TABLE operations.backup_object_versions (
 backup_id uuid NOT NULL REFERENCES operations.backup_runs(id),
 bucket text NOT NULL,
 object_key text NOT NULL,
 version_id text NOT NULL CHECK(length(version_id) BETWEEN 1 AND 1024 AND version_id<>'null'),
 sha256 text NOT NULL CHECK(sha256 ~ '^[0-9a-f]{64}$'),
 PRIMARY KEY(backup_id,bucket,object_key,version_id)
);

-- Opaque S3 object versions bind exact bucket/key/version identities.
ALTER TABLE application.media
 ALTER COLUMN object_key SET NOT NULL,
 ALTER COLUMN object_version_id SET NOT NULL,
 ALTER COLUMN content_hash SET NOT NULL,
 ALTER COLUMN size_bytes SET NOT NULL,
 ADD CONSTRAINT media_version_identity CHECK(length(object_version_id) BETWEEN 1 AND 1024 AND object_version_id<>'null'),
 ADD CONSTRAINT media_content_digest CHECK(content_hash ~ '^[0-9a-f]{64}$'),
 ADD CONSTRAINT media_size_bound CHECK(size_bytes BETWEEN 1 AND 5000000);
ALTER TABLE operations.evidence_archive_manifests
 ADD CONSTRAINT archive_pack_version CHECK(length(pack_version_id) BETWEEN 1 AND 1024 AND pack_version_id<>'null'),
 ADD CONSTRAINT archive_manifest_version CHECK(length(manifest_version_id) BETWEEN 1 AND 1024 AND manifest_version_id<>'null');

-- Only serialization sentinels are seeded. No settings, credits, sessions,
-- authorization attempts, pending transactions, jobs or cursors are restored.
INSERT INTO operations.evidence_archive_guard(id) VALUES(1);
INSERT INTO operations.platform_change_fence(singleton) VALUES(true);
SET LOCAL check_function_bodies = true;

-- Privileged operator invocation only. Runtime groups receive no EXECUTE. The
-- password argument is already a salted SCRAM verifier, never cleartext.
CREATE FUNCTION operations.provision_runtime_login(p_login text,p_group text,p_limit integer,p_verifier text)
RETURNS void LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$
DECLARE expected integer; existing pg_catalog.pg_roles%ROWTYPE; memberships integer;
BEGIN
 expected:=CASE p_group WHEN 'aggro_render_api' THEN 4 WHEN 'aggro_render_broker' THEN 10 WHEN 'aggro_render_authorizer' THEN 4 WHEN 'aggro_render_console' THEN 4 WHEN 'aggro_render_backup' THEN 2 END;
 IF expected IS NULL OR p_login<>p_group||'_login' OR p_limit<>expected OR p_verifier !~ '^SCRAM-SHA-256\$32768:[A-Za-z0-9+/]+={0,2}\$[A-Za-z0-9+/]+={0,2}:[A-Za-z0-9+/]+={0,2}$' THEN
  RAISE EXCEPTION 'invalid runtime capability';
 END IF;
 SELECT * INTO existing FROM pg_catalog.pg_roles WHERE rolname=p_login;
 IF FOUND THEN
  SELECT count(*) INTO memberships FROM pg_catalog.pg_auth_members m JOIN pg_catalog.pg_roles g ON g.oid=m.roleid
    WHERE m.member=existing.oid AND g.rolname=p_group AND m.inherit_option AND NOT m.set_option AND NOT m.admin_option;
  IF NOT existing.rolcanlogin OR existing.rolsuper OR existing.rolcreatedb OR existing.rolcreaterole OR existing.rolreplication OR existing.rolbypassrls OR NOT existing.rolinherit OR existing.rolconnlimit<>expected
    OR memberships<>1 OR (SELECT count(*) FROM pg_catalog.pg_auth_members WHERE member=existing.oid)<>1
    OR pg_catalog.has_database_privilege(existing.oid,current_database(),'CREATE')
    OR pg_catalog.has_database_privilege(existing.oid,current_database(),'TEMP')
    OR EXISTS(SELECT FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN ('public','catalogue','application','operations','authorizer','console_auth','console_observe') AND (c.relowner=existing.oid OR EXISTS(SELECT FROM pg_catalog.aclexplode(c.relacl) a WHERE a.grantee=existing.oid)))
    OR EXISTS(SELECT FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class c ON c.oid=a.attrelid JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN ('public','catalogue','application','operations','authorizer','console_auth','console_observe') AND EXISTS(SELECT FROM pg_catalog.aclexplode(a.attacl) x WHERE x.grantee=existing.oid))
  OR EXISTS(SELECT FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname IN ('public','catalogue','application','operations','authorizer','console_auth','console_observe') AND (p.proowner=existing.oid OR EXISTS(SELECT FROM pg_catalog.aclexplode(p.proacl) a WHERE a.grantee=existing.oid)))
    OR EXISTS(SELECT FROM pg_catalog.pg_namespace n WHERE n.nspname NOT LIKE 'pg\_%' AND pg_catalog.has_schema_privilege(existing.oid,n.oid,'CREATE')) THEN
   RAISE EXCEPTION 'unsafe existing runtime login';
  END IF;
 ELSE
  EXECUTE format('CREATE ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS INHERIT CONNECTION LIMIT %s',p_login,p_limit);
  EXECUTE format('GRANT %I TO %I WITH INHERIT TRUE',p_group,p_login);
  EXECUTE format('GRANT %I TO %I WITH SET FALSE',p_group,p_login);
  EXECUTE format('GRANT %I TO %I WITH ADMIN FALSE',p_group,p_login);
 END IF;
 EXECUTE format('ALTER ROLE %I PASSWORD %L',p_login,p_verifier);
 EXECUTE format('ALTER ROLE %I SET search_path TO pg_catalog,catalogue,application,operations,authorizer,console_auth,console_observe,pg_temp',p_login);
 EXECUTE format('GRANT CONNECT ON DATABASE %I TO %I',current_database(),p_login);
END $$;
