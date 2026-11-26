# Independent Render database backups

The unified image's `backup` entrypoint runs `/app/dbbackup` once, without
arguments. Schedule it daily with a dedicated Render cron identity, separate
AWS OIDC role and `aggro_render_backup_login` database login. It is independent
of native Render PITR. Runtime workloads never receive backup credentials.

## Configuration and scope

Use the ordinary Render database boundary (`RUNTIME_PLATFORM=render`,
`DATABASE_CONNECTION_MODE=render-private-tls`, exact internal
`DATABASE_SSL_SERVERNAME`, `DATABASE_URL`). The pool is exactly one; pg_dump uses
one additional connection, within the login's cap of two. TLS is mandatory and
the dump connection pins the already-admitted session's private peer IP. This
implements the approved private-network trust boundary, without certificate
verification or plaintext fallback. Credentials are never command arguments.

Set `BACKUP_BUCKET` to a private versioned S3 bucket, `BACKUP_PREFIX` to a distinct
prefix ending in `/` (default `database/`), and the ordinary workload OIDC
configuration described in [AWS runtime identities](aws-runtime.md). The role
needs immutable Put/Get/Head access within that backup prefix and read-only exact
version access to the configured `MEDIA_BUCKET` (`cardano/`) and
`EVIDENCE_ARCHIVE_BUCKET`/`EVIDENCE_ARCHIVE_PREFIX`. It needs no KMS signing,
provider, Render management, DeleteObject, DeleteObjectVersion or lifecycle
administration authority. Source object metadata must match each pinned version's
SHA256 and size before a backup can complete.

`BACKUP_MAX_BYTES` defaults to 5 GiB and cannot exceed 20 GiB. The command has a
45-minute deadline and writes no local spool: `pg_dump` output is streamed through
one reusable in-memory buffer of 128 MiB, and each full buffer is hashed and
uploaded as an immutable chunk while the dump is still running, so the cron
container's ephemeral disk is not used and dump memory is bounded by that one chunk.
Source references never sit in memory as a list: they stream from SQL in sorted
order through one 16 MiB segment buffer, which is released before the chunk
buffer is allocated; later passes reread one segment at a time (see
[Manifest versions](#manifest-versions)). A test holds 1,000,000 references under
200 MiB.
`pg_dump` uses custom-format `zstd:3` compression (`pg_restore` reads it
transparently), so `BACKUP_MAX_BYTES` bounds the compressed archive. Chunks are at
most 128 MiB. An exceeded bound fails the run; it does not silently truncate the
snapshot. A failed run may leave already-uploaded chunk objects (up to
`BACKUP_MAX_BYTES`), which are retained as orphans. Because chunks upload while
`pg_dump` runs, the exported snapshot and the dump's `ACCESS SHARE` locks are held
for dump plus upload time; schedule forward schema upgrades outside the 03:00 UTC
window. Source objects are HEAD-checked before the dump starts, failing closed
on the first error; see [Source verification](#source-verification).
Failures are classified in the command's error output, in cause-first order: the
deadline or cancellation, a chunk upload failure, identity mismatch or immutable
conflict (with the chunk index), the byte bound exceeded (with the bound), or
`pg_dump` exiting with a code or signal plus at most one bounded `pg_dump: error:`
line. The dump's broken pipe is only ever reported when nothing upstream failed.
The database password is redacted and row data is never included; a connection
error line may name the server host, port, user and database.
A run holds at most 10,000,000 source references in at most 1,024 reference
segments of at most 16 MiB (the v2 reader ceilings); exceeding either fails
closed before the dump starts, as do out-of-order rows, one version listed with
two digests, and a pin conflict. Reference segments already uploaded by a
failed run are retained as orphans (about 23 MB at 80,000 references).

Rolling the cron back to an image from before #305 writes version 1 again, which
holds every reference inline and fails closed above 150,000 references or a
48 MiB manifest (an image from before archived NFT-462 already above 100,000 or
16 MiB); such a rollback stops new restore points once the source passes them.
An image from before #304 cannot read version 2 restore points at all. Roll
forward instead, and restore with an image from #304 or later. Reconstruction may
temporarily require twice the archive size while the verified spool is copied
into the new operator output.

## Snapshot and receipt semantics

A database advisory lock serializes attempts. A completed daily backup for the current
UTC day and configured bucket/prefix returns its existing immutable receipt. A
failed daily attempt can retry with a new ID. Named qualification backups use a
separate namespace and never satisfy this daily lookup. The job uses PostgreSQL 18's exported repeatable-read snapshot for both
`pg_dump --format=custom` and the exact media/archive version references. Source
writes after snapshot export cannot change either side of that restore point.
The image must contain `/usr/lib/postgresql/18/bin/pg_dump` and `pg_restore`; a
non-18 dump client is refused.

The versioned manifest includes the database identity/schema checksum, snapshot
time, ordered chunk locators, complete SQL archive SHA256/size, and, through its
reference segments, every source object locator. Each locator includes bucket,
key, opaque VersionId, SHA256 and size; neither ETag nor an unversioned key is
authority. A complete SQL receipt and all pins commit only after every chunk and
manifest upload succeeds. Lost acknowledgements or crashes may leave orphan
objects, which are retained.

`operations.backup_object_versions` pins every version a complete backup needs
retained. A version is retained once any complete backup pins it, and pins are
never deleted, so a version 2 run pins only the references that no complete
backup pins yet, plus its own chunks, reference segments and manifest. Its own
rows are therefore not its reference set: its segments are. The run finds those
references by merging its sorted segments with the pin table, grouped to one row
per pinned version and sorted `COLLATE "C"` (one cursor, no per-batch join; the
grouping matters because version 1 days pinned every reference again), first
inside the snapshot before the dump and
again in the receipt transaction, where it inserts them in batches of 10,000. The
advisory lock and insert-only pins make both merges identical; the receipt fails
closed if they differ. A pinned version whose digest differs from the snapshot's
fails the run before the dump with `conflicting backup pin`: the conflict comes
from the data and would otherwise recur, after a full dump, every day.
Version 1 restore points pinned all their references themselves.

### Source verification

Before the dump, in the same merge that finds new references, the run
HEAD-checks source object versions: exact version, size and SHA-256 checksum,
and no delete marker. Up to 32 HEADs run at once, and the media and evidence
source stores open with 32 connections per host. S3 serves one request per
HTTP/1.1 connection, and the default of 4 per store had capped the earlier
"concurrency of 8" at 4. The backup's own store keeps 4. Any failed HEAD fails
the run before the dump, so no chunks are written. Only that run's reference
segments, about 23 MB at 80k references, remain as orphans.

Which versions a run HEADs (#306):

- **Every new reference**, one that no complete backup pins yet, always. Nothing
  is pinned for the first time without a HEAD.
- **Today's sweep slice of the rest.** With N references, the sweep cycle K is
  the smallest power of two with ceil(N / K) ≤ 250,000. Day D (UTC days since
  1970-01-01) HEADs the versions whose hash h ≡ D (mod K). h is the first 8
  bytes, big-endian, of `sha256(bucket 0x00 key 0x00 versionId)`.
- Up to 250,000 references, K = 1, so every run HEADs every reference. At 1M
  references K = 4, at 2M K = 8, and at the 10M ceiling K = 64.
- A qualification run always HEADs every reference. At 32 HEADs at once and
  about 30 ms each, that passes the 10-minute budget somewhere above roughly
  600,000 references. The warning line then fails qualification acceptance
  (below), so qualification at that size needs a reviewed change first.

Coverage:

- At a fixed K, every pinned version is HEADed once in every K consecutive daily
  runs.
- K doubles as N grows past a multiple of the slice, and halves if N shrinks.
  Because h uses its low bits, slots nest: a version's days under the larger
  cycle are a subset of its days under the smaller one. So across a change of K
  no gap exceeds the larger cycle.
- A day with no completed run skips its slot until the next cycle (a gap up to
  2K). A same-day rerun returns the existing receipt and HEADs nothing.
- Pinned versions are never deleted, so a later HEAD only delays detecting an
  out-of-band loss. It never releases a version.

To find a version's slot by hand, take h mod K. The run HEADs it on the days D
with D mod K equal to that value.

Budget:

- The verification pass is expected to fit 10 of the 45 minutes. The receipt
  reports `verifySeconds` (the whole pre-dump merge, HEADs included, to 0.1 s),
  `verifiedReferences` (HEADs made) and `sweepCycleDays` (K).
- A pass that runs past 10 minutes logs one `backup warning:` line on stderr,
  with its progress, as soon as it passes. It is not a failure; only the
  45-minute deadline fails the run. Qualification acceptance refuses any
  unknown log line, that one included.
- Tune the 250,000 slice (`sweepSliceReferences` in
  `backend/internal/backup/verify.go`) from production `verifySeconds`.

New references have no cap, on purpose. A restore from a backup dump keeps its
pins, so a restored database is not "all new". A genuinely fresh or bulk-imported
database could put most references in one pass: about 1M new at a pessimistic
50 ms per HEAD is about 26 minutes. Run it as an operator-approved
qualification-style attempt with a longer deadline, not on the daily schedule.

### Manifest versions

Since #305 the writer writes version 2 (#249); images since #304 read both
versions. Version 1 lists every source reference inline in `references` and is
still read under its own bounds: at most 150,000 references and 48 MiB. A v2
manifest:

- replaces `references` with `referenceSegments` (an array, `[]` when there are
  no references), `referenceCount` and `referencesSha256`. A v2 manifest with a
  `references` field, or any other unknown field, is refused;
- must be byte-identical to Go's `json.Marshal` of `backup.ManifestV2`, so
  whitespace, other key cases and duplicate keys are refused;
- names its chunks `<run>/part-NNNNNN.dump` and its reference segments
  `<run>/references-NNNNNN.ndjson` (0-based, in order), all in the manifest's
  bucket and run directory, whose last path element is the manifest `id`. No
  segment may also be a chunk or the manifest;
- holds at most 10,000,000 references in at most 1,024 segments of at most
  16 MiB each. These are reader ceilings: raising one needs a reader with the
  new ceiling deployed before any writer uses it.

Each segment is NDJSON: every line is exactly Go's `json.Marshal` of one
locator followed by `\n`, with no blank lines and a final `\n`. Lines are
strictly increasing by (bucket, key, versionId) in byte order across all
segments, so a reference appears once. `referenceCount` is the number of lines
and `referencesSha256` is the SHA-256 of all segment bytes concatenated in
order (`cat references-* | sha256sum`).

The writer streams references from one query that orders media, evidence packs
and evidence manifests together by (bucket, key, versionId) `COLLATE "C"`. It
rechecks that order, drops an exactly repeated version, derives and checks each
pack digest from its archive manifest body as before, and fills one 16 MiB buffer
per segment. The manifest itself is about 8–30 KB, even at 1,000,000 references,
and the writer checks it with its own reader before uploading it.

Reading a v2 restore point downloads each segment into one reused buffer (at
most 16 MiB)
and parses its lines only after the segment's own size and SHA-256 verify, then
checks the count and the aggregate digest. Reconstruction verifies every
segment before it creates the output file, so it downloads up to the segments'
total size (about 300 MB at 1,000,000 references) before the chunks. A backup run
rereads its own segments the same way for each pin merge.

Images from before #304 refuse every v2 manifest with `invalid backup
manifest`, so restore tooling must run an image from #304 or later.

`operations.backup_runs` points to the manifest, not one raw dump object. The most
recent seven successful daily restore points are:

```sql
SELECT id, started_at, completed_at, bucket, object_key, version_id, sha256, size_bytes
FROM operations.backup_runs
WHERE state = 'complete'
  AND bucket = :'backup_bucket'
  AND object_key = :'backup_prefix'
      || to_char(started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')
      || '/' || id::text || '/manifest.json'
ORDER BY started_at DESC, id DESC
LIMIT 7;
```

Seven actual daily successes require seven days of scheduling evidence; a local
test cannot supply them. The implementation intentionally retains **all** backup
and source versions. No runtime deletion API or age-only bucket lifecycle rule
is permitted. This conservatively preserves current SQL references, the native
seven-day PITR window and every retained independent dump. Future garbage
collection must prove reachability across all three before deletion; until that
proof exists, collection fails closed. A version 2 point's pin rows list only the
versions it pinned first, so its reachability comes from its reference segments,
not from its rows. Retention is not a storage-cost cap.

## Named qualification snapshots

For an explicitly reviewed post-ingestion recovery snapshot, the same backup
workload supports exactly:

```text
/app/entrypoint backup --qualification <canonical-nonzero-UUID>
```

The UUID must use lowercase hexadecimal and the standard hyphenated form. It
names one attempt, not a force flag. The command retains the same restricted
backup database login, AWS identity, two-connection cap, advisory lock, exported
snapshot, byte/deadline bounds, source-reference validation and retention rules.
Do not run it on an API/broker workload or move backup credentials there.

The SQL receipt uses the supplied UUID and the manifest lives under
`<BACKUP_PREFIX>qualification/<UUID>/manifest.json`. A completed repeated UUID
returns `alreadyComplete: true` only after authenticating that exact manifest,
its database/schema/ID and its complete SQL version-pin set. A pending or failed
UUID, a daily UUID collision, a different bucket/prefix, a changed manifest or
missing/extra/changed pin fails without another dump. A failed/uncertain attempt
needs investigation; generating a new UUID is a separately reviewed new attempt.
Orphan versions remain retained. The no-argument command keeps its original
`id`, `manifest` and `alreadyComplete` receipt and daily retry semantics. A
newly completed run also reports `sourceReferences`, `dumpBytes`, `chunks`,
`newReferences` (the references it pinned first, `0` included) and
`referenceSegments`, so the daily log tracks growth toward the dump byte bound
and the pin rows each day adds. It also reports `verifySeconds`,
`verifiedReferences` and `sweepCycleDays` for its
[source verification](#source-verification). A reused daily receipt omits all
of these.

A successful qualification receipt adds `qualification` with `snapshotAt`,
`chunks`, `sourceReferences` and the unique committed `pins` count to the existing
`id`, exact `manifest` locator and `alreadyComplete` fields. These are emitted
only after SQL receipt commit and pin verification. For a version 2 point, pin
verification merges every segment reference with the pin table: each needs a
complete pin of the same digest and none of another, and the point's own rows
must be exactly its first-pinned references plus its chunks, segments and
manifest, so `pins` = `newReferences` + `chunks` + `referenceSegments` + 1. The timestamp identifies the
exported snapshot, not the later download/packet collection. The receipt does not
prove full object-byte availability or target recovery: reconstruct the exact
manifest/chunks, validate referenced versions, restore privately, and compare the
restored business-state packet separately. Qualification receipts cannot count
as daily scheduled evidence; the query above excludes their namespace, and seven
scheduled successes still require seven attributed scheduler observations.

This runtime mode neither changes the cron configuration nor triggers a run. A
separate reviewed GitHub operation must bind the actual image/service, authorize
the snapshot's compute/storage cost and account for restoration of any temporary
command change. The Render cron trigger has no per-run command argument and can
cancel an active run; do not treat it as an unguarded invocation mechanism. No
provider, signing, ingestion or trading activation is part of this mode.

### GitHub invocation of one reviewed qualification

The `Render qualification backup` workflow is trusted-main `workflow_dispatch`
only, protected by the existing `render-production` environment and shared
`render-production-delivery` concurrency group. It receives only the existing
Render deployment API credential. Database and AWS credentials remain exclusively
on the existing backup cron; no new workload, grant, bucket or executor is made.
Mutation also requires merged/current-main provenance, exact-source Deploy tooling
success and success of every other triggered push workflow, using its latest
attempt. Descriptor-only arming need not invent Go/Docker runs that its paths do
not trigger. The checked-in `scripts/render-backup-qualification-admission.json` is dormant:
`executionApproved` is false and image/deployment/config/time/budget pins are null.

Before a separately authorized dispatch, review one genuine completed ingestion
observation, pin all five existing inactive roles' image/platform/deploy and exact
aggregate configuration hashes, bind the earliest acceptable post-ingestion
snapshot time, and fill a fresh cost ledger/pricing observation. The admission
requires a $50 cumulative ceiling and a positive bounded incremental estimate
added to the prior ledger, which already includes existing reservations. Do not
double-count those reservations; round the prior ledger upward to integer cents. Existing cron minimum compute is already paid; the estimate
must still cover any incremental runtime and retained dump/source-version storage.
The controller validates the admission arithmetic, not invoices or future costs.
At least one version-pinned source reference is required by the dormant template;
this is a deliberately narrow prerequisite, not proof that all SQL is populated.

The controller first requires an idle cron, unchanged inactive roles and schedule,
and a window outside 02:10–03:30 UTC. It journals the exact original command,
PATCHes only `serviceDetails.envSpecificDetails.dockerCommand` to the fixed UUID
command under GNU timeout (600 seconds, then 15-second termination grace), and
rechecks identity, configuration, deployment and events. PATCH is **not assumed
save-only**: a new deployment or unexpected event stops forward work and attempts
restoration. GitHub history also requires this to be the sole dispatch of this dedicated
workflow across all revisions and outcomes. A fresh runner or source commit
cannot authorize repetition of its fixed UUID. Even a prior failed/unarmed
dispatch requires attended reconciliation, never automatic re-dispatch.
The cron trigger is issued at most once; a lost response is reconciled
through exact new run events, never another trigger. A successful terminal event
plus exactly one attributed, single-instance qualification JSON receipt must bind
the fixed UUID, post-ingestion snapshot, fixed S3 namespace and committed counts.
A daily receipt, duplicate receipt or `alreadyComplete: true` cannot satisfy this
new-snapshot exercise. Only the two observed Render start/success wrappers may accompany the exact
receipt; unknown log strings refuse acceptance and are not retained.

The main controller has a 15-minute limit. Every outcome invokes independent
command cleanup with a separate two-minute bound, and the workflow runs cleanup
again in an `always()` step. Cleanup restores only the exact command it installed;
a foreign command is never overwritten. An uncertain restoration PATCH is never
repeated: later cleanup performs GET-only reconciliation. Receipts separately
report `commandRestored`, terminal/unknown run state and overall cleanup status.
Restoring a command does not cancel an uncertain run. Any unresolved run or
restoration is an attended operator obligation, not success.

No cloud-side automatic expiry is claimed. If the GitHub runner disappears, the
temporary command may persist into a future schedule until it is reconciled. The
fixed qualification UUID prevents repeated completed/failed attempts from making
new dumps, but an attempt that never started could still run later; restore the
original command before leaving this operation unattended. Never dispatch again
or reuse a UUID to bypass an unknown outcome. The workflow issues no deploy POST,
manual backup credential access, provider calls, SQL replay or trading changes.

The sanitized committed receipt and original command readback establish only
this independent snapshot. Full referenced-object downloads, packet comparison,
populated native PITR, restored jobs/tail/readiness and RPO/RTO remain separate
recovery acceptance steps.

## Catalogue shrink alarm

After a daily run's receipt is committed and its result printed, `dbbackup`
counts the catalogue and compares it with the previous complete daily run
(`internal/catalogueguard`). It cannot stop a backup from being written. A
qualification run skips it.

- **Counts:** `catalogue.collections`, `catalogue.assets` rows,
  `catalogue.chain_history_assets` rows and its zero-quantity rows (burns), plus
  the history cursor's slot and `covered_slot`. One read-only transaction,
  exact `count(*)`, `statement_timeout` 120 s, no parallel workers. The guard
  has its own 8-minute context.
- **Where they live:** one small JSON object, `catalogue-counts.json`, in the
  run's own object directory next to the manifest. No table and no new role
  privilege. The previous run's object is found through its `backup_runs`
  `object_key` (up to five runs back) and read by its stored SHA-256 checksum.
  The counts are also logged to stderr as `catalogue counts: {...}`.
- **Rule:** collections and history rows never drop; any drop alerts, with no
  percentage slack. Asset rows may drop only by the burns allowance: the rise
  in zero-quantity history rows since the previous check, carried forward until
  matched (projection can delete an asset a day or more after the ledger burn)
  and expiring after 7 days. Growth never alerts and the first run only records.
- **Reasons:** `collections_dropped`, `history_assets_dropped`,
  `assets_dropped_beyond_burns`, `assets_dropped_while_caught_up` (the cursor is
  within 4,320 slots of its coverage, where the caught-up prune legitimately
  removes provider-derived assets no burn explains), `counts_timed_out`,
  `counts_unavailable` and `counts_not_recorded`. A measurement failure is an
  alert, never a pass.
- **How it reaches the operator:** the process exits with code 3 after the
  backup result is printed, and logs `backup complete; catalogue alert: ...`.
  Code 1 remains a backup failure. Render's cron failure notification fires for
  either, so read the log line to tell them apart. A rerun of the same run
  reports the same verdict without measuring again.

## Recovery tooling and activation boundary

For local archive reconstruction, run the same binary with no arguments and:

- `BACKUP_RESTORE_LOCATOR_FILE`: absolute path to a JSON object containing the
  exact manifest locator (`bucket`, `key`, `versionId`, `sha256`, `size`). Obtain
  it from a successful receipt through a trusted operator channel.
- `BACKUP_RESTORE_OUTPUT_FILE`: absolute path to a **new** output file.
- The backup S3/OIDC scope above. Reconstruction does not open a database.

The tool verifies the exact manifest, every reference segment of a v2 manifest
and every ordered chunk, checks the complete
archive digest, and only then writes the new output with mode 0600. It refuses an
existing output path. Keep this file private: it contains session and private
transaction state. The operator can inspect it with PostgreSQL18 `pg_restore
--list`; applying it is a separate authorized procedure into an isolated fresh
database. Do not use `baseline.Apply` after loading restored user objects.

Before restoring service traffic, provision the four fixed capability groups,
restore without original owner bindings under the new restricted schema owner,
restore/reapply the reviewed grants, and verify every runtime login and baseline
receipt. Restoring with `--no-privileges` is appropriate only for an isolated
qualification fixture; a real restored target needs the reviewed grants before
runtime admission. Review/reset recovered challenges, sessions, candidates and
fee-authorization envelopes before authorizer activation: a backup must never
cause old pending transactions to be signed or resubmitted automatically.

A dump taken after the console retirement upgrade restores with no console role
reference. An older dump still grants the retired console group: create the
temporary group with the fixed owner command
`/app/entrypoint operator provision-retired-console-group-v1` (no arguments,
same owner inputs as the other fixed upgrades; idempotent; it creates only the
NOLOGIN NOINHERIT `aggro_render_console` group, works on an empty target and refuses
an unsafe existing group or an already retired database), restore (a base-only
dump also needs the provider recovery upgrade first), then run
`operator upgrade-retire-console-v1`, which removes the group again. A dump taken
before the UTxO RPC expiry reclaim also needs
`operator upgrade-utxorpc-reclaim-v1`. Verify the restored database against the
same receipt runtime check as a fresh install.

Native target PITR, recovery-key availability, seven scheduled receipts, source
object reachability, restore isolation, RPO and RTO remain deployment acceptance
checks. The disposable local harness validates actual PG18 dump/reconstruction/
restore, concurrency snapshot identity, checksum failures and failed-upload
receipts. It is not native recovery or deployment evidence.
