# Restricted operator command capabilities

Cloud Run operator commands use the reviewed `aggro_operator` login with a
one-connection pool. Install migrations038 and039 using the separately reviewed
schema-owning migration identity before running these commands. There is no
credential fallback to that identity. The explicit legacy schema-owner DSN is
a separate operator workflow with its existing authority.

The [maintenance contract](operator-maintenance.md) defines command ownership,
failure recovery and writer quiescence. A durable maintenance owner prevents
capacity changes; it does not stop indexer/application writers.

## Command boundary

| Command | Read capability | Mutation capability |
| --- | --- | --- |
| `chain-check` | Configured provider identity, protocol and tip | Fixed shared provider admission accounting only |
| `replay-check SLOT` | Explicit columns for chain/venue coverage, repair/window/failure status, books and volume invariants | Provider admission only; the caller must separately quiesce writers |
| `loyalty-activate`, `loyalty-rewind` | Cursor read and authenticated provider intersection | `operator_loyalty_point`, with the exact active repair owner/token |
| `datum-accept-unavailable MANIFEST` | Exact retained output, datum and failure/disposition evidence | Bounded queue row locks, verified cold cache restoration and temporary reader pins; no accepted disposition or queue/receipt change |
| `datum-accept-unavailable MANIFEST --apply` | The same validation as dry-run | `operator_accept_datums` inserts only the validated exact-output batch, with the exact active repair owner/token |
| `queue-kick chain\|market` | No arbitrary queue inspection | `operator_queue_kick` inserts only the corresponding idempotent ordinary start job |

Migration039 grants selected columns needed by these queries, rather than whole
business-table reads. It grants no business-table INSERT, UPDATE or DELETE,
sequence access, privileged membership, archive backup/proof mutation, provider
session recovery, or capacity activation. In particular, row-locking helpers
avoid granting UPDATE merely to permit `SELECT FOR UPDATE`. Runtime API,
indexer, authorizer and console roles receive none of these new operator grants.

The provider capabilities are the existing validated request reserve, session
take/check/release/cancel, metric record and bounded cooldown functions.
`provider_session_confirm_terminated` remains a separate schema-owner recovery
operation. Additive migration041 also grants the existing scoped operator the
fixed Ogmios logical reservation/outcome routines and redacted recovery metrics;
it grants no episode-table writes or physical-confirmation capability. Open
automatic episodes refuse legacy take/release/manual-clear bypasses. Blockfrost
budget DML is not needed by these commands and is not
granted. Provider enrollment, paid tiers and runtime IAM remain separate gates.

## Fixed repair functions

Go retains argument/manifest validation, provider network/intersection proof
and original datum CBOR/hash validation. SQL helpers repeat the checks available
inside their transaction:

* `operator_loyalty_point(program,network,slot,hash,rewind,owner,token)` locks and
  rechecks the current history cursor. Activation imports no historical credit.
  Rewind requires the enabled suspended program, preserves its immutable
  activation, rolls back only later network accounting and restores its health.
* `operator_lock_datum_claims(refs)` validates at most10,000 exact output refs and
  locks the same output-dependent unfinished jobs in global ID order. It never
  edits claims, payloads, retries, receipts or completion state.
* `operator_accept_datums(entries,cohort,evidence,evidence_sha256,owner,token)`
  accepts at most10,000 exact entries, locks their queue references once, then
  rechecks retained identity/failure evidence, byte availability and any existing
  disposition before each exact insert. Its private per-record helper is not
  executable by the operator. Go also checks claims once before validating the
  full manifest; neither path scans the unfinished queue once per entry. The
  entire manifest remains one transaction; an error rolls it back.

Both repair mutation helpers call038's owner-only
`maintenance_assert_owner('repair',owner,token)`, which holds the shared advisory
and durable-row locks until commit. Missing, stale, recovered or released tokens
cannot authorize a mutation. The private assertion is not executable directly
by `aggro_operator`. Only the actual existing table-owner session can retain the
legacy direct-call behavior without an operation context; no runtime identity
is mapped or elevated to that owner.

All new definer functions have a fixed `pg_catalog` search path and qualify
application relations explicitly. Caller-created temporary objects cannot
replace their trusted relations. Invalid inputs and conflicting evidence fail
closed rather than expanding a helper into arbitrary DML.

## Cold datum reads

The operator-specific `PinOperatorHistoricalDatums` keeps the original archive
reader's network/key, manifest, provenance, immutable generation, range,
compressed digest and payload verification. Its SQL lookup explicitly uses
`public` relations. Object reads finish before a SQL transaction is opened.
The aggregate is limited to8,192 datum dependencies and16MiB; individual original
payloads retain the8,000,000-byte bound.

`operator_restore_datum(network,id,cbor)` can restore only the original datum
whose network/key/legacy binding and immutable SHA256/length match its retained
record. The Go path additionally verifies the ledger datum hash. It cannot
create archive evidence, rewrite a locator/manifest, invent a backup/restore
proof, evict bytes or change other datum preimages. The existing hot-mirror
trigger keeps its original byte checks and now uses qualified public relations
with a fixed path; applied migration032 is unchanged.

`operator_pin_reader` checks the bounded transitive dependency closure is hot,
creates only `reader` pins with an unpredictable nonce and records the actual
database identity. `operator_release_reader` releases only that registered
reader owner for the same database identity. It cannot delete ordinary worker,
live-order, pending-quote or recovery pins. Normal completion releases the pin
after closing the business snapshot. An interrupted reader conservatively
leaves its pin; inspect it with the separate schema-owner workflow and prove
the reader ended before releasing its exact owner through the fixed helper.

Dry-run can populate this verified hot cache and briefly pin it, as the original
reader did. It still rolls back business checks and never records a disposition,
clears a failure/signed receipt or rewrites a job. SQL NULL continues to mean an
archived/unavailable hot copy; an empty string is not accepted as original CBOR.

These SQL capabilities grant no GCS permissions. A deployment using archive
reads must separately pin its reviewed bucket/prefix/network and grant its
specific operator identity only the required object-get access. An absent,
corrupt, wrong-generation or out-of-scope object remains an evidence failure.
Local synthetic object tests do not establish target IAM or recovery readiness.
