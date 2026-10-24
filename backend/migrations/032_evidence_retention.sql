-- Immutable reference metadata remains SQL; only original hot byte copies may
-- be cleared by the explicitly enabled executor after backup + restore proof.
ALTER TABLE chain_history_datums ADD COLUMN archive_record_id bigint REFERENCES evidence_archive_records(id);
ALTER TABLE chain_history_datums ALTER COLUMN cbor DROP NOT NULL;
ALTER TABLE chain_history_datums ADD CONSTRAINT chain_history_datum_recovery CHECK(cbor IS NOT NULL OR archive_record_id IS NOT NULL);
CREATE TABLE evidence_archive_guard(id integer PRIMARY KEY CHECK(id=1));
INSERT INTO evidence_archive_guard VALUES(1);
CREATE TABLE evidence_archive_pins(
 owner_kind text NOT NULL CHECK(owner_kind IN('live-order','configuration','pending-quote','pending-submission','replay','repair','reader')),
 owner_id text NOT NULL, record_id bigint NOT NULL REFERENCES evidence_archive_records(id),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(owner_kind,owner_id,record_id)
);
CREATE TABLE evidence_archive_dependencies(
 parent_id bigint NOT NULL REFERENCES evidence_archive_records(id),
 child_id bigint NOT NULL REFERENCES evidence_archive_records(id),
 PRIMARY KEY(parent_id,child_id),CHECK(parent_id<>child_id)
);
CREATE INDEX evidence_archive_dependency_children ON evidence_archive_dependencies(child_id,parent_id);
CREATE TABLE evidence_archive_backups(
 id text PRIMARY KEY,receipt_sha256 text NOT NULL CHECK(receipt_sha256 ~ '^[0-9a-f]{64}$'),
 succeeded_at timestamptz NOT NULL,retained_until timestamptz NOT NULL,
 CHECK(retained_until>succeeded_at)
);
CREATE TABLE evidence_archive_backup_manifests(
 backup_id text NOT NULL REFERENCES evidence_archive_backups(id),
 manifest_sha256 text NOT NULL REFERENCES evidence_archive_manifests(sha256),
 PRIMARY KEY(backup_id,manifest_sha256)
);
CREATE TABLE evidence_archive_restore_proofs(
 backup_id text NOT NULL,manifest_sha256 text NOT NULL,
 proof_sha256 text NOT NULL CHECK(proof_sha256 ~ '^[0-9a-f]{64}$'),
 proven_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(backup_id,manifest_sha256),
 FOREIGN KEY(backup_id,manifest_sha256) REFERENCES evidence_archive_backup_manifests(backup_id,manifest_sha256)
);
CREATE TABLE evidence_archive_progress(name text PRIMARY KEY,cursor bigint NOT NULL DEFAULT 0,updated_at timestamptz NOT NULL DEFAULT clock_timestamp());

-- SHARE locks let producers proceed concurrently; the eviction transaction uses
-- FOR UPDATE on this same guard. Acquire before locking dependent table rows.
CREATE FUNCTION evidence_archive_write_guard() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,public AS $$ BEGIN
 PERFORM id FROM public.evidence_archive_guard WHERE id=1 FOR SHARE;
 RETURN NULL;
END $$;
REVOKE ALL ON FUNCTION evidence_archive_write_guard() FROM PUBLIC;
DO $$ DECLARE t text; BEGIN
 FOREACH t IN ARRAY ARRAY['indexer_jobs','queue_failures','index_sync_failures','chain_history_outputs','chain_history_transactions','chain_history_datums','chain_metadata_repair','listings','offers','loyalty_quotes','loyalty_candidates','fee_authorizations','evidence_archive_records','evidence_archive_observations','evidence_archive_pins','evidence_archive_dependencies','evidence_archive_backups','evidence_archive_backup_manifests'] LOOP
  EXECUTE format('CREATE TRIGGER evidence_archive_guard BEFORE INSERT OR UPDATE OR DELETE ON %I FOR EACH STATEMENT EXECUTE FUNCTION evidence_archive_write_guard()',t);
 END LOOP;
END $$;

CREATE FUNCTION evidence_archive_record_immutable() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 IF ROW(NEW.network,NEW.kind,NEW.hash,NEW.metadata,NEW.context,NEW.payload_sha256,NEW.payload_bytes) IS DISTINCT FROM ROW(OLD.network,OLD.kind,OLD.hash,OLD.metadata,OLD.context,OLD.payload_sha256,OLD.payload_bytes)
 OR (OLD.manifest_sha256 IS NOT NULL AND ROW(NEW.manifest_sha256,NEW.locator) IS DISTINCT FROM ROW(OLD.manifest_sha256,OLD.locator)) THEN
  RAISE EXCEPTION 'immutable archive record identity';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER evidence_archive_record_immutable BEFORE UPDATE ON evidence_archive_records FOR EACH ROW EXECUTE FUNCTION evidence_archive_record_immutable();
CREATE FUNCTION evidence_archive_manifest_immutable() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'immutable archive manifest or recovery reference'; END $$;
CREATE TRIGGER evidence_archive_manifest_immutable BEFORE UPDATE OR DELETE ON evidence_archive_manifests FOR EACH ROW EXECUTE FUNCTION evidence_archive_manifest_immutable();
CREATE TRIGGER evidence_archive_observation_immutable BEFORE UPDATE OR DELETE ON evidence_archive_observations FOR EACH ROW EXECUTE FUNCTION evidence_archive_manifest_immutable();
CREATE TRIGGER evidence_archive_restore_immutable BEFORE UPDATE OR DELETE ON evidence_archive_restore_proofs FOR EACH ROW EXECUTE FUNCTION evidence_archive_manifest_immutable();
CREATE TRIGGER evidence_archive_backup_immutable BEFORE UPDATE OR DELETE ON evidence_archive_backups FOR EACH ROW EXECUTE FUNCTION evidence_archive_manifest_immutable();
CREATE TRIGGER evidence_archive_coverage_immutable BEFORE UPDATE OR DELETE ON evidence_archive_backup_manifests FOR EACH ROW EXECUTE FUNCTION evidence_archive_manifest_immutable();

-- This boolean exposes no signer/quote contents to the indexer role. Unknown
-- replay scope and pending intent deliberately hold all candidate dependencies.
CREATE FUNCTION evidence_archive_pinned(target_id bigint) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,public AS $$
 WITH RECURSIVE ancestors(id) AS (
  SELECT target_id
  UNION SELECT d.parent_id FROM public.evidence_archive_dependencies d JOIN ancestors a ON a.id=d.child_id
 ) SELECT EXISTS(SELECT FROM public.evidence_archive_pins p JOIN ancestors a ON a.id=p.record_id)
 OR EXISTS(SELECT FROM public.evidence_archive_records r JOIN ancestors a ON a.id=r.id WHERE (
 (r.context->>'reason'='configuration' OR EXISTS(SELECT FROM public.evidence_archive_observations ob WHERE ob.record_id=r.id AND ob.context->>'reason'='configuration'))
  OR EXISTS(SELECT FROM public.chain_history_outputs o WHERE (o.transaction_id=r.context->>'transactionId' OR o.outref=r.context->>'outref' OR r.kind='datum' AND o.body->>'datum_hash'=r.hash) AND o.spent_slot IS NULL)
  OR EXISTS(SELECT FROM public.chain_history_transactions t WHERE t.reference_inputs IS NOT NULL AND t.reference_inputs @> jsonb_build_array(jsonb_build_object('txHash',r.context->>'transactionId')))
  OR EXISTS(SELECT FROM public.indexer_jobs j WHERE (j.finished_at IS NULL OR EXISTS(SELECT FROM public.queue_failures f WHERE f.job_id=j.id AND f.resolved_at IS NULL)) AND (j.waiting_datum_hash=r.hash OR j.payload->'match'->>'datum_hash'=r.hash OR j.payload->>'txHash'=r.context->>'transactionId' OR j.payload->>'kind' IN('chain-metadata-repair','history-replay','chain-replay','sync-market-policy')))
  OR EXISTS(SELECT FROM public.index_sync_failures f WHERE f.resolved_at IS NULL AND (f.body->>'datumHash'=r.hash OR f.entity_key=r.context->>'outref'))
  OR EXISTS(SELECT FROM public.chain_metadata_repair WHERE state<>'complete')
  OR EXISTS(SELECT FROM public.loyalty_quotes WHERE network=r.network AND expires_at>now() AND revoked_at IS NULL)
  OR EXISTS(SELECT FROM public.loyalty_candidates WHERE network=r.network AND status='pending')
  OR EXISTS(SELECT FROM public.fee_authorizations WHERE network=r.network AND state IN('pending','authorized'))
 ))
$$;
REVOKE ALL ON FUNCTION evidence_archive_pinned(bigint) FROM PUBLIC;

DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
  GRANT SELECT,UPDATE ON evidence_archive_guard TO aggro_indexer;
  GRANT SELECT,INSERT,UPDATE,DELETE ON evidence_archive_pins,evidence_archive_dependencies,evidence_archive_progress TO aggro_indexer;
  GRANT SELECT,INSERT ON evidence_archive_backups,evidence_archive_backup_manifests,evidence_archive_restore_proofs TO aggro_indexer;
  GRANT EXECUTE ON FUNCTION evidence_archive_pinned(bigint) TO aggro_indexer;
 END IF;
END $$;

-- Keep durable completion/claim/idempotency receipts. Prune bulky operational
-- detail only; row markers make each bounded pass resumable after interruption.
ALTER TABLE indexer_jobs ADD COLUMN detail_pruned_at timestamptz;
ALTER TABLE queue_failures ADD COLUMN detail_pruned_at timestamptz;
ALTER TABLE work_windows ADD COLUMN detail_pruned_at timestamptz;
CREATE INDEX indexer_jobs_detail_retention ON indexer_jobs(queue,finished_at,id) WHERE finished_at IS NOT NULL AND detail_pruned_at IS NULL;
CREATE INDEX queue_failures_detail_retention ON queue_failures(queue,resolved_at,job_id) WHERE resolved_at IS NOT NULL AND detail_pruned_at IS NULL;
CREATE INDEX work_windows_detail_retention ON work_windows(pipeline,completed_at,id) WHERE completed_at IS NOT NULL AND detail_pruned_at IS NULL;
CREATE TABLE evidence_archive_selection(name text PRIMARY KEY,after_hash text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT clock_timestamp());
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
  GRANT SELECT,INSERT,UPDATE ON evidence_archive_selection TO aggro_indexer;
 END IF;
END $$;

CREATE FUNCTION evidence_archive_operational_receipt(p jsonb) RETURNS jsonb LANGUAGE sql IMMUTABLE AS $$
 SELECT (p-'match'-'metadata') || CASE WHEN jsonb_typeof(p->'match')='object' THEN
 jsonb_build_object('evidenceReceipt',jsonb_strip_nulls(jsonb_build_object(
  'outref',(p->'match'->>'transaction_id')||'#'||(p->'match'->>'output_index'),
  'datumHash',p->'match'->>'datum_hash',
  'created',p->'match'->'created_at',
  'spent',p->'match'->'spent_at'
 ))) ELSE '{}'::jsonb END
$$;

-- A newly authenticated witness can revive a cold preimage even during an
-- object-store outage. The existing immutable digest authenticates its exact
-- bytes; do not change provenance/manifests or perform object I/O in this tx.
CREATE FUNCTION evidence_archive_datum_hot_mirror() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE raw bytea; expected text;
BEGIN
 IF NEW.cbor IS NOT NULL AND NEW.archive_record_id IS NOT NULL THEN
  raw:=decode(NEW.cbor,'hex');
  SELECT payload_sha256 INTO expected FROM evidence_archive_records WHERE id=NEW.archive_record_id AND kind='datum' AND hash=NEW.hash;
  IF expected IS NULL OR octet_length(raw) NOT BETWEEN 1 AND 8000000 OR encode(sha256(raw),'hex')<>expected THEN
   RAISE EXCEPTION 'revived datum conflicts with immutable archive evidence';
  END IF;
  UPDATE evidence_archive_records SET hot_payload=raw WHERE id=NEW.archive_record_id;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER evidence_archive_datum_hot_mirror BEFORE INSERT OR UPDATE OF cbor,archive_record_id ON chain_history_datums FOR EACH ROW EXECUTE FUNCTION evidence_archive_datum_hot_mirror();
