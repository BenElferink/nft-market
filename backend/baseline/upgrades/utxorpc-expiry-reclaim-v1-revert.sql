CREATE OR REPLACE FUNCTION operations.provider_session_admit(p_action text, p_network text, p_provider text, p_port text, p_owner text, p_class smallint, p_token bigint, p_wait_ms integer, p_hold_ms integer, p_grace_ms integer) RETURNS TABLE(allowed boolean, token bigint, usable_ms integer, retry_after_ms integer)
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
