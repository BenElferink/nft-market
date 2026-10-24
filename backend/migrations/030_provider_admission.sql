-- Free-plan global admission. Runtime roles may execute fixed, validated
-- routines, never alter counters/leases directly. Port IDs are SHA256 digests;
-- no credential, hostname, URL or upstream error body is persisted.
CREATE TABLE provider_admission_ports (
 network text NOT NULL CHECK (network IN ('mainnet','preprod','preview')),
 provider text NOT NULL CHECK (provider IN ('ogmios','kupo','utxorpc')),
 port_id text NOT NULL CHECK (port_id ~ '^[a-f0-9]{64}$'),
 request_times timestamptz[] NOT NULL DEFAULT '{}',
 public_times timestamptz[] NOT NULL DEFAULT '{}',
 ingestion_times timestamptz[] NOT NULL DEFAULT '{}',
 foreground_times timestamptz[] NOT NULL DEFAULT '{}',
 cooldown_until timestamptz NOT NULL DEFAULT 'epoch',
 lease_token bigint NOT NULL DEFAULT 0 CHECK (lease_token >= 0),
 lease_owner text NOT NULL DEFAULT '',
 lease_class smallint NOT NULL DEFAULT 4 CHECK (lease_class BETWEEN 0 AND 4),
 usable_until timestamptz NOT NULL DEFAULT 'epoch',
 expires_at timestamptz NOT NULL DEFAULT 'epoch',
 last_class smallint NOT NULL DEFAULT 4 CHECK (last_class BETWEEN 0 AND 4),
 requests_admitted bigint NOT NULL DEFAULT 0,
 requests_rejected bigint NOT NULL DEFAULT 0,
 sessions_admitted bigint NOT NULL DEFAULT 0,
 sessions_rejected bigint NOT NULL DEFAULT 0,
 protocol_calls bigint NOT NULL DEFAULT 0,
 protocol_messages bigint NOT NULL DEFAULT 0,
 stream_events bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(network,provider,port_id),
 UNIQUE(provider,port_id),
 CHECK (cardinality(request_times)<=5 AND cardinality(public_times)<=5 AND cardinality(ingestion_times)<=5 AND cardinality(foreground_times)<=5)
);
CREATE TABLE provider_admission_waiters (
 network text NOT NULL,
 provider text NOT NULL,
 port_id text NOT NULL,
 owner text NOT NULL CHECK (owner ~ '^[a-f0-9]{32}$'),
 work_class smallint NOT NULL CHECK (work_class BETWEEN 0 AND 4),
 sequence bigint GENERATED ALWAYS AS IDENTITY,
 expires_at timestamptz NOT NULL,
 PRIMARY KEY(network,provider,port_id,owner),
 FOREIGN KEY(network,provider,port_id) REFERENCES provider_admission_ports
);
REVOKE ALL ON provider_admission_ports,provider_admission_waiters FROM PUBLIC;

CREATE FUNCTION provider_request_reserve(p_network text,p_provider text,p_port text,p_class smallint,p_limit integer)
RETURNS TABLE(allowed boolean,retry_after_ms integer)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
DECLARE state public.provider_admission_ports; at timestamptz; used timestamptz[]; low_used timestamptz[]; ingest_used timestamptz[]; foreground_used timestamptz[]; retry timestamptz;
BEGIN
 IF p_provider NOT IN ('kupo','utxorpc') OR p_class NOT BETWEEN 0 AND 4 OR p_limit NOT BETWEEN 1 AND 5 THEN RAISE EXCEPTION 'invalid provider admission request'; END IF;
 INSERT INTO public.provider_admission_ports(network,provider,port_id) VALUES(p_network,p_provider,p_port) ON CONFLICT DO NOTHING;
 SELECT * INTO state FROM public.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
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
 UPDATE public.provider_admission_ports SET request_times=CASE WHEN allowed THEN array_append(used,at) ELSE used END,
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

CREATE FUNCTION provider_session_admit(p_action text,p_network text,p_provider text,p_port text,p_owner text,p_class smallint,p_token bigint,p_wait_ms integer,p_hold_ms integer,p_grace_ms integer)
RETURNS TABLE(allowed boolean,token bigint,usable_ms integer,retry_after_ms integer)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
DECLARE state public.provider_admission_ports; at timestamptz; next_owner text; waiting integer;
BEGIN
 IF p_provider NOT IN ('ogmios','utxorpc') OR p_owner !~ '^[a-f0-9]{32}$' OR p_class NOT BETWEEN 0 AND 4 OR p_action NOT IN ('take','check','release','cancel') OR p_wait_ms NOT BETWEEN 1 AND 15000 OR p_hold_ms NOT BETWEEN 100 AND 8000 OR p_grace_ms NOT BETWEEN 2000 AND 5000 THEN RAISE EXCEPTION 'invalid provider session admission'; END IF;
 INSERT INTO public.provider_admission_ports(network,provider,port_id) VALUES(p_network,p_provider,p_port) ON CONFLICT DO NOTHING;
 SELECT * INTO state FROM public.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'provider port network mismatch'; END IF;
 at:=clock_timestamp(); allowed:=false; token:=state.lease_token; usable_ms:=0; retry_after_ms:=100;
 IF p_action='check' THEN
  allowed:=state.lease_owner=p_owner AND state.lease_token=p_token AND state.usable_until>at;
  IF allowed THEN usable_ms:=greatest(1,floor(extract(epoch FROM state.usable_until-at)*1000)::integer); END IF;
  RETURN NEXT; RETURN;
 END IF;
 IF p_action='cancel' THEN
  DELETE FROM public.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND owner=p_owner;
  allowed:=true; RETURN NEXT; RETURN;
 END IF;
 IF p_action='release' THEN
  IF state.lease_owner=p_owner AND state.lease_token=p_token THEN
   UPDATE public.provider_admission_ports SET lease_owner='',usable_until=at,expires_at=at+make_interval(secs=>p_grace_ms/1000.0) WHERE network=p_network AND provider=p_provider AND port_id=p_port;
   allowed:=true;
  END IF;
  RETURN NEXT; RETURN;
 END IF;
 DELETE FROM public.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND expires_at<=at;
 IF NOT EXISTS(SELECT FROM public.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND owner=p_owner) THEN
  SELECT count(*) INTO waiting FROM public.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port;
  IF waiting>=32 OR (p_class=4 AND (SELECT count(*) FROM public.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND work_class=4)>=8) THEN
   UPDATE public.provider_admission_ports SET sessions_rejected=sessions_rejected+1 WHERE network=p_network AND provider=p_provider AND port_id=p_port;
   retry_after_ms:=1000; RETURN NEXT; RETURN;
  END IF;
  INSERT INTO public.provider_admission_waiters(network,provider,port_id,owner,work_class,expires_at) VALUES(p_network,p_provider,p_port,p_owner,p_class,at+make_interval(secs=>p_wait_ms/1000.0));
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
 SELECT owner INTO next_owner FROM public.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port
 ORDER BY (work_class-state.last_class+4)%5,sequence LIMIT 1;
 IF next_owner<>p_owner THEN RETURN NEXT; RETURN; END IF;
 UPDATE public.provider_admission_ports SET lease_token=lease_token+1,lease_owner=p_owner,lease_class=p_class,last_class=p_class,
 usable_until=at+make_interval(secs=>p_hold_ms/1000.0),expires_at=at+make_interval(secs=>(p_hold_ms+p_grace_ms)/1000.0),sessions_admitted=sessions_admitted+1
 WHERE network=p_network AND provider=p_provider AND port_id=p_port RETURNING lease_token INTO token;
 DELETE FROM public.provider_admission_waiters WHERE network=p_network AND provider=p_provider AND port_id=p_port AND owner=p_owner;
 allowed:=true; usable_ms:=p_hold_ms; retry_after_ms:=0; RETURN NEXT;
END $$;

CREATE FUNCTION provider_admission_record(p_network text,p_provider text,p_port text,p_kind text,p_count integer)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
BEGIN
 IF p_kind NOT IN ('call','message','stream_event') OR p_count NOT BETWEEN 1 AND 1000 THEN RAISE EXCEPTION 'invalid provider metric'; END IF;
 UPDATE public.provider_admission_ports SET protocol_calls=protocol_calls+CASE WHEN p_kind='call' THEN p_count ELSE 0 END,
 protocol_messages=protocol_messages+CASE WHEN p_kind='message' THEN p_count ELSE 0 END,
 stream_events=stream_events+CASE WHEN p_kind='stream_event' THEN p_count ELSE 0 END WHERE network=p_network AND provider=p_provider AND port_id=p_port;
 IF NOT FOUND THEN RAISE EXCEPTION 'provider admission not configured'; END IF;
END $$;
CREATE FUNCTION provider_admission_cooldown(p_network text,p_provider text,p_port text,p_ms integer)
RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
BEGIN
 IF p_ms NOT BETWEEN 1000 AND 60000 THEN RAISE EXCEPTION 'invalid provider cooldown'; END IF;
 UPDATE public.provider_admission_ports SET cooldown_until=greatest(cooldown_until,clock_timestamp()+make_interval(secs=>p_ms/1000.0)) WHERE network=p_network AND provider=p_provider AND port_id=p_port;
END $$;
CREATE FUNCTION provider_admission_metrics()
RETURNS TABLE(network text,provider text,requests_admitted bigint,requests_rejected bigint,sessions_admitted bigint,sessions_rejected bigint,active_sessions bigint,waiting_sessions bigint,blocked_expired_sessions bigint,protocol_calls bigint,protocol_messages bigint,stream_events bigint,billing_known boolean)
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
 SELECT p.network,p.provider,sum(p.requests_admitted)::bigint,sum(p.requests_rejected)::bigint,sum(p.sessions_admitted)::bigint,sum(p.sessions_rejected)::bigint,
 count(*) FILTER(WHERE p.lease_owner<>'' AND p.expires_at>clock_timestamp()),
 (SELECT count(*) FROM public.provider_admission_waiters w WHERE w.network=p.network AND w.provider=p.provider AND w.expires_at>clock_timestamp()),
 count(*) FILTER(WHERE p.lease_owner<>'' AND p.expires_at<=clock_timestamp()),
 sum(p.protocol_calls)::bigint,sum(p.protocol_messages)::bigint,sum(p.stream_events)::bigint,false
 FROM public.provider_admission_ports p GROUP BY p.network,p.provider
$$;
REVOKE ALL ON FUNCTION provider_request_reserve(text,text,text,smallint,integer),provider_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer),provider_admission_record(text,text,text,text,integer),provider_admission_cooldown(text,text,text,integer),provider_admission_metrics() FROM PUBLIC;
CREATE FUNCTION provider_admission_reconcile_grants() RETURNS void LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$ DECLARE role_name text; BEGIN
 FOREACH role_name IN ARRAY ARRAY['aggro_api','aggro_indexer','aggro_authorizer'] LOOP
  IF EXISTS(SELECT FROM pg_roles WHERE rolname=role_name) THEN
   EXECUTE format('GRANT USAGE ON SCHEMA public TO %I',role_name);
   EXECUTE format('GRANT EXECUTE ON FUNCTION provider_request_reserve(text,text,text,smallint,integer),provider_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer),provider_admission_record(text,text,text,text,integer),provider_admission_cooldown(text,text,text,integer),provider_admission_metrics() TO %I',role_name);
  END IF;
 END LOOP;
 -- The read-only collector observes SQL evidence instead of making an extra
 -- live provider connection. It receives no reservation or mutation grants.
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_console_collector') THEN GRANT USAGE ON SCHEMA public TO aggro_console_collector; GRANT EXECUTE ON FUNCTION provider_admission_metrics() TO aggro_console_collector; END IF;
END $$;

REVOKE ALL ON FUNCTION provider_admission_reconcile_grants() FROM PUBLIC;
SELECT provider_admission_reconcile_grants();

CREATE TABLE provider_session_recoveries (
 network text NOT NULL,
 provider text NOT NULL,
 port_id text NOT NULL,
 token bigint NOT NULL,
 owner text NOT NULL,
 confirmation_sha256 text NOT NULL CHECK(confirmation_sha256 ~ '^[a-f0-9]{64}$'),
 confirmed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 confirming_role text NOT NULL,
 PRIMARY KEY(network,provider,port_id,token),
 FOREIGN KEY(network,provider,port_id) REFERENCES provider_admission_ports
);
REVOKE ALL ON provider_session_recoveries FROM PUBLIC;
CREATE FUNCTION provider_session_confirm_terminated(p_network text,p_provider text,p_port text,p_owner text,p_token bigint,p_peer_closed boolean,p_confirmation text)
RETURNS boolean LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$
DECLARE state public.provider_admission_ports; at timestamptz;
BEGIN
 IF p_peer_closed IS DISTINCT FROM true OR p_confirmation IS NULL OR p_confirmation !~ '^[a-f0-9]{64}$' THEN RAISE EXCEPTION 'physical termination confirmation is required'; END IF;
 SELECT * INTO state FROM public.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 at:=clock_timestamp();
 IF NOT FOUND OR state.lease_owner<>p_owner OR state.lease_token<>p_token OR state.lease_owner='' OR state.expires_at>at THEN RETURN false; END IF;
 INSERT INTO public.provider_session_recoveries(network,provider,port_id,token,owner,confirmation_sha256,confirming_role) VALUES(p_network,p_provider,p_port,p_token,p_owner,p_confirmation,session_user);
 UPDATE public.provider_admission_ports SET lease_owner='',usable_until=at,expires_at=at+interval '2 seconds' WHERE network=p_network AND provider=p_provider AND port_id=p_port;
 RETURN true;
END $$;
-- No service/collector grant: recovery requires the migration owner and a
-- separately reviewed physical peer/process termination receipt.
REVOKE ALL ON FUNCTION provider_session_confirm_terminated(text,text,text,text,bigint,boolean,text) FROM PUBLIC;
