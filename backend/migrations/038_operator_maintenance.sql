-- Fixed operator capabilities for the existing nonexpiring platform fence.
-- No application role receives maintenance-table DML or recovery EXECUTE.
CREATE FUNCTION public.maintenance_fence() RETURNS TABLE(kind text,owner text,token bigint,started_at timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog AS $$
 SELECT f.kind,f.owner,f.token,f.started_at FROM public.platform_change_fence f WHERE f.singleton;
$$;
CREATE FUNCTION public.maintenance_acquire(p_kind text,p_owner text)
RETURNS TABLE(kind text,owner text,token bigint,started_at timestamptz)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 IF p_kind IS NULL OR p_kind NOT IN('migration','replay','repair') OR p_owner IS NULL OR p_owner !~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$' THEN RAISE EXCEPTION 'invalid maintenance identity'; END IF;
 IF NOT pg_try_advisory_xact_lock(1095191378) THEN RETURN; END IF;
 RETURN QUERY UPDATE public.platform_change_fence f SET kind=p_kind,owner=p_owner,token=f.token+1,started_at=clock_timestamp()
 WHERE f.singleton AND f.kind='' AND NOT EXISTS(SELECT FROM public.capacity_intents i WHERE i.status IN('prepared','submitted','ambiguous'))
 RETURNING f.kind,f.owner,f.token,f.started_at;
END $$;
CREATE FUNCTION public.maintenance_release(p_kind text,p_owner text,p_token bigint) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE changed integer;
BEGIN
 IF p_kind IS NULL OR p_kind NOT IN('migration','replay','repair') OR p_owner IS NULL OR p_owner !~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$' OR p_token IS NULL OR p_token<1 THEN RAISE EXCEPTION 'invalid maintenance identity'; END IF;
 IF NOT pg_try_advisory_xact_lock(1095191378) THEN RETURN false; END IF;
 UPDATE public.platform_change_fence f SET kind='',owner='',started_at=NULL
 WHERE f.singleton AND f.kind=p_kind AND f.owner=p_owner AND f.token=p_token AND NOT EXISTS(SELECT FROM public.capacity_intents i WHERE i.status IN('prepared','submitted','ambiguous'));
 GET DIAGNOSTICS changed=ROW_COUNT;
 RETURN changed=1;
END $$;
CREATE FUNCTION public.maintenance_recover(p_kind text,p_owner text,p_token bigint,p_receipt text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE changed integer;
BEGIN
 IF p_kind IS NULL OR p_kind NOT IN('migration','replay','repair') OR p_owner IS NULL OR p_owner !~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$' OR p_token IS NULL OR p_token<1 OR p_receipt IS NULL OR p_receipt !~ '^[0-9a-f]{64}$' THEN RAISE EXCEPTION 'reviewed maintenance identity and recovery receipt are required'; END IF;
 IF NOT pg_try_advisory_xact_lock(1095191378) THEN RETURN false; END IF;
 UPDATE public.platform_change_fence f SET kind='',owner='',started_at=NULL
 WHERE f.singleton AND f.kind=p_kind AND f.owner=p_owner AND f.token=p_token AND NOT EXISTS(SELECT FROM public.capacity_intents i WHERE i.status IN('prepared','submitted','ambiguous'));
 GET DIAGNOSTICS changed=ROW_COUNT;
 IF changed<>1 THEN RETURN false; END IF;
 INSERT INTO public.platform_change_recoveries(kind,owner,token,receipt_sha256) VALUES(p_kind,p_owner,p_token,p_receipt);
 RETURN true;
END $$;
-- Business mutation helpers owned by this same migration/schema identity call
-- this assertion inside their transaction. Runtime/operator callers cannot use
-- it to obtain DML privileges or release a different durable owner.
CREATE FUNCTION public.maintenance_assert_owner(p_kind text,p_owner text,p_token bigint) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 IF p_kind IS NULL OR p_kind NOT IN('migration','replay','repair') OR p_owner IS NULL OR p_owner !~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$' OR p_token IS NULL OR p_token<1 OR NOT pg_try_advisory_xact_lock(1095191378) THEN RAISE EXCEPTION 'maintenance owner is unavailable'; END IF;
 PERFORM 1 FROM public.platform_change_fence f WHERE f.singleton AND f.kind=p_kind AND f.owner=p_owner AND f.token=p_token FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'maintenance owner differs'; END IF;
END $$;
REVOKE ALL ON FUNCTION public.maintenance_assert_owner(text,text,bigint) FROM PUBLIC;
REVOKE ALL ON FUNCTION public.maintenance_fence(),public.maintenance_acquire(text,text),public.maintenance_release(text,text,bigint),public.maintenance_recover(text,text,bigint,text) FROM PUBLIC;
REVOKE ALL ON public.platform_change_fence,public.platform_change_recoveries FROM PUBLIC;
DO $$
DECLARE role_name text;
BEGIN
 FOREACH role_name IN ARRAY ARRAY['aggro_api','aggro_indexer','aggro_authorizer','aggro_console_web','aggro_console_collector','aggro_capacity_controller','aggro_operator'] LOOP
  IF EXISTS(SELECT FROM pg_roles WHERE rolname=role_name) THEN
   EXECUTE format('REVOKE ALL ON public.platform_change_fence,public.platform_change_recoveries FROM %I',role_name);
  END IF;
 END LOOP;
 FOREACH role_name IN ARRAY ARRAY['aggro_operator','aggro_migrator'] LOOP
  IF EXISTS(SELECT FROM pg_roles WHERE rolname=role_name) THEN
   EXECUTE format('GRANT USAGE ON SCHEMA public TO %I',role_name);
   EXECUTE format('GRANT EXECUTE ON FUNCTION public.maintenance_fence(),public.maintenance_acquire(text,text),public.maintenance_release(text,text,bigint),public.maintenance_recover(text,text,bigint,text) TO %I',role_name);
  END IF;
 END LOOP;
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_capacity_controller') THEN
  GRANT SELECT ON public.platform_change_fence TO aggro_capacity_controller;
  GRANT EXECUTE ON FUNCTION public.maintenance_fence() TO aggro_capacity_controller;
 END IF;
END $$;
