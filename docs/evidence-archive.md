# Selective original evidence archive

The archive stores only original evidence already required by Aggro. It preserves
`docs/chain-provider-evidence.md` schema 1, the original CBOR encoding, ledger
position, source and dependency context. It does not reconstruct evidence from
JSON, archive the unfiltered chain, broaden venue capabilities, or change public
API schemas. Integrity checks establish byte identity; consumers still establish
canonical ledger membership and the applicable marketplace rules.

## Capture and immutable delivery

`store.CaptureEvidence(ctx, tx, payload, context)` joins the existing source and
checkpoint transaction. The caller authenticates the original ledger identity.
Allowed selection reasons are history, order, configuration, pending, replay and
repair. Native component capture is restricted to transactions already selected
by the indexer. The historical datum collector selects actual retained datum
preimages joined to retained application outputs, using a durable hash cursor.
Unreferenced datum rows are excluded. Neither capture path makes object requests.

Additive migration 031 introduces records, transactional outbox, network-bound
batch claims, immutable manifests and source observations. Migration 032 adds
pins/dependency edges, backup coverage, restore proofs, retention progress and
cold source-cache links. Its companion concurrent indexes support reference-input
and source-transaction lookups. Existing applied migration bytes through 029 stay
unchanged; migration 030 and worker migration 033 have separate owners.

Each `(network, kind, hash)` has one immutable original digest and first observed
provenance. Repeated non-datum originals must agree on original block, transaction
ordinal, slot and transaction identity, including when their bytes agree. A source
adapter change at the same position is recorded separately. Datum hashes can
legitimately recur at other outputs/blocks: exact Blake2b-authenticated bytes are
shared, while immutable SQL observations retain each source/dependency context.
Re-observing the same context at a later wall time does not create another copy.
Source observations and normalized output dependencies remain part of SQL backup.

Capture with a transaction ID links the record to the records of that
transaction: those captured with it as origin, and datums with an observation in
it. Components point at each other and at those datums; a datum is only ever a
child. Discovery captures each component inside its history fence, so the cost
of `captureDependenciesSQL` must follow the transaction, not the archive. It
resolves the two sets separately: by `(network, transaction)`, and by primary key
from the observation index inside a `MATERIALIZED` CTE that filters network and
kind afterwards. Keep that shape. An `OR` of the two conditions reads every datum
record on each call, and merging the filters into the lookup can do the same
under stale or missing statistics
(`TestArchiveDependenciesReadOnlyTheirTransaction`).

Discovery and the archive's datum selection each write several
`chain_history_datums` rows in one transaction. Discovery reveals datums in
ledger order and holds them until its commit, so the selection must never wait
on a datum row while it holds another (#273). The selection shares the
eviction guard, then locks its rows in hash order with `FOR UPDATE SKIP LOCKED`
before touching any archive row. It binds only the prefix below the first busy
row, so the hash keyset skips nothing. If the first row is busy the pass leaves
the keyset unchanged and still runs delivery and retention. A 5-second
`lock_timeout` bounds its other waits. Discovery shares the guard and locks
every existing row its pull reveals, in hash order, before the first block
(`store.LockDatumRows`), the same order `PinHistoricalDatums` uses
(`TestHistoryCommitAndArchiveDatumSelectionShareDatumRowOrder`,
`TestArchiveDatumSelectionNeverWaitsOnDiscoveryDatumRows`).

A worker claims at most 64 records and at most 16 MiB of original bytes. It
individually gzip-compresses records, deterministically names the pack using both
bytes and metadata, and conditionally creates it. Each record is at most
8,000,000 original bytes. Compressed ranges are limited to that amount plus
64 KiB; a complete compressed pack is limited to 20 MiB. Manifests are limited to
256 KiB. A whole worker/restore/read operation has a 30-second context budget.

The worker rereads the exact immutable object version and compares every
compressed range before creating the content-addressed manifest. It then verifies
the manifest object version/body and atomically commits the trusted SQL
manifest/locators and verified outbox state. All object I/O occurs outside SQL
transactions. The one-minute fenced batch lease and deterministic conditional
creation recover interruptions before upload, after upload, and before SQL
commit. A replaced/expired token cannot finalize a batch. Recovery claims are
filtered by the configured network as well as fresh claims.

Failures retain hot originals and pending outbox state, with a fixed failure
code; they never manufacture a verified locator. The broker's maintenance loop
retries object failures and SQL victims of a deadlock (`40P01`), serialization
failure (`40001`) or lock wait (`55P03`) with backoff; any other SQL error
stops the broker. Worker diagnostics expose counts
and byte totals rather than credentials or object URLs. Archive maintenance is
bounded background work, independent of browser traffic and source ingestion.

## Verified reads and source-cache recovery

The SQL/archive reader first validates a hot original. For a cold original it
checks the trusted manifest digest, schema/codec, exact allowlisted bucket/object,
immutable version, network/key/provenance, contiguous extents, compressed and
original checksums, object size and bounded decompression. Extra gzip members,
trailing bytes, corruption, missing objects, unknown schema or locator mismatch
fail closed. No arbitrary URL or mutable latest version is followed. Missing
bytes remain unknown; they never become a successful empty payload.

Settlement readers retain their existing SQL snapshot checks. Before opening the
snapshot, `Engine.PinHistoryDatums` finds the retained spending/reference/output
datum closure and calls `EvidenceArchive.PinHistoricalDatums`. It retrieves exact
bytes outside SQL, authenticates datum hashes, restores the SQL cache and inserts
reader pins. Pins remain until the snapshot closes. Native consideration, order
membership and economic values remain in SQL and are not reconstructed from a
pack. The CNFT direct/auction/exchanger and JPG V1/V2/V3/composed/value paths use
this common pre-transaction boundary. Accepted-unavailable reconciliation also
hydrates its cohort before opening its SQL transaction.

A genuine new witness/inline/provider preimage can revive an already cold datum
without object access. The history, accepted-entry and repair producers use a
cold-only authenticated upsert. A SQL trigger checks the immutable archive digest
and identity, mirrors those exact bytes into the hot archive row, and retains its
original provenance/manifest. The ordinary wake runs in the same source
transaction. A different preimage fails closed. This preserves dormant wake and
signed-resync behavior during an object-store outage.

The metadata projector's direct SQL datum lookup concerns unspent reference
outputs; those are held hot. Queue availability predicates retain the
source-cache row and its locator link when bytes go cold. They do not establish
that a corrupt or missing archive is usable. The datum reader propagates archive
failure rather than hiding it with remote-provider fallback.

## Retention and dependency contract

| Data | Retention behavior |
| --- | --- |
| Live/unspent order and output evidence | Hot; source transaction and datum roots protect their dependency closure |
| Configuration creation/reference dependencies | Hot; explicit configuration roots and retained reference inputs protect them |
| Pending quotes, authorizations/submissions, replay/repair, unresolved failures | Protected; unknown scope conservatively holds candidate dependencies |
| Active historical reader | Persistent pin until snapshot close; an interrupted process leaves a conservative pin |
| Original hot bytes older than 30 days | Eligible only after archive verification, successful covering backup and proven archive restore |
| Searchable collections/assets/traits, normalized transactions, complete memberships, prices/accounting/loyalty/receipts | Remain in SQL |
| Checkpoints, rollback/consumption tombstones and signed resync state | Remain in SQL |
| Completed operational match/metadata detail | Trimmed after 14 days in bounded passes; final receipt identities remain |
| Unresolved, parked, dormant, active or signed-resync operational evidence | Never trimmed |

Pins and dependency mutations use the same SQL guard as evidence producers.
Eviction acquires its exclusive form, then rechecks the entire explicit/inferred
ancestor closure, maturity, backup/restore coverage and locator/digest immediately
before clearing bytes. New pending intent either wins the guard first and holds
the evidence, or must restore the cold dependency before pinning it. There is no
object I/O in this transaction. Dependency cycles terminate through deduplicated
recursive traversal. Reader pins have no age-only expiry: reconcile a stranded
pin only after establishing that the process and SQL snapshot are gone.

`PlanRetention` is read-only, bounded and uses an ID keyset. `Evict` defaults off,
rechecks actual archive availability before entering SQL, conditionally clears
hot bytes, and persists resumable progress. The separate `LegacyReadsReady` gate
defaults false even in the runtime constructor. Both indexing engines and every
historical operator command must receive the verified reader before that gate
can be qualified. API/authorizer processes are not given S3 or hydration access
just because they share environment configuration; their live and pending
requirements stay pinned. An unsupported raw consumer must keep its dependencies
hot until its integration is qualified.

The reported eligible/cleared logical byte count concerns original payload
bytes, distinct from gzip size, SQL row/index overhead or provisioned disk.
Deleting payload copies does not shrink the provisioned PostgreSQL disk; the
retention plan reports zero provisioned disk reclaimed. There is no `VACUUM FULL`,
table rewrite, historical reset, or automatic smaller-disk migration.

Operational maintenance trims at most 500 completed job details, 500 resolved
failure details and diagnostic/debug detail from eight completed windows per
pass. It preserves job IDs, claim tokens, idempotency keys, work kind/window
metadata, compact source identities, all completion rows and windows. Indexed
per-row markers resume after interruption. Unresolved projection failures also
protect their source detail, even after a generic queue failure was resolved.

## Backup, restore and object lifetime

`RecordBackup` accepts an externally verified successful backup receipt and the
exact immutable manifests that the backup contains. A receipt cannot predate its
manifests. It is bounded to 64 manifests per receipt; larger backups can register
bounded coverage receipts. This API records evidence and does not initiate or
verify a cloud backup by assertion. The migration/recovery owner must supply
actual named-target backup receipts and full database restore evidence.

`ProveRestore` deliberately bypasses hot SQL and reads every record in the covered
versions. Only successful verification of all those ranges records a restore
proof. Retained backup coverage and demonstrated restore are checked again at
eviction. `ExportRecoveryPage` emits bounded private locator/manifest pages;
`RestoreRecoveryPage` verifies original ranges before rebuilding archive
references. It does not replace a full SQL backup or reconstruct normalized
history, dependency/pin/source-observation tables or application receipts. An
older SQL backup must retain its original manifest versions, even after newer
packs have been added.

There is no object deletion capability in the archive storage interface. SQL
manifests, backup coverage and restore references are immutable, and referenced
versions have no age-only expiry. Pending/failed outbox groups are also
recovery roots: their pack names can be rebuilt deterministically from retained
originals. Uploaded-but-uncommitted objects remain recoverable on retry.

Any future orphan reconciliation must inventory exact versions and prove
absence from live SQL locators, every retained SQL backup, backup coverage,
exported recovery manifests and pending/failed outbox groups. It must also prove
that the recovery window ended and no writer can still commit a reference. An
incomplete inventory or uncertain backup catalog means retain the object.
Filename shape or age alone is insufficient. No orphan deletion executor is
included here; retaining an uncertain orphan costs storage but preserves recovery.

## Runtime configuration and activation

Archive configuration is backend-only and default off:

```text
EVIDENCE_ARCHIVE_ENABLED=false
EVIDENCE_ARCHIVE_BUCKET=<reviewed-private-bucket>
EVIDENCE_ARCHIVE_PREFIX=evidence/
EVIDENCE_ARCHIVE_EVICTION_ENABLED=false
```

Enabled configuration requires a normalized relative prefix ending `/`, an exact
private bucket and the configured Cardano network. Disabled mode creates no S3
client and makes no object request. `store.OpenEvidenceArchive` uses the existing
pinned AWS SDK v2 S3 adapter and rotating Render OIDC identity; it never provisions a bucket,
changes IAM, obtains signed URLs or embeds credentials.

For the separately approved target, review these conditions before enabling:

- S3 Block Public Access and bucket-owner-enforced object ownership; no public/signed URL
  serving path. Prefix-scoped writers need PutObject/GetObjectVersion (and GetObject solely for conditional-create recovery HEAD); readers need GetObjectVersion.
  No archive runtime identity needs object delete, bucket/IAM administration or
  arbitrary object listing.
- Immutable versions, retained versions and a lifecycle/retention policy that
  cannot invalidate a live row, retained backup or recovery manifest. Versioning
  alone does not justify deleting old versions.
- Applied fresh PostgreSQL18 baseline; reviewed SQL
  grants/functions and all consumer binaries compatible with cold source rows.
- Both independent indexing engines and historical operator commands wired to
  the same verified reader; legacy reader qualification recorded before its gate.
- Actual successful manifest-covering backup, demonstrated target restore, full
  dependency closure, dry-run counts and an explicit production eviction approval.

Abort retention by disabling **eviction** while keeping verified read-through
available for already cold rows. Disabling the whole reader cannot make cold
originals hot; restore exact bytes through verified recovery instead. Do not
clear locators, drop receipts, reconstruct originals from JSON or loosen provider,
network, wallet or signing restrictions to work around an archive outage.

Source/local qualification is separate from S3 IAM/lifecycle verification,
production recovery, paid resource enrollment, deployment and archived NFT-199 activation.
No cloud objects or production payloads are changed by local fixture tests.

## Local verification

Use the pinned Go 1.27.3 toolchain and isolated loopback PostgreSQL18
`aggro_object_ci` database. Set `OBJECT_TEST_DATABASE_URL` to that exact disposable
database; object integration fixtures reset its schemas and apply the fresh baseline.

```sh
go -C backend test -race -count=1 ./internal/objectstore ./internal/archive/... ./internal/media
go -C backend test -race -count=1 ./internal/store -run '^TestArchive'
```

Archive fixtures cover byte/provenance round trips, upload and SQL-commit
interruptions, duplicate delivery, network-bound restart, immutable conflicts,
partial/missing/corrupt versions, range and decompression bounds, backup and
older-manifest restore, pin/intent races, transitive roots, cold datum revival,
unknown legacy fields, native/basket settlement and API read-model parity.
These local fixtures do not prove cloud lifecycle policy, target restore or cost
savings. Hosted CI remains subject to its existing billing gate.

## S3 version contract

`versionId` is an opaque, nonempty string, never the S3 unversioned sentinel
`null`. It is stored without numeric conversion in SQL `object_version_id`,
`pack_version_id`, and `manifest_version_id`. Every read pins the approved
bucket, key and version. Uploads require a returned version ID, SHA-256 checksum,
and exact-version HEAD verification. ETags, including multipart ETags, are not
checksums. Archive range reads additionally verify compressed and original CBOR
checksums against immutable manifests; original CBOR and provenance are unchanged.

Media rows also store the bucket and SHA-256. The S3 media adapter verifies all
bytes into a temporary file before response delivery, retaining bounded memory.
Failed or ambiguous SQL commits retain uploaded objects rather than deleting
possibly referenced versions. No object deletion API is exposed by the shared
adapter. Keep all versions while native PITR reachability or the seven retained
whole-database dump references are unproven; no age-only lifecycle expiry is safe.
See [AWS runtime identities](aws-runtime.md) for workload separation.
