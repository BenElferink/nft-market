-- Reviewed operator commands use fixed capabilities, never business-table DML.
-- The separate legacy schema-owner connection retains its existing authority.
-- Keep the existing mirror's byte checks while making it safe when invoked
-- inside a definer whose path intentionally excludes application/temp schemas.
CREATE OR REPLACE FUNCTION public.evidence_archive_datum_hot_mirror() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
DECLARE raw bytea; expected text;
BEGIN
 IF NEW.cbor IS NOT NULL AND NEW.archive_record_id IS NOT NULL THEN
  raw:=decode(NEW.cbor,'hex');
  SELECT payload_sha256 INTO expected FROM public.evidence_archive_records WHERE id=NEW.archive_record_id AND kind='datum' AND hash=NEW.hash;
  IF expected IS NULL OR octet_length(raw) NOT BETWEEN 1 AND 8000000 OR encode(sha256(raw),'hex')<>expected THEN RAISE EXCEPTION 'revived datum conflicts with immutable archive evidence'; END IF;
  UPDATE public.evidence_archive_records SET hot_payload=raw WHERE id=NEW.archive_record_id;
 END IF;
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION public.evidence_archive_datum_hot_mirror() FROM PUBLIC;

CREATE FUNCTION public.operator_assert_repair(p_owner text,p_token bigint) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 IF p_owner='' AND p_token=0 AND session_user=pg_get_userbyid((SELECT relowner FROM pg_class WHERE oid='public.loyalty_programs'::regclass)) THEN RETURN; END IF;
 PERFORM public.maintenance_assert_owner('repair',p_owner,p_token);
END $$;

CREATE FUNCTION public.operator_loyalty_point(p_program text,p_network text,p_slot bigint,p_hash text,p_rewind boolean,p_owner text,p_token bigint) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE actual bigint; actual_hash text; activation bigint; activation_hash text;
BEGIN
 IF p_program IS NULL OR length(p_program) NOT BETWEEN 1 AND 120 OR p_network IS NULL OR p_network NOT IN('mainnet','preprod','preview') OR p_slot IS NULL OR p_slot<1 OR p_hash IS NULL OR p_hash !~ '^[0-9a-f]{64}$' OR p_rewind IS NULL THEN RAISE EXCEPTION 'invalid loyalty command target'; END IF;
 PERFORM public.operator_assert_repair(p_owner,p_token);
 SELECT slot,block_hash INTO actual,actual_hash FROM public.chain_history_cursor WHERE chain='cardano' FOR UPDATE;
 IF NOT FOUND OR actual<>p_slot OR actual_hash<>p_hash THEN RAISE EXCEPTION 'history cursor advanced; recheck the activation point'; END IF;
 IF p_rewind THEN
  SELECT activation_slot,loyalty_programs.activation_hash INTO activation,activation_hash FROM public.loyalty_programs WHERE id=p_program AND network=p_network AND enabled AND health='suspended' FOR UPDATE;
  IF NOT FOUND THEN RAISE EXCEPTION 'rewind requires the enabled suspended program'; END IF;
  IF p_slot<activation THEN RAISE EXCEPTION 'rewind point precedes immutable program activation'; END IF;
  IF p_slot=activation AND p_hash<>activation_hash THEN RAISE EXCEPTION 'immutable program activation block was rolled back'; END IF;
  DELETE FROM public.loyalty_credits WHERE network=p_network AND slot>p_slot;
  UPDATE public.loyalty_candidates SET status='pending',stable_slot=NULL,stable_hash=NULL WHERE network=p_network AND stable_slot>p_slot;
  UPDATE public.loyalty_programs SET health='suspended',stable_slot=p_slot,stable_hash=p_hash,stable_updated_at=NULL WHERE network=p_network AND enabled;
  UPDATE public.loyalty_programs SET health='healthy',stable_updated_at=clock_timestamp() WHERE id=p_program AND network=p_network;
 ELSE
  INSERT INTO public.loyalty_programs(id,network,activation_slot,activation_hash,enabled,health,stable_slot,stable_hash,stable_updated_at) VALUES(p_program,p_network,p_slot,p_hash,true,'healthy',p_slot,p_hash,clock_timestamp());
 END IF;
END $$;

-- Locks only the same bounded output-dependent queue rows as the Go dry run.
-- No claim, payload, cursor, completion or retry field is changed.
CREATE FUNCTION public.operator_lock_datum_claims(p_refs text[]) RETURNS TABLE(active boolean)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 IF p_refs IS NULL OR cardinality(p_refs) NOT BETWEEN 1 AND 10000 OR EXISTS(SELECT FROM unnest(p_refs) r WHERE r IS NULL OR r !~ '^[0-9a-f]{64}#(0|[1-9][0-9]*)$') THEN RAISE EXCEPTION 'invalid accepted datum references'; END IF;
 RETURN QUERY SELECT COALESCE(j.locked_until>clock_timestamp(),false) FROM public.indexer_jobs j WHERE j.finished_at IS NULL AND ((j.queue='market-indexer-item' AND j.idempotency_key IN(SELECT 'market-datum:'||unnest(p_refs))) OR j.waiting_datum_outref IN(SELECT unnest(p_refs)) OR ((j.payload->'match'->>'transaction_id')||'#'||(j.payload->'match'->>'output_index') IN(SELECT unnest(p_refs)))) ORDER BY j.id FOR UPDATE OF j;
END $$;

-- Private per-record checks run only behind the public bounded manifest helper.
CREATE FUNCTION public.operator_accept_datum_record(p_ref text,p_hash text,p_address text,p_cohort text,p_evidence text,p_evidence_sha256 text,p_has_bytes boolean) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE retained jsonb; existing public.accepted_unavailable_datums; evidence_ref text; bytes_present boolean;
BEGIN
 IF p_ref IS NULL OR p_ref !~ '^[0-9a-f]{64}#(0|[1-9][0-9]*)$' OR p_hash IS NULL OR p_hash !~ '^[0-9a-f]{64}$' OR p_address IS NULL OR p_address NOT LIKE 'addr1%' OR length(p_address)>200 OR p_cohort IS NULL OR length(p_cohort) NOT BETWEEN 1 AND 128 OR p_evidence IS NULL OR p_evidence NOT LIKE 'https://linear.app/%' OR length(p_evidence)>1024 OR p_evidence_sha256 IS NULL OR p_evidence_sha256 !~ '^[0-9a-f]{64}$' OR p_has_bytes IS NULL THEN RAISE EXCEPTION 'invalid accepted datum target or review'; END IF;
 SELECT body INTO retained FROM public.chain_history_outputs WHERE outref=p_ref;
 IF NOT FOUND OR (retained->>'transaction_id')||'#'||(retained->>'output_index') IS DISTINCT FROM p_ref OR retained->>'address' IS DISTINCT FROM p_address OR retained->>'datum_hash' IS DISTINCT FROM p_hash THEN RAISE EXCEPTION 'accepted datum retained identity differs'; END IF;
 IF NOT EXISTS(SELECT FROM public.index_sync_failures WHERE id='market-datum:'||p_ref AND chain='cardano' AND pipeline='market' AND entity_type='market_datum' AND entity_key=p_ref AND venue_address=p_address AND body->>'datumHash'=p_hash) THEN RAISE EXCEPTION 'accepted datum lacks retained failure evidence'; END IF;
 SELECT EXISTS(SELECT FROM public.chain_history_datums WHERE hash=p_hash AND cbor IS NOT NULL) INTO bytes_present;
 IF bytes_present<>p_has_bytes THEN RAISE EXCEPTION 'accepted datum bytes changed; repeat verification'; END IF;
 evidence_ref:=p_evidence||' sha256:'||p_evidence_sha256;
 SELECT * INTO existing FROM public.accepted_unavailable_datums WHERE outref=p_ref;
 IF FOUND THEN
  IF ROW(existing.datum_hash,existing.address,existing.cohort,existing.evidence) IS DISTINCT FROM ROW(p_hash,p_address,p_cohort,evidence_ref) THEN RAISE EXCEPTION 'conflicting accepted entry'; END IF;
  RETURN;
 END IF;
 INSERT INTO public.accepted_unavailable_datums(outref,datum_hash,address,cohort,evidence,revealed_at) VALUES(p_ref,p_hash,p_address,p_cohort,evidence_ref,CASE WHEN bytes_present THEN now() ELSE NULL END);
END $$;

CREATE FUNCTION public.operator_accept_datums(p_entries jsonb,p_cohort text,p_evidence text,p_evidence_sha256 text,p_owner text,p_token bigint) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE refs text[]; entry jsonb; live boolean;
BEGIN
 IF p_entries IS NULL OR jsonb_typeof(p_entries)<>'array' OR jsonb_array_length(p_entries) NOT BETWEEN 1 AND 10000 OR octet_length(p_entries::text)>8000000 THEN RAISE EXCEPTION 'invalid accepted datum batch'; END IF;
 PERFORM public.operator_assert_repair(p_owner,p_token);
 SELECT array_agg(e->>'outref') INTO refs FROM jsonb_array_elements(p_entries) e;
 FOR live IN SELECT active FROM public.operator_lock_datum_claims(refs) LOOP
  IF live THEN RAISE EXCEPTION 'accepted entry has an active queue claim; wait for ordinary completion'; END IF;
 END LOOP;
 FOR entry IN SELECT * FROM jsonb_array_elements(p_entries) LOOP
  IF jsonb_typeof(entry)<>'object' OR jsonb_typeof(entry->'hasBytes') IS DISTINCT FROM 'boolean' THEN RAISE EXCEPTION 'invalid accepted datum entry'; END IF;
  PERFORM public.operator_accept_datum_record(entry->>'outref',entry->>'hash',entry->>'address',p_cohort,p_evidence,p_evidence_sha256,(entry->>'hasBytes')::boolean);
 END LOOP;
END $$;

CREATE FUNCTION public.operator_queue_kick(p_pipeline text) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE affected bigint; queue_name text;
BEGIN
 IF p_pipeline IS NULL OR p_pipeline NOT IN('chain','market') THEN RAISE EXCEPTION 'pipeline must be chain or market'; END IF;
 queue_name:=CASE WHEN p_pipeline='chain' THEN 'chain-indexer-discover' ELSE 'market-indexer' END;
 INSERT INTO public.indexer_jobs(queue,payload,idempotency_key,run_at) VALUES(queue_name,jsonb_build_object('kind',p_pipeline||'-start'),p_pipeline||'-start',now()) ON CONFLICT(idempotency_key) WHERE idempotency_key IS NOT NULL AND finished_at IS NULL DO NOTHING;
 GET DIAGNOSTICS affected=ROW_COUNT;
 RETURN affected=1;
END $$;

-- Operator archive reads can restore only the immutable original datum copy.
-- They cannot create evidence, change locators, invent proofs or evict bytes.
CREATE TABLE public.operator_archive_readers(owner text PRIMARY KEY CHECK(owner ~ '^reader:[0-9a-f]{32}$'),role_name name NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp());
REVOKE ALL ON public.operator_archive_readers FROM PUBLIC;
CREATE FUNCTION public.operator_restore_datum(p_network text,p_id bigint,p_cbor text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE r public.evidence_archive_records; raw bytea; affected bigint;
BEGIN
 IF p_network IS NULL OR p_network NOT IN('mainnet','preprod','preview') OR p_id IS NULL OR p_id<1 OR p_cbor IS NULL OR length(p_cbor) NOT BETWEEN 2 AND 16000000 OR p_cbor !~ '^([0-9a-f]{2})+$' THEN RAISE EXCEPTION 'invalid operator datum restoration'; END IF;
 PERFORM id FROM public.evidence_archive_guard WHERE id=1 FOR SHARE;
 SELECT * INTO r FROM public.evidence_archive_records WHERE id=p_id AND network=p_network AND kind='datum' AND legacy_datum_hash=hash;
 IF NOT FOUND THEN RAISE EXCEPTION 'operator archive datum identity differs'; END IF;
 raw:=decode(p_cbor,'hex');
 IF octet_length(raw)<>r.payload_bytes OR encode(sha256(raw),'hex')<>r.payload_sha256 THEN RAISE EXCEPTION 'operator archive original bytes differ'; END IF;
 INSERT INTO public.chain_history_datums(hash,cbor) VALUES(r.hash,p_cbor) ON CONFLICT DO NOTHING;
 UPDATE public.chain_history_datums SET cbor=p_cbor,archive_record_id=p_id WHERE hash=r.hash AND (cbor IS NULL OR decode(cbor,'hex')=raw) AND (archive_record_id IS NULL OR archive_record_id=p_id);
 GET DIAGNOSTICS affected=ROW_COUNT;
 IF affected<>1 THEN RAISE EXCEPTION 'operator archive hot datum conflicts'; END IF;
END $$;
CREATE FUNCTION public.operator_pin_reader(p_network text,p_owner text,p_ids bigint[]) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE total integer; cold boolean; wrong boolean; pin_role name;
BEGIN
 IF p_network IS NULL OR p_network NOT IN('mainnet','preprod','preview') OR p_owner IS NULL OR p_owner !~ '^reader:[0-9a-f]{32}$' OR p_ids IS NULL OR cardinality(p_ids) NOT BETWEEN 1 AND 8192 OR EXISTS(SELECT FROM unnest(p_ids) id WHERE id IS NULL OR id<1) THEN RAISE EXCEPTION 'invalid operator reader pin'; END IF;
 PERFORM id FROM public.evidence_archive_guard WHERE id=1 FOR SHARE;
 IF (SELECT count(*) FROM public.evidence_archive_records WHERE id=ANY(p_ids) AND network=p_network AND kind='datum' AND legacy_datum_hash=hash)<>(SELECT count(DISTINCT id) FROM unnest(p_ids) id) THEN RAISE EXCEPTION 'operator reader pin identity differs'; END IF;
 WITH RECURSIVE deps(id) AS(SELECT unnest(p_ids) UNION SELECT d.child_id FROM public.evidence_archive_dependencies d JOIN deps p ON d.parent_id=p.id), bounded AS(SELECT id FROM deps LIMIT 8193)
 SELECT count(*),bool_or(r.hot_payload IS NULL),bool_or(r.network<>p_network) INTO total,cold,wrong FROM bounded b JOIN public.evidence_archive_records r ON r.id=b.id;
 IF total>8192 OR cold OR wrong THEN RAISE EXCEPTION 'operator reader dependency needs verified hydration or exceeds bound'; END IF;
 INSERT INTO public.operator_archive_readers(owner,role_name) VALUES(p_owner,session_user) ON CONFLICT DO NOTHING;
 SELECT role_name INTO pin_role FROM public.operator_archive_readers WHERE owner=p_owner FOR UPDATE;
 IF pin_role<>session_user THEN RAISE EXCEPTION 'operator reader owner differs'; END IF;
 INSERT INTO public.evidence_archive_pins(owner_kind,owner_id,record_id) SELECT 'reader',p_owner,id FROM unnest(p_ids) id ON CONFLICT DO NOTHING;
END $$;
CREATE FUNCTION public.operator_release_reader(p_owner text) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
BEGIN
 IF p_owner IS NULL OR p_owner !~ '^reader:[0-9a-f]{32}$' THEN RAISE EXCEPTION 'invalid operator reader owner'; END IF;
 PERFORM owner FROM public.operator_archive_readers WHERE owner=p_owner AND role_name=session_user FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'operator reader owner differs'; END IF;
 DELETE FROM public.evidence_archive_pins WHERE owner_kind='reader' AND owner_id=p_owner;
 DELETE FROM public.operator_archive_readers WHERE owner=p_owner AND role_name=session_user;
END $$;

REVOKE ALL ON FUNCTION public.operator_assert_repair(text,bigint),public.operator_loyalty_point(text,text,bigint,text,boolean,text,bigint),public.operator_lock_datum_claims(text[]),public.operator_accept_datum_record(text,text,text,text,text,text,boolean),public.operator_accept_datums(jsonb,text,text,text,text,bigint),public.operator_queue_kick(text),public.operator_restore_datum(text,bigint,text),public.operator_pin_reader(text,text,bigint[]),public.operator_release_reader(text) FROM PUBLIC;
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_operator') THEN
  GRANT USAGE ON SCHEMA public TO aggro_operator;
  GRANT SELECT(chain,slot,block_hash,covered_slot,watch_hash) ON public.chain_history_cursor TO aggro_operator;
  GRANT SELECT(chain,slot,block_hash) ON public.block_cursors TO aggro_operator;
  GRANT SELECT(chain,address,body) ON public.discover_addresses TO aggro_operator;
  GRANT SELECT(state) ON public.chain_metadata_repair TO aggro_operator;
  GRANT SELECT(completed_at,start_slot) ON public.work_windows TO aggro_operator;
  GRANT SELECT(chain,assets_complete,catalog_gap_parked,policy_locked,catalog_cursor_slot) ON public.collections TO aggro_operator;
  GRANT SELECT(id,chain,pipeline,entity_type,entity_key,venue_address,body,resolved_at) ON public.index_sync_failures TO aggro_operator;
  GRANT SELECT(resolved_at) ON public.queue_failures TO aggro_operator;
  GRANT SELECT(id) ON public.listings,public.offers TO aggro_operator;
  GRANT SELECT(outref) ON public.spent_market_outputs TO aggro_operator;
  GRANT SELECT(chain,collection_policy_id,price_lovelace) ON public.sales TO aggro_operator;
  GRANT SELECT(chain,policy_id,volume_lovelace) ON public.market_volume_totals TO aggro_operator;
  GRANT SELECT(unit) ON public.assets TO aggro_operator;
  GRANT SELECT(outref,body) ON public.chain_history_outputs TO aggro_operator;
  GRANT SELECT(hash,cbor) ON public.chain_history_datums TO aggro_operator;
  GRANT SELECT(outref,datum_hash,address,cohort,evidence) ON public.accepted_unavailable_datums TO aggro_operator;
  GRANT SELECT(id,network,kind,hash,legacy_datum_hash,metadata,context,hot_payload,locator,manifest_sha256) ON public.evidence_archive_records TO aggro_operator;
  GRANT SELECT(sha256,body) ON public.evidence_archive_manifests TO aggro_operator;
  GRANT EXECUTE ON FUNCTION public.provider_request_reserve(text,text,text,smallint,integer),public.provider_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer),public.provider_admission_record(text,text,text,text,integer),public.provider_admission_cooldown(text,text,text,integer),public.suspend_loyalty_program(text) TO aggro_operator;
  GRANT EXECUTE ON FUNCTION public.operator_loyalty_point(text,text,bigint,text,boolean,text,bigint),public.operator_lock_datum_claims(text[]),public.operator_accept_datums(jsonb,text,text,text,text,bigint),public.operator_queue_kick(text),public.operator_restore_datum(text,bigint,text),public.operator_pin_reader(text,text,bigint[]),public.operator_release_reader(text) TO aggro_operator;
 END IF;
END $$;
