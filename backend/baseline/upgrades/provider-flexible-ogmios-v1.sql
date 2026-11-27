-- Ogmios admission for a paid plan with several concurrent connections (#365).
-- Additive: one new function; every existing admission routine is unchanged, so
-- images that only know the Free plan keep their exact-body verification.
--
-- A port with p_slots concurrent connections is p_slots independent rows of
-- operations.provider_admission_ports. Slot 0 is the port's own row, the one the
-- Free routine fences; slot k>0 is a derived digest of it. Each slot holds at
-- most one owner. A slot whose owner released, or whose owner expired after its
-- usable deadline and reconnect grace, is free at once: there is no recovery
-- episode, replacement budget or five-minute escalation, because a lingering
-- socket of a dead owner fits within the plan's spare connections. An open
-- episode left on a slot by the Free routine is resolved when the slot is taken.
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
   UPDATE operations.provider_admission_ports SET lease_owner='',usable_until=at,expires_at=at WHERE network=p_network AND provider=p_provider AND port_id=v_slot_id;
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
