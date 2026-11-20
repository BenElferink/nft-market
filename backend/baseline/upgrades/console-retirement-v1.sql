-- Retires the removed operator console's database objects. The caller runs this
-- as the database owner inside one transaction, under the baseline advisory lock,
-- with an idle platform fence. It refuses (raises) rather than repairs, never
-- terminates sessions and never uses DROP OWNED.
DO $retire$
DECLARE
 db text := current_database();
 db_oid oid;
 grp oid;
 lgn oid;
 roles oid[];
 digest_sql text;
 before_digest text;
 after_digest text;
 expect_auth_tables text[] := ARRAY['attempts','sessions'];
 expect_observe_tables text[] := ARRAY['history','snapshots','sql_observer'];
 expect_observe_views text[] := ARRAY['catalog_summary','cursors','database_indexes','database_summary','database_tables','failure_summary','failures','history_cursors','pipeline_accepted_datums','pipeline_base_nodes','pipeline_candidates','pipeline_datums','pipeline_dormant_hashes','pipeline_history_candidates','pipeline_job_links','pipeline_jobs','pipeline_nodes','pipeline_policies','pipeline_policy_evidence','pipeline_resync','pipeline_stage_summary','pipeline_stream_candidates','pipeline_stream_jobs','pipeline_stream_windows','pipeline_streams','pipeline_unlinked_candidates','pipeline_unlinked_failures','pipeline_unlinked_jobs','pipeline_unlinked_policies','pipeline_unlinked_windows','pipeline_venues','pipeline_windows','policies','queue_summary','repair','resync','runtime_archive_batches','runtime_workers','shards','venues','window_summary','windows'];
 expect_observe_functions text[] := ARRAY['database_activity','database_diagnostics','runtime_archive_pending','runtime_provider_metrics','runtime_provider_recovery'];
 console_ns oid[];
BEGIN
 SELECT oid INTO db_oid FROM pg_catalog.pg_database WHERE datname=db;
 SELECT oid INTO grp FROM pg_catalog.pg_roles WHERE rolname='aggro_render_console';
 SELECT oid INTO lgn FROM pg_catalog.pg_roles WHERE rolname='aggro_render_console_login';
 IF lgn IS NOT NULL AND grp IS NULL THEN
  RAISE EXCEPTION 'console login without its capability group';
 END IF;
 roles := ARRAY(SELECT x FROM unnest(ARRAY[grp,lgn]) x WHERE x IS NOT NULL);

 -- 1. Preconditions.
 IF EXISTS(SELECT FROM pg_catalog.pg_stat_activity WHERE usesysid=ANY(roles)) THEN
  RAISE EXCEPTION 'console role has a live session';
 END IF;
 IF EXISTS(SELECT FROM pg_catalog.pg_auth_members m WHERE (m.member=ANY(roles) AND NOT m.roleid=ANY(roles)) OR (m.roleid=ANY(roles) AND NOT m.member=ANY(roles) AND m.member<>(SELECT oid FROM pg_catalog.pg_roles WHERE rolname=current_user)) OR m.grantor=ANY(roles)) THEN
  RAISE EXCEPTION 'console role has an unexpected membership';
 END IF;
 IF EXISTS(SELECT FROM pg_catalog.pg_shdepend d WHERE d.refclassid='pg_catalog.pg_authid'::regclass AND d.refobjid=ANY(roles)
   AND (d.deptype='o' OR d.dbid NOT IN (0,db_oid) OR (d.dbid=0 AND d.classid='pg_catalog.pg_database'::regclass AND d.objid<>db_oid))) THEN
  RAISE EXCEPTION 'console role owns objects or holds privileges elsewhere';
 END IF;
 IF EXISTS(SELECT FROM pg_catalog.pg_default_acl WHERE defaclrole=ANY(roles)) THEN
  RAISE EXCEPTION 'console role has default privileges';
 END IF;
 console_ns := ARRAY(SELECT oid FROM pg_catalog.pg_namespace WHERE nspname IN ('console_auth','console_observe'));
 IF cardinality(console_ns)<>2 THEN
  RAISE EXCEPTION 'console schemas are not both present';
 END IF;
 -- Exact inventory: anything else fails closed.
 IF (SELECT coalesce(array_agg(c.relname::text ORDER BY c.relname),'{}') FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='console_auth' AND c.relkind='r')<>expect_auth_tables
  OR (SELECT coalesce(array_agg(c.relname::text ORDER BY c.relname),'{}') FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='console_observe' AND c.relkind='r')<>expect_observe_tables
  OR (SELECT coalesce(array_agg(c.relname::text ORDER BY c.relname),'{}') FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='console_observe' AND c.relkind='v')<>expect_observe_views
  OR (SELECT coalesce(array_agg(p.proname::text ORDER BY p.proname),'{}') FROM pg_catalog.pg_proc p WHERE p.pronamespace=(SELECT oid FROM pg_catalog.pg_namespace WHERE nspname='console_observe'))<>expect_observe_functions
  OR EXISTS(SELECT FROM pg_catalog.pg_proc p WHERE p.pronamespace=(SELECT oid FROM pg_catalog.pg_namespace WHERE nspname='console_auth'))
  OR EXISTS(SELECT FROM pg_catalog.pg_class c WHERE c.relnamespace=ANY(console_ns) AND c.relkind NOT IN ('r','v','i'))
  OR EXISTS(SELECT FROM pg_catalog.pg_type t WHERE t.typnamespace=ANY(console_ns) AND t.typrelid=0 AND t.typcategory<>'A')
  OR EXISTS(SELECT FROM pg_catalog.pg_operator o WHERE o.oprnamespace=ANY(console_ns))
  OR EXISTS(SELECT FROM pg_catalog.pg_collation o WHERE o.collnamespace=ANY(console_ns))
  OR EXISTS(SELECT FROM pg_catalog.pg_conversion o WHERE o.connamespace=ANY(console_ns))
  OR EXISTS(SELECT FROM pg_catalog.pg_statistic_ext o WHERE o.stxnamespace=ANY(console_ns))
  OR EXISTS(SELECT FROM pg_catalog.pg_opclass o WHERE o.opcnamespace=ANY(console_ns))
  OR EXISTS(SELECT FROM pg_catalog.pg_opfamily o WHERE o.opfnamespace=ANY(console_ns))
  OR EXISTS(SELECT FROM pg_catalog.pg_ts_config o WHERE o.cfgnamespace=ANY(console_ns))
  OR EXISTS(SELECT FROM pg_catalog.pg_ts_dict o WHERE o.dictnamespace=ANY(console_ns))
  OR EXISTS(SELECT FROM pg_catalog.pg_ts_parser o WHERE o.prsnamespace=ANY(console_ns))
  OR EXISTS(SELECT FROM pg_catalog.pg_ts_template o WHERE o.tmplnamespace=ANY(console_ns)) THEN
  RAISE EXCEPTION 'console schemas differ from the reviewed inventory';
 END IF;

 -- 2. Revokes. Never DROP OWNED: it needs the dropped role's own privileges.
 IF grp IS NOT NULL THEN
  EXECUTE 'REVOKE ALL ON SCHEMA operations FROM aggro_render_console';
  EXECUTE 'REVOKE ALL ON operations.database_identity,operations.forward_upgrades FROM aggro_render_console';
 END IF;
 IF lgn IS NOT NULL THEN
  EXECUTE format('REVOKE CONNECT ON DATABASE %I FROM aggro_render_console_login',db);
 END IF;

 -- 3. Drop only the console schemas; any collateral dependent object changes the digest.
 digest_sql := $q$
  WITH s AS (SELECT oid FROM pg_catalog.pg_namespace WHERE nspname NOT LIKE 'pg\_%' AND nspname<>'information_schema' AND nspname NOT IN ('console_auth','console_observe'))
  SELECT pg_catalog.md5(concat_ws('|',
   (SELECT coalesce(string_agg(concat_ws(',',n.oid,n.nspname,n.nspowner,n.nspacl),';' ORDER BY n.oid),'') FROM pg_catalog.pg_namespace n WHERE n.oid IN (SELECT oid FROM s)),
   (SELECT coalesce(string_agg(concat_ws(',',c.oid,c.relname,c.relnamespace,c.relkind,c.relowner,c.relacl,c.reloptions,c.relrowsecurity,c.relforcerowsecurity),';' ORDER BY c.oid),'') FROM pg_catalog.pg_class c WHERE c.relnamespace IN (SELECT oid FROM s)),
   (SELECT coalesce(string_agg(concat_ws(',',a.attrelid,a.attnum,a.attacl),';' ORDER BY a.attrelid,a.attnum),'') FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class c ON c.oid=a.attrelid WHERE c.relnamespace IN (SELECT oid FROM s) AND a.attacl IS NOT NULL),
   (SELECT coalesce(string_agg(concat_ws(',',p.oid,p.proname,p.pronamespace,p.proowner,p.proacl,pg_catalog.md5(p.prosrc),p.proconfig),';' ORDER BY p.oid),'') FROM pg_catalog.pg_proc p WHERE p.pronamespace IN (SELECT oid FROM s)),
   (SELECT coalesce(string_agg(concat_ws(',',t.oid,t.typname,t.typnamespace,t.typowner,t.typacl),';' ORDER BY t.oid),'') FROM pg_catalog.pg_type t WHERE t.typnamespace IN (SELECT oid FROM s)),
   (SELECT coalesce(string_agg(concat_ws(',',x.oid,x.conname,x.conrelid,x.confrelid),';' ORDER BY x.oid),'') FROM pg_catalog.pg_constraint x WHERE x.connamespace IN (SELECT oid FROM s)),
   (SELECT coalesce(string_agg(concat_ws(',',g.oid,g.tgname,g.tgrelid,g.tgfoid),';' ORDER BY g.oid),'') FROM pg_catalog.pg_trigger g JOIN pg_catalog.pg_class c ON c.oid=g.tgrelid WHERE NOT g.tgisinternal AND c.relnamespace IN (SELECT oid FROM s)),
   (SELECT coalesce(string_agg(concat_ws(',',d.oid,d.defaclrole,d.defaclnamespace,d.defaclobjtype,d.defaclacl),';' ORDER BY d.oid),'') FROM pg_catalog.pg_default_acl d WHERE d.defaclnamespace=0 OR d.defaclnamespace IN (SELECT oid FROM s))
  ))$q$;
 EXECUTE digest_sql INTO before_digest;
 EXECUTE 'DROP SCHEMA console_auth,console_observe CASCADE';
 EXECUTE digest_sql INTO after_digest;
 IF before_digest IS DISTINCT FROM after_digest THEN
  RAISE EXCEPTION 'console schema drop changed objects outside the console schemas';
 END IF;

 -- 4. No dependency on either role may remain except its own memberships.
 IF EXISTS(SELECT FROM pg_catalog.pg_shdepend d WHERE d.refclassid='pg_catalog.pg_authid'::regclass AND d.refobjid=ANY(roles)
   AND d.classid<>'pg_catalog.pg_auth_members'::regclass) THEN
  RAISE EXCEPTION 'console role still referenced after schema drop';
 END IF;
 IF lgn IS NOT NULL THEN
  EXECUTE 'DROP ROLE aggro_render_console_login';
 END IF;
 IF grp IS NOT NULL THEN
  EXECUTE 'DROP ROLE aggro_render_console';
 END IF;
END
$retire$;
