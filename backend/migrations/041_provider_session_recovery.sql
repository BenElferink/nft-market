-- Autonomous Ogmios logical recovery. Neither expiry, a local close nor a
-- successful replacement proves the previous remote peer/accounting terminated.
-- Keep the original generic/UTxORPC routines conservative and all old checksums.
CREATE TABLE provider_session_recovery_episodes (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 network text NOT NULL,
 provider text NOT NULL CHECK(provider='ogmios'),
 port_id text NOT NULL,
 predecessor_owner text NOT NULL CHECK(predecessor_owner ~ '^[a-f0-9]{32}$'),
 predecessor_token bigint NOT NULL CHECK(predecessor_token>0),
 state text NOT NULL CHECK(state IN ('retrying','connecting','escalated','resolved')),
 attempts bigint NOT NULL DEFAULT 0 CHECK(attempts>=0),
 candidate_owner text NOT NULL DEFAULT '',
 candidate_token bigint NOT NULL DEFAULT 0 CHECK(candidate_token>=0),
 next_retry_at timestamptz NOT NULL DEFAULT 'epoch',
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 escalated_at timestamptz,
 resolved_at timestamptz,
 CHECK((state='resolved')=(resolved_at IS NOT NULL)),
 CHECK(candidate_owner='' OR candidate_owner ~ '^[a-f0-9]{32}$'),
 FOREIGN KEY(network,provider,port_id) REFERENCES provider_admission_ports
);
CREATE UNIQUE INDEX provider_session_recovery_one_open ON provider_session_recovery_episodes(network,provider,port_id) WHERE resolved_at IS NULL;
CREATE INDEX provider_session_recovery_retention ON provider_session_recovery_episodes(resolved_at,id) WHERE resolved_at IS NOT NULL;
CREATE TABLE provider_session_recovery_attempts (
 episode_id bigint NOT NULL REFERENCES provider_session_recovery_episodes ON DELETE CASCADE,
 token bigint NOT NULL CHECK(token>0),
 owner text NOT NULL CHECK(owner ~ '^[a-f0-9]{32}$'),
 started_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 finished_at timestamptz,
 outcomes text[] NOT NULL DEFAULT '{}',
 CHECK(cardinality(outcomes)<=8 AND outcomes <@ ARRAY['ready','throttled','transport','auth','protocol','release_failed','close_failed','abandoned']::text[]),
 PRIMARY KEY(episode_id,token)
);
REVOKE ALL ON provider_session_recovery_episodes,provider_session_recovery_attempts FROM PUBLIC;

CREATE FUNCTION provider_session_recovery_delay(p_attempts bigint) RETURNS integer
LANGUAGE sql IMMUTABLE SET search_path=pg_catalog AS $$
 SELECT CASE WHEN p_attempts>=8 THEN 300000 ELSE (1000::bigint << greatest(0,least(6,p_attempts-1))::integer)::integer END
$$;

CREATE FUNCTION provider_session_recovery_prune() RETURNS integer
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
DECLARE removed integer;
BEGIN
 WITH picked AS (SELECT id FROM public.provider_session_recovery_episodes WHERE resolved_at<clock_timestamp()-interval '30 days' ORDER BY resolved_at,id FOR UPDATE SKIP LOCKED LIMIT 32),
 deleted AS (DELETE FROM public.provider_session_recovery_episodes e USING picked p WHERE e.id=p.id RETURNING e.id)
 SELECT count(*)::integer INTO removed FROM deleted;
 RETURN removed;
END $$;

-- Private helper. Callers already hold the port row, then its episode row.
-- One token consumes one attempt; duplicate reports never restart its backoff.
CREATE FUNCTION provider_session_recovery_failure(p_episode bigint,p_token bigint,p_kind text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
DECLARE e public.provider_session_recovery_episodes; a public.provider_session_recovery_attempts; at timestamptz; retry timestamptz; escalate boolean;
BEGIN
 IF p_kind IS NULL OR p_kind NOT IN ('throttled','transport','auth','protocol','release_failed','close_failed','abandoned') THEN RAISE EXCEPTION 'invalid provider recovery outcome'; END IF;
 SELECT * INTO e FROM public.provider_session_recovery_episodes WHERE id=p_episode AND resolved_at IS NULL FOR UPDATE;
 IF NOT FOUND OR e.candidate_token<>p_token THEN RAISE EXCEPTION 'provider recovery candidate changed'; END IF;
 SELECT * INTO a FROM public.provider_session_recovery_attempts WHERE episode_id=e.id AND token=p_token FOR UPDATE;
 IF NOT FOUND OR 'ready'=ANY(a.outcomes) THEN RAISE EXCEPTION 'provider recovery attempt changed'; END IF;
 IF p_kind=ANY(a.outcomes) THEN RETURN; END IF;
 at:=clock_timestamp();
 retry:=coalesce(a.finished_at,at)+make_interval(secs=>public.provider_session_recovery_delay(e.attempts)/1000.0);
 IF p_kind='throttled' THEN
  retry:=greatest(retry,at+interval '30 seconds');
  UPDATE public.provider_admission_ports SET cooldown_until=greatest(cooldown_until,at+interval '30 seconds') WHERE network=e.network AND provider=e.provider AND port_id=e.port_id;
 END IF;
 escalate:=e.attempts>=8 OR p_kind IN ('auth','protocol') OR e.escalated_at IS NOT NULL;
 IF escalate THEN retry:=greatest(retry,coalesce(a.finished_at,at)+interval '5 minutes'); END IF;
 UPDATE public.provider_session_recovery_attempts SET outcomes=array_append(outcomes,p_kind),finished_at=coalesce(finished_at,at) WHERE episode_id=e.id AND token=p_token;
 UPDATE public.provider_session_recovery_episodes SET state=CASE WHEN escalate THEN 'escalated' ELSE 'retrying' END,
 next_retry_at=greatest(next_retry_at,retry),escalated_at=CASE WHEN escalate THEN coalesce(escalated_at,at) ELSE escalated_at END,updated_at=at WHERE id=e.id;
END $$;

-- Retain the original fair queue/quota implementation privately. A mixed
-- revision's late release must not empty an automatic recovery tombstone, and
-- an owner-only manual confirmation cannot race an open automatic episode.
ALTER FUNCTION provider_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer) RENAME TO provider_session_admit_conservative;
ALTER FUNCTION provider_session_confirm_terminated(text,text,text,text,bigint,boolean,text) RENAME TO provider_session_confirm_terminated_conservative;
REVOKE ALL ON FUNCTION provider_session_admit_conservative(text,text,text,text,text,smallint,bigint,integer,integer,integer),provider_session_confirm_terminated_conservative(text,text,text,text,bigint,boolean,text) FROM PUBLIC;
CREATE FUNCTION provider_session_admit(p_action text,p_network text,p_provider text,p_port text,p_owner text,p_class smallint,p_token bigint,p_wait_ms integer,p_hold_ms integer,p_grace_ms integer)
RETURNS TABLE(allowed boolean,token bigint,usable_ms integer,retry_after_ms integer)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
DECLARE s public.provider_admission_ports; e public.provider_session_recovery_episodes; legacy record; at timestamptz;
BEGIN
 IF p_action IS NULL OR p_action NOT IN ('take','check','release','cancel') OR p_network IS NULL OR p_network NOT IN ('mainnet','preprod','preview') OR p_provider IS NULL OR p_provider NOT IN ('ogmios','utxorpc') OR p_port IS NULL OR p_port !~ '^[a-f0-9]{64}$' OR p_owner IS NULL OR p_owner !~ '^[a-f0-9]{32}$' OR p_class IS NULL OR p_class NOT BETWEEN 0 AND 4 OR p_token IS NULL OR p_token<0 OR p_wait_ms IS NULL OR p_wait_ms NOT BETWEEN 1 AND 15000 OR p_hold_ms IS NULL OR p_hold_ms NOT BETWEEN 100 AND 8000 OR p_grace_ms IS NULL OR p_grace_ms NOT BETWEEN 2000 AND 5000 THEN RAISE EXCEPTION 'invalid provider session admission'; END IF;
 INSERT INTO public.provider_admission_ports(network,provider,port_id) VALUES(p_network,p_provider,p_port) ON CONFLICT DO NOTHING;
 SELECT * INTO s FROM public.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'provider port network mismatch'; END IF;
 IF p_provider='ogmios' AND p_action IN ('take','release') THEN
  SELECT * INTO e FROM public.provider_session_recovery_episodes WHERE network=p_network AND provider=p_provider AND port_id=p_port AND resolved_at IS NULL;
  IF FOUND THEN
   at:=clock_timestamp(); allowed:=false; token:=s.lease_token; usable_ms:=0;
   retry_after_ms:=greatest(100,least(300000,ceil(extract(epoch FROM greatest(s.expires_at,s.cooldown_until,e.next_retry_at)-at)*1000)::integer));
   RETURN NEXT; RETURN;
  END IF;
 END IF;
 SELECT * INTO legacy FROM public.provider_session_admit_conservative(p_action,p_network,p_provider,p_port,p_owner,p_class,p_token,p_wait_ms,p_hold_ms,p_grace_ms);
 allowed:=legacy.allowed; token:=legacy.token; usable_ms:=legacy.usable_ms; retry_after_ms:=legacy.retry_after_ms; RETURN NEXT;
END $$;
CREATE FUNCTION provider_session_confirm_terminated(p_network text,p_provider text,p_port text,p_owner text,p_token bigint,p_peer_closed boolean,p_confirmation text)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
BEGIN
 IF p_peer_closed IS DISTINCT FROM true OR p_confirmation IS NULL OR p_confirmation !~ '^[a-f0-9]{64}$' THEN RAISE EXCEPTION 'physical termination confirmation is required'; END IF;
 PERFORM 1 FROM public.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 IF p_provider='ogmios' AND EXISTS(SELECT FROM public.provider_session_recovery_episodes WHERE network=p_network AND provider=p_provider AND port_id=p_port AND resolved_at IS NULL) THEN RETURN false; END IF;
 RETURN public.provider_session_confirm_terminated_conservative(p_network,p_provider,p_port,p_owner,p_token,p_peer_closed,p_confirmation);
END $$;
REVOKE ALL ON FUNCTION provider_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer),provider_session_confirm_terminated(text,text,text,text,bigint,boolean,text) FROM PUBLIC;

CREATE FUNCTION provider_ogmios_session_admit(p_action text,p_network text,p_provider text,p_port text,p_owner text,p_class smallint,p_token bigint,p_wait_ms integer,p_hold_ms integer,p_grace_ms integer)
RETURNS TABLE(allowed boolean,token bigint,usable_ms integer,retry_after_ms integer,recovery boolean)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
DECLARE s public.provider_admission_ports; e public.provider_session_recovery_episodes; legacy record; at timestamptz; next_owner text; retry timestamptz;
BEGIN
 IF p_action IS NULL OR p_action NOT IN ('take','check','release','cancel') OR p_network IS NULL OR p_network NOT IN ('mainnet','preprod','preview') OR p_provider IS DISTINCT FROM 'ogmios' OR p_port IS NULL OR p_port !~ '^[a-f0-9]{64}$' OR p_owner IS NULL OR p_owner !~ '^[a-f0-9]{32}$' OR p_class IS NULL OR p_class NOT BETWEEN 0 AND 4 OR p_token IS NULL OR p_token<0 OR p_wait_ms IS NULL OR p_wait_ms NOT BETWEEN 1 AND 15000 OR p_hold_ms IS NULL OR p_hold_ms NOT BETWEEN 100 AND 8000 OR p_grace_ms IS NULL OR p_grace_ms NOT BETWEEN 2000 AND 5000 THEN RAISE EXCEPTION 'invalid Ogmios session admission'; END IF;
 PERFORM public.provider_session_recovery_prune();
 INSERT INTO public.provider_admission_ports(network,provider,port_id) VALUES(p_network,p_provider,p_port) ON CONFLICT DO NOTHING;
 SELECT * INTO s FROM public.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'provider port network mismatch'; END IF;
 SELECT * INTO e FROM public.provider_session_recovery_episodes WHERE network=p_network AND provider=p_provider AND port_id=p_port AND resolved_at IS NULL FOR UPDATE;
 at:=clock_timestamp(); allowed:=false; token:=s.lease_token; usable_ms:=0; retry_after_ms:=100; recovery:=e.id IS NOT NULL;
 IF p_action='check' THEN
  allowed:=s.lease_owner=p_owner AND s.lease_token=p_token AND s.usable_until>at;
  IF allowed THEN usable_ms:=greatest(1,floor(extract(epoch FROM s.usable_until-at)*1000)::integer); END IF;
  RETURN NEXT; RETURN;
 END IF;
 IF p_action='cancel' THEN
  DELETE FROM public.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND owner=p_owner;
  allowed:=true; RETURN NEXT; RETURN;
 END IF;
 IF p_action='release' THEN
  IF s.lease_owner=p_owner AND s.lease_token=p_token THEN
   IF e.id IS NOT NULL THEN
    -- Preserve an occupied logical tombstone during backoff. The original
    -- conservative routine cannot use an empty slot to bypass this episode.
    IF e.candidate_token=p_token AND NOT EXISTS(SELECT FROM public.provider_session_recovery_attempts a WHERE a.episode_id=e.id AND a.token=p_token AND cardinality(a.outcomes)>0) THEN
     PERFORM public.provider_session_recovery_failure(e.id,p_token,'abandoned');
    END IF;
    UPDATE public.provider_admission_ports SET usable_until=at,expires_at=at+make_interval(secs=>p_grace_ms/1000.0) WHERE network=p_network AND provider=p_provider AND port_id=p_port;
   ELSE
    UPDATE public.provider_admission_ports SET lease_owner='',usable_until=at,expires_at=at+make_interval(secs=>p_grace_ms/1000.0) WHERE network=p_network AND provider=p_provider AND port_id=p_port;
   END IF;
   allowed:=true;
  END IF;
  RETURN NEXT; RETURN;
 END IF;
 -- Healthy/no-episode turns retain the exact existing validation/fair queue.
 IF e.id IS NULL AND NOT(s.lease_owner<>'' AND s.expires_at<=at) THEN
  SELECT * INTO legacy FROM public.provider_session_admit_conservative(p_action,p_network,p_provider,p_port,p_owner,p_class,p_token,p_wait_ms,p_hold_ms,p_grace_ms);
  allowed:=legacy.allowed; token:=legacy.token; usable_ms:=legacy.usable_ms; retry_after_ms:=legacy.retry_after_ms;
  RETURN NEXT; RETURN;
 END IF;
 -- Register the bounded waiter through the legacy fair queue while the old
 -- owner remains fenced. Never clear it in a separate transaction.
 IF s.lease_owner='' THEN RAISE EXCEPTION 'provider recovery lost its logical owner'; END IF;
 SELECT * INTO legacy FROM public.provider_session_admit_conservative('take',p_network,p_provider,p_port,p_owner,p_class,p_token,p_wait_ms,p_hold_ms,p_grace_ms);
 IF legacy.allowed THEN RAISE EXCEPTION 'provider recovery bypassed its logical fence'; END IF;
 IF NOT EXISTS(SELECT FROM public.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND owner=p_owner AND expires_at>clock_timestamp()) THEN
  retry_after_ms:=legacy.retry_after_ms; RETURN NEXT; RETURN;
 END IF;
 at:=clock_timestamp(); retry:=greatest(s.expires_at,s.cooldown_until,coalesce(e.next_retry_at,'epoch'));
 IF retry>at THEN retry_after_ms:=greatest(1,least(300000,ceil(extract(epoch FROM retry-at)*1000)::integer)); RETURN NEXT; RETURN; END IF;
 SELECT owner INTO next_owner FROM public.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND expires_at>at ORDER BY (work_class-s.last_class+4)%5,sequence LIMIT 1;
 IF next_owner IS DISTINCT FROM p_owner THEN RETURN NEXT; RETURN; END IF;
 IF e.id IS NULL THEN
  INSERT INTO public.provider_session_recovery_episodes(network,provider,port_id,predecessor_owner,predecessor_token,state,next_retry_at) VALUES(p_network,p_provider,p_port,s.lease_owner,s.lease_token,'retrying',at) RETURNING * INTO e;
 ELSIF e.candidate_token=s.lease_token AND EXISTS(SELECT FROM public.provider_session_recovery_attempts a WHERE a.episode_id=e.id AND a.token=s.lease_token AND cardinality(a.outcomes)=0) THEN
  PERFORM public.provider_session_recovery_failure(e.id,s.lease_token,'abandoned');
  SELECT * INTO e FROM public.provider_session_recovery_episodes WHERE id=e.id;
  retry_after_ms:=greatest(1,least(300000,ceil(extract(epoch FROM e.next_retry_at-clock_timestamp())*1000)::integer));
  RETURN NEXT; RETURN;
 END IF;
 UPDATE public.provider_admission_ports SET lease_owner='' WHERE network=p_network AND provider=p_provider AND port_id=p_port;
 SELECT * INTO legacy FROM public.provider_session_admit_conservative('take',p_network,p_provider,p_port,p_owner,p_class,p_token,p_wait_ms,p_hold_ms,p_grace_ms);
 IF NOT legacy.allowed THEN
  UPDATE public.provider_admission_ports SET lease_owner=s.lease_owner,usable_until=s.usable_until,expires_at=s.expires_at WHERE network=p_network AND provider=p_provider AND port_id=p_port;
  retry_after_ms:=legacy.retry_after_ms; RETURN NEXT; RETURN;
 END IF;
 INSERT INTO public.provider_session_recovery_attempts(episode_id,token,owner) VALUES(e.id,legacy.token,p_owner);
 UPDATE public.provider_session_recovery_episodes SET attempts=attempts+1,state='connecting',candidate_owner=p_owner,candidate_token=legacy.token,updated_at=clock_timestamp() WHERE id=e.id;
 allowed:=true; token:=legacy.token; usable_ms:=legacy.usable_ms; retry_after_ms:=0; recovery:=true; RETURN NEXT;
END $$;

CREATE FUNCTION provider_ogmios_session_outcome(p_network text,p_provider text,p_port text,p_owner text,p_token bigint,p_kind text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
DECLARE s public.provider_admission_ports; e public.provider_session_recovery_episodes; a public.provider_session_recovery_attempts;
BEGIN
 IF p_network IS NULL OR p_network NOT IN ('mainnet','preprod','preview') OR p_provider IS DISTINCT FROM 'ogmios' OR p_port IS NULL OR p_port !~ '^[a-f0-9]{64}$' OR p_owner IS NULL OR p_owner !~ '^[a-f0-9]{32}$' OR p_token IS NULL OR p_token<1 OR p_kind IS NULL OR p_kind NOT IN ('ready','throttled','transport','auth','protocol','release_failed','close_failed') THEN RAISE EXCEPTION 'invalid provider session outcome'; END IF;
 SELECT * INTO s FROM public.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 IF NOT FOUND OR s.lease_owner<>p_owner OR s.lease_token<>p_token THEN RETURN false; END IF;
 SELECT * INTO e FROM public.provider_session_recovery_episodes WHERE network=p_network AND provider=p_provider AND port_id=p_port AND resolved_at IS NULL FOR UPDATE;
 IF p_kind='ready' THEN
  IF s.usable_until<=clock_timestamp() THEN RETURN false; END IF;
  IF e.id IS NULL THEN RETURN true; END IF;
  IF e.candidate_owner<>p_owner OR e.candidate_token<>p_token THEN RETURN false; END IF;
  SELECT * INTO a FROM public.provider_session_recovery_attempts WHERE episode_id=e.id AND token=p_token FOR UPDATE;
  IF NOT FOUND OR cardinality(a.outcomes)>0 THEN RETURN false; END IF;
  UPDATE public.provider_session_recovery_attempts SET outcomes=ARRAY['ready'],finished_at=clock_timestamp() WHERE episode_id=e.id AND token=p_token;
  UPDATE public.provider_session_recovery_episodes SET state='resolved',resolved_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=e.id;
  RETURN true;
 END IF;
 IF e.id IS NULL THEN
  INSERT INTO public.provider_session_recovery_episodes(network,provider,port_id,predecessor_owner,predecessor_token,state,attempts,candidate_owner,candidate_token) VALUES(p_network,p_provider,p_port,p_owner,p_token,'connecting',1,p_owner,p_token) RETURNING * INTO e;
  INSERT INTO public.provider_session_recovery_attempts(episode_id,token,owner) VALUES(e.id,p_token,p_owner);
 END IF;
 IF e.candidate_owner<>p_owner OR e.candidate_token<>p_token THEN RETURN false; END IF;
 PERFORM public.provider_session_recovery_failure(e.id,p_token,p_kind);
 RETURN true;
END $$;

CREATE FUNCTION provider_session_recovery_metrics()
RETURNS TABLE(network text,provider text,open_episodes bigint,connecting bigint,retrying bigint,escalated bigint,resolved bigint,attempts bigint,physical_closure_proved boolean,billing_known boolean)
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
 SELECT e.network,e.provider,count(*) FILTER(WHERE e.resolved_at IS NULL),count(*) FILTER(WHERE e.state='connecting'),count(*) FILTER(WHERE e.state='retrying'),count(*) FILTER(WHERE e.resolved_at IS NULL AND e.escalated_at IS NOT NULL),count(*) FILTER(WHERE e.resolved_at IS NOT NULL),coalesce(sum(e.attempts),0)::bigint,false,false FROM public.provider_session_recovery_episodes e GROUP BY e.network,e.provider
$$;
REVOKE ALL ON FUNCTION provider_session_recovery_delay(bigint),provider_session_recovery_prune(),provider_session_recovery_failure(bigint,bigint,text),provider_ogmios_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer),provider_ogmios_session_outcome(text,text,text,text,bigint,text),provider_session_recovery_metrics() FROM PUBLIC;

CREATE OR REPLACE FUNCTION provider_admission_reconcile_grants() RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
DECLARE role_name text;
BEGIN
 FOREACH role_name IN ARRAY ARRAY['aggro_api','aggro_indexer','aggro_authorizer','aggro_operator','aggro_console_web','aggro_console_collector','aggro_capacity_controller'] LOOP
  IF EXISTS(SELECT FROM pg_roles WHERE rolname=role_name) THEN
   EXECUTE format('REVOKE ALL ON public.provider_session_recovery_episodes,public.provider_session_recovery_attempts FROM %I',role_name);
   EXECUTE format('REVOKE ALL ON FUNCTION public.provider_session_recovery_delay(bigint),public.provider_session_recovery_prune(),public.provider_session_recovery_failure(bigint,bigint,text),public.provider_session_admit_conservative(text,text,text,text,text,smallint,bigint,integer,integer,integer),public.provider_session_confirm_terminated_conservative(text,text,text,text,bigint,boolean,text) FROM %I',role_name);
   IF role_name IN ('aggro_api','aggro_indexer','aggro_authorizer','aggro_operator') THEN
    EXECUTE format('GRANT USAGE ON SCHEMA public TO %I',role_name);
    EXECUTE format('GRANT EXECUTE ON FUNCTION public.provider_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer),public.provider_ogmios_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer),public.provider_ogmios_session_outcome(text,text,text,text,bigint,text),public.provider_session_recovery_metrics() TO %I',role_name);
   END IF;
   IF role_name IN ('aggro_api','aggro_indexer','aggro_authorizer') THEN
    EXECUTE format('GRANT EXECUTE ON FUNCTION public.provider_request_reserve(text,text,text,smallint,integer),public.provider_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer),public.provider_admission_record(text,text,text,text,integer),public.provider_admission_cooldown(text,text,text,integer),public.provider_admission_metrics() TO %I',role_name);
   END IF;
   IF role_name='aggro_console_collector' THEN GRANT USAGE ON SCHEMA public TO aggro_console_collector; GRANT EXECUTE ON FUNCTION public.provider_admission_metrics(),public.provider_session_recovery_metrics() TO aggro_console_collector; END IF;
  END IF;
 END LOOP;
END $$;
REVOKE ALL ON FUNCTION provider_admission_reconcile_grants() FROM PUBLIC;
SELECT provider_admission_reconcile_grants();
