CREATE OR REPLACE FUNCTION operations.provider_ogmios_session_admit(p_action text, p_network text, p_provider text, p_port text, p_owner text, p_class smallint, p_token bigint, p_wait_ms integer, p_hold_ms integer, p_grace_ms integer) RETURNS TABLE(allowed boolean, token bigint, usable_ms integer, retry_after_ms integer, recovery boolean)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path TO 'pg_catalog', 'catalogue', 'application', 'operations', 'authorizer', 'console_auth', 'console_observe', 'pg_temp'
    AS $_$
DECLARE s operations.provider_admission_ports; e operations.provider_session_recovery_episodes; legacy record; at timestamptz; next_owner text; retry timestamptz; recent timestamptz[];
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
 -- Replacement reservations count across open AND resolved episodes. The
 -- predecessor's initial failure is not a replacement. Reservation, not dial
 -- success, consumes the budget; the existing port row lock serializes it.
 SELECT array_agg(x.started_at ORDER BY x.started_at DESC) INTO recent FROM (
  SELECT a.started_at FROM operations.provider_session_recovery_attempts a
  JOIN operations.provider_session_recovery_episodes h ON h.id=a.episode_id
  WHERE h.network=p_network AND h.provider=p_provider AND h.port_id=p_port
   AND a.token<>h.predecessor_token AND a.started_at>at-interval '24 hours'
  ORDER BY a.started_at DESC LIMIT 24
 ) x;
 retry:=greatest(CASE WHEN recent[6]>at-interval '1 hour' THEN recent[6]+interval '1 hour' ELSE at END,
                 CASE WHEN cardinality(recent)=24 THEN recent[24]+interval '24 hours' ELSE at END);
 IF retry>at THEN
  retry_after_ms:=greatest(1,least(300000,ceil(extract(epoch FROM retry-at)*1000)::integer));
  RETURN NEXT; RETURN;
 END IF;
 UPDATE operations.provider_admission_ports SET lease_owner='' WHERE network=p_network AND provider=p_provider AND port_id=p_port;
 SELECT * INTO legacy FROM operations.provider_session_admit_conservative('take',p_network,p_provider,p_port,p_owner,p_class,p_token,p_wait_ms,p_hold_ms,p_grace_ms);
 IF NOT legacy.allowed THEN
  UPDATE operations.provider_admission_ports SET lease_owner=s.lease_owner,usable_until=s.usable_until,expires_at=s.expires_at WHERE network=p_network AND provider=p_provider AND port_id=p_port;
  retry_after_ms:=legacy.retry_after_ms; RETURN NEXT; RETURN;
 END IF;
 INSERT INTO operations.provider_session_recovery_attempts(episode_id,token,owner,started_at) VALUES(e.id,legacy.token,p_owner,at);
 UPDATE operations.provider_session_recovery_episodes SET attempts=attempts+1,state='connecting',candidate_owner=p_owner,candidate_token=legacy.token,updated_at=clock_timestamp() WHERE id=e.id;
 allowed:=true; token:=legacy.token; usable_ms:=legacy.usable_ms; retry_after_ms:=0; recovery:=true; RETURN NEXT;
END $_$;
