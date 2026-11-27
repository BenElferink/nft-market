-- Ogmios admission for a paid plan with several concurrent connections (#365).
-- Additive: one new function; every existing admission routine is unchanged, so
-- images that only know the Free plan keep their exact-body verification.
--
-- A port with p_slots concurrent connections is p_slots independent rows of
-- operations.provider_admission_ports. Slot 0 is the port's own row, the one the
-- Free routine fences; slot k>0 is a derived digest of it. Each slot holds at
-- most one owner. A slot is free again once its owner released, or expired, and
-- the reconnect grace passed: there is no recovery episode, replacement budget or
-- five-minute escalation. A socket the provider still counts after that grace
-- can make one connection too many; the provider then answers 429, which sets
-- the shared thirty-second cooldown rather than a multi-hour stall. An open
-- episode left on a slot by the Free routine is resolved when the slot is taken
-- or released.
-- The port's shared cooldown (a provider 429, or the client's short failure
-- backoff) still defers every take.
CREATE FUNCTION operations.provider_ogmios_flexible_admit(p_action text, p_network text, p_provider text, p_port text, p_slots smallint, p_slot smallint, p_owner text, p_class smallint, p_token bigint, p_hold_ms integer, p_grace_ms integer) RETURNS TABLE(allowed boolean, slot smallint, token bigint, usable_ms integer, retry_after_ms integer)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE s operations.provider_admission_ports; at timestamptz; v_slot_id text; soonest timestamptz;
BEGIN
 IF p_action IS NULL OR p_action NOT IN ('take','check','release') OR p_network IS NULL OR p_network NOT IN ('mainnet','preprod','preview') OR p_provider IS DISTINCT FROM 'ogmios' OR p_port IS NULL OR p_port !~ '^[a-f0-9]{64}$' OR p_slots IS NULL OR p_slots NOT BETWEEN 2 AND 5 OR p_slot IS NULL OR p_slot<0 OR p_slot>=p_slots OR p_owner IS NULL OR p_owner !~ '^[a-f0-9]{32}$' OR p_class IS NULL OR p_class NOT BETWEEN 0 AND 4 OR p_token IS NULL OR p_token<0 OR p_hold_ms IS NULL OR p_hold_ms NOT BETWEEN 100 AND 8000 OR p_grace_ms IS NULL OR p_grace_ms NOT BETWEEN 2000 AND 5000 THEN RAISE EXCEPTION 'invalid flexible Ogmios session admission'; END IF;
 at:=clock_timestamp(); allowed:=false; slot:=p_slot; token:=0; usable_ms:=0; retry_after_ms:=100;
 IF p_action IN ('check','release') THEN
  v_slot_id:=CASE WHEN p_slot=0 THEN p_port ELSE encode(sha256(convert_to(p_port||':ogmios-slot:'||p_slot,'UTF8')),'hex') END;
  SELECT * INTO s FROM operations.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=v_slot_id FOR UPDATE;
  IF NOT FOUND OR s.lease_owner<>p_owner OR s.lease_token<>p_token THEN RETURN NEXT; RETURN; END IF;
  token:=s.lease_token;
  IF p_action='check' THEN
   allowed:=s.usable_until>at;
   IF allowed THEN usable_ms:=greatest(1,floor(extract(epoch FROM s.usable_until-at)*1000)::integer); END IF;
  ELSE
   -- Keep the reconnect grace, as Free does, so the closing socket retires
   -- before the slot is dialed again. A Free routine that opened an episode on
   -- this row after the owner overran its deadline would otherwise find no
   -- logical owner: close that episode with the release.
   UPDATE operations.provider_session_recovery_episodes SET state='resolved',resolved_at=at,updated_at=at
    WHERE network=p_network AND provider=p_provider AND port_id=v_slot_id AND resolved_at IS NULL;
   UPDATE operations.provider_admission_ports SET lease_owner='',usable_until=at,expires_at=at+make_interval(secs=>p_grace_ms/1000.0) WHERE network=p_network AND provider=p_provider AND port_id=v_slot_id;
   allowed:=true;
  END IF;
  RETURN NEXT; RETURN;
 END IF;
 -- take: the base row carries the shared cooldown and the rejection counter.
 INSERT INTO operations.provider_admission_ports(network,provider,port_id) VALUES(p_network,p_provider,p_port) ON CONFLICT DO NOTHING;
 SELECT * INTO s FROM operations.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port;
 IF NOT FOUND THEN RAISE EXCEPTION 'provider port network mismatch'; END IF;
 IF s.cooldown_until>at THEN
  retry_after_ms:=greatest(1,least(60000,ceil(extract(epoch FROM s.cooldown_until-at)*1000)::integer));
  RETURN NEXT; RETURN;
 END IF;
 FOR k IN 0..p_slots-1 LOOP
  v_slot_id:=CASE WHEN k=0 THEN p_port ELSE encode(sha256(convert_to(p_port||':ogmios-slot:'||k,'UTF8')),'hex') END;
  INSERT INTO operations.provider_admission_ports(network,provider,port_id) VALUES(p_network,p_provider,v_slot_id) ON CONFLICT DO NOTHING;
  -- Rows are locked in slot order; a slot another take holds is skipped.
  SELECT * INTO s FROM operations.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=v_slot_id FOR UPDATE SKIP LOCKED;
  CONTINUE WHEN NOT FOUND;
  IF s.expires_at<=at THEN
   UPDATE operations.provider_session_recovery_episodes SET state='resolved',resolved_at=at,updated_at=at
    WHERE network=p_network AND provider=p_provider AND port_id=v_slot_id AND resolved_at IS NULL;
   UPDATE operations.provider_admission_ports SET lease_owner=p_owner,lease_token=lease_token+1,lease_class=p_class,last_class=p_class,
    usable_until=at+make_interval(secs=>p_hold_ms/1000.0),expires_at=at+make_interval(secs=>(p_hold_ms+p_grace_ms)/1000.0),sessions_admitted=sessions_admitted+1
    WHERE network=p_network AND provider=p_provider AND port_id=v_slot_id RETURNING lease_token INTO token;
   allowed:=true; slot:=k; usable_ms:=p_hold_ms; retry_after_ms:=0;
   RETURN NEXT; RETURN;
  END IF;
  soonest:=least(coalesce(soonest,s.expires_at),s.expires_at);
 END LOOP;
 UPDATE operations.provider_admission_ports SET sessions_rejected=sessions_rejected+1 WHERE network=p_network AND provider=p_provider AND port_id=p_port;
 -- Any holder may release before its expiry: poll briefly rather than sleep
 -- until the soonest expiry.
 IF soonest IS NOT NULL THEN retry_after_ms:=greatest(1,least(250,ceil(extract(epoch FROM soonest-at)*1000)::integer)); END IF;
 RETURN NEXT;
END $_$;
REVOKE ALL ON FUNCTION operations.provider_ogmios_flexible_admit(text,text,text,text,smallint,smallint,text,smallint,bigint,integer,integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION operations.provider_ogmios_flexible_admit(text,text,text,text,smallint,smallint,text,smallint,bigint,integer,integer) TO aggro_render_broker;

-- Kupo and UTxO RPC on Flexible (#365): up to twenty requests per second per
-- port. The Free routine's windows live on the port row, whose CHECK holds each
-- at five; the paid windows live in their own table so neither the row, its
-- CHECK nor the Free routine changes. The port row still carries the shared
-- cooldown and the metrics counters. Class reservations follow the Free rules
-- relative to the limit: anonymous and batch work leave two positions,
-- ingestion and foreground work each leave one for the other.
CREATE TABLE operations.provider_request_windows (
 network text NOT NULL,
 provider text NOT NULL,
 port_id text NOT NULL,
 request_times timestamptz[] NOT NULL DEFAULT '{}',
 public_times timestamptz[] NOT NULL DEFAULT '{}',
 ingestion_times timestamptz[] NOT NULL DEFAULT '{}',
 foreground_times timestamptz[] NOT NULL DEFAULT '{}',
 CONSTRAINT provider_request_windows_pkey PRIMARY KEY (network, provider, port_id),
 CONSTRAINT provider_request_windows_bounds CHECK (cardinality(request_times)<=20 AND cardinality(public_times)<=20 AND cardinality(ingestion_times)<=20 AND cardinality(foreground_times)<=20)
);
REVOKE ALL ON operations.provider_request_windows FROM PUBLIC;
GRANT SELECT ON operations.provider_request_windows TO aggro_render_backup;
CREATE FUNCTION operations.provider_request_reserve_flexible(p_network text, p_provider text, p_port text, p_class smallint, p_limit integer) RETURNS TABLE(allowed boolean, retry_after_ms integer)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE port operations.provider_admission_ports; w operations.provider_request_windows; at timestamptz; used timestamptz[]; low_used timestamptz[]; ingest_used timestamptz[]; foreground_used timestamptz[]; retry timestamptz;
BEGIN
 IF p_network IS NULL OR p_network NOT IN ('mainnet','preprod','preview') OR p_provider IS NULL OR p_provider NOT IN ('kupo','utxorpc') OR p_port IS NULL OR p_port !~ '^[a-f0-9]{64}$' OR p_class IS NULL OR p_class NOT BETWEEN 0 AND 4 OR p_limit IS NULL OR p_limit NOT BETWEEN 1 AND 20 THEN RAISE EXCEPTION 'invalid flexible provider admission request'; END IF;
 INSERT INTO operations.provider_admission_ports(network,provider,port_id) VALUES(p_network,p_provider,p_port) ON CONFLICT DO NOTHING;
 SELECT * INTO port FROM operations.provider_admission_ports WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'provider port network mismatch'; END IF;
 INSERT INTO operations.provider_request_windows(network,provider,port_id) VALUES(p_network,p_provider,p_port) ON CONFLICT DO NOTHING;
 SELECT * INTO w FROM operations.provider_request_windows WHERE network=p_network AND provider=p_provider AND port_id=p_port FOR UPDATE;
 at:=clock_timestamp();
 SELECT coalesce(array_agg(t ORDER BY t),'{}') INTO used FROM unnest(w.request_times) t WHERE t>at-interval '1 second';
 SELECT coalesce(array_agg(t ORDER BY t),'{}') INTO low_used FROM unnest(w.public_times) t WHERE t>at-interval '1 second';
 SELECT coalesce(array_agg(t ORDER BY t),'{}') INTO ingest_used FROM unnest(w.ingestion_times) t WHERE t>at-interval '1 second';
 SELECT coalesce(array_agg(t ORDER BY t),'{}') INTO foreground_used FROM unnest(w.foreground_times) t WHERE t>at-interval '1 second';
 retry:=at;
 IF cardinality(used)>=p_limit THEN retry:=greatest(retry,used[cardinality(used)-p_limit+1]+interval '1 second'); END IF;
 IF p_class>=3 AND cardinality(low_used)>=greatest(1,p_limit-2) THEN retry:=greatest(retry,low_used[cardinality(low_used)-greatest(1,p_limit-2)+1]+interval '1 second'); END IF;
 IF p_class=0 AND cardinality(ingest_used)>=greatest(1,p_limit-1) THEN retry:=greatest(retry,ingest_used[cardinality(ingest_used)-greatest(1,p_limit-1)+1]+interval '1 second'); END IF;
 IF p_class<>0 AND cardinality(foreground_used)>=greatest(1,p_limit-1) THEN retry:=greatest(retry,foreground_used[cardinality(foreground_used)-greatest(1,p_limit-1)+1]+interval '1 second'); END IF;
 retry:=greatest(retry,port.cooldown_until);
 allowed:=retry<=at;
 UPDATE operations.provider_request_windows SET request_times=CASE WHEN allowed THEN array_append(used,at) ELSE used END,
 public_times=CASE WHEN allowed AND p_class>=3 THEN array_append(low_used,at) ELSE low_used END,
 ingestion_times=CASE WHEN allowed AND p_class=0 THEN array_append(ingest_used,at) ELSE ingest_used END,
 foreground_times=CASE WHEN allowed AND p_class<>0 THEN array_append(foreground_used,at) ELSE foreground_used END
 WHERE network=p_network AND provider=p_provider AND port_id=p_port;
 UPDATE operations.provider_admission_ports SET requests_admitted=requests_admitted+CASE WHEN allowed THEN 1 ELSE 0 END,
 protocol_calls=protocol_calls+CASE WHEN allowed THEN 1 ELSE 0 END,
 requests_rejected=requests_rejected+CASE WHEN allowed THEN 0 ELSE 1 END
 WHERE network=p_network AND provider=p_provider AND port_id=p_port;
 retry_after_ms:=CASE WHEN allowed THEN 0 ELSE greatest(1,ceil(extract(epoch FROM retry-at)*1000)::integer) END;
 RETURN NEXT;
END $_$;
REVOKE ALL ON FUNCTION operations.provider_request_reserve_flexible(text,text,text,smallint,integer) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION operations.provider_request_reserve_flexible(text,text,text,smallint,integer) TO aggro_render_broker;
