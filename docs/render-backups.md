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
45-minute deadline, spools to a private ephemeral file, and removes that file on
completion or failure. The native ephemeral disk allocation must cover the
configured bound. Chunks are at most 128 MiB, avoiding an unbounded memory buffer.
An exceeded bound fails the run; it does not silently truncate the snapshot.
The manifest is bounded to 16 MiB and at most 100,000 source references; exceeding
either limit also fails closed. Reconstruction may temporarily require twice the
archive size while the verified spool is copied into the new operator output.

## Snapshot and receipt semantics

A database advisory lock serializes attempts. A completed backup for the current
UTC day returns its existing immutable receipt. A failed attempt can retry with
a new ID. The job uses PostgreSQL 18's exported repeatable-read snapshot for both
`pg_dump --format=custom` and the exact media/archive version references. Source
writes after snapshot export cannot change either side of that restore point.
The image must contain `/usr/lib/postgresql/18/bin/pg_dump` and `pg_restore`; a
non-18 dump client is refused.

The versioned manifest includes the database identity/schema checksum, snapshot
time, ordered chunk locators, complete SQL archive SHA256/size, and every source
object locator. Each locator includes bucket, key, opaque VersionId, SHA256 and
size; neither ETag nor an unversioned key is authority. A complete SQL receipt and
all pins commit only after every chunk and manifest upload succeeds. Lost
acknowledgements or crashes may leave orphan objects, which are retained.

`operations.backup_runs` points to the manifest, not one raw dump object. The most
recent seven successful daily restore points are:

```sql
SELECT id, started_at, completed_at, bucket, object_key, version_id, sha256, size_bytes
FROM operations.backup_runs
WHERE state = 'complete'
ORDER BY started_at DESC, id DESC
LIMIT 7;
```

Seven actual daily successes require seven days of scheduling evidence; a local
test cannot supply them. The implementation intentionally retains **all** backup
and source versions. No runtime deletion API or age-only bucket lifecycle rule
is permitted. This conservatively preserves current SQL references, the native
seven-day PITR window and every retained independent dump. Future garbage
collection must prove reachability across all three before deletion; until that
proof exists, collection fails closed. Retention is not a storage-cost cap.

## Recovery tooling and activation boundary

For local archive reconstruction, run the same binary with no arguments and:

- `BACKUP_RESTORE_LOCATOR_FILE`: absolute path to a JSON object containing the
  exact manifest locator (`bucket`, `key`, `versionId`, `sha256`, `size`). Obtain
  it from a successful receipt through a trusted operator channel.
- `BACKUP_RESTORE_OUTPUT_FILE`: absolute path to a **new** output file.
- The backup S3/OIDC scope above. Reconstruction does not open a database.

The tool verifies the exact manifest and every ordered chunk, checks the complete
archive digest, and only then writes the new output with mode 0600. It refuses an
existing output path. Keep this file private: it contains session and private
transaction state. The operator can inspect it with PostgreSQL18 `pg_restore
--list`; applying it is a separate authorized procedure into an isolated fresh
database. Do not use `baseline.Apply` after loading restored user objects.

Before restoring service traffic, provision the five fixed capability groups,
restore without original owner bindings under the new restricted schema owner,
restore/reapply the reviewed grants, and verify every runtime login and baseline
receipt. Restoring with `--no-privileges` is appropriate only for an isolated
qualification fixture; a real restored target needs the reviewed grants before
runtime admission. Review/reset recovered challenges, sessions, candidates and
fee-authorization envelopes before authorizer activation: a backup must never
cause old pending transactions to be signed or resubmitted automatically.

Native target PITR, recovery-key availability, seven scheduled receipts, source
object reachability, restore isolation, RPO and RTO remain deployment acceptance
checks. The disposable local harness validates actual PG18 dump/reconstruction/
restore, concurrency snapshot identity, checksum failures and failed-upload
receipts. It is not native recovery or deployment evidence.
