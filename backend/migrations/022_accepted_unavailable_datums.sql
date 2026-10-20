-- An explicit operator-reviewed disposition, never inferred from a provider miss.
-- Identity is per output AND hash: a new output sharing a hash still retries.
CREATE TABLE accepted_unavailable_datums (
  chain text NOT NULL DEFAULT 'cardano' CHECK (chain='cardano'),
  outref text PRIMARY KEY CHECK (outref ~ '^[0-9a-f]{64}#[0-9]+$'),
  datum_hash text NOT NULL CHECK (datum_hash ~ '^[0-9a-f]{64}$'),
  address text NOT NULL CHECK (length(address)>0),
  cohort text NOT NULL CHECK (length(cohort)>0),
  evidence text NOT NULL CHECK (length(evidence)>0),
  accepted_at timestamptz NOT NULL DEFAULT now(),
  revealed_at timestamptz
);
CREATE INDEX accepted_unavailable_datums_hash ON accepted_unavailable_datums(datum_hash);
ALTER TABLE indexer_jobs ADD COLUMN waiting_datum_outref text
  CHECK (waiting_datum_outref IS NULL OR waiting_datum_outref ~ '^[0-9a-f]{64}#[0-9]+$');

-- Only authenticated preimages are written to chain_history_datums. Consult the
-- cache on every admission, rather than a permanent flag that could lose a wake
-- racing a new job, restart or resync. Deleting evidence restores dormancy.
CREATE FUNCTION accepted_datum_pending(ref text, hash text) RETURNS boolean
LANGUAGE sql STABLE AS $$
 SELECT EXISTS(SELECT FROM public.accepted_unavailable_datums a
 WHERE a.outref=ref AND a.datum_hash=hash
 AND NOT EXISTS(SELECT FROM public.chain_history_datums d WHERE d.hash=a.datum_hash))
$$;
REVOKE ALL ON accepted_unavailable_datums FROM PUBLIC;
REVOKE ALL ON FUNCTION accepted_datum_pending(text,text) FROM PUBLIC;
DO $$ BEGIN
 IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_indexer') THEN
   GRANT SELECT,INSERT,UPDATE ON accepted_unavailable_datums TO aggro_indexer;
   GRANT EXECUTE ON FUNCTION accepted_datum_pending(text,text) TO aggro_indexer;
 END IF;
END $$;
