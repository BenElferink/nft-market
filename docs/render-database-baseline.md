# Fresh Render database contract

`backend/baseline` defines `aggro-render-v1` for a new PostgreSQL18 database. It
contains final domain definitions. Runtime startup never replays historical SQL
migrations. Public REST/JSON contracts retain their existing domain behavior
with these SQL namespaces.

The Render runtime verifies this identity and restricted capability on every
connection. Bootstrap is a separate owner-only command. Local qualification
does not deploy a database, establish full catalogue coverage, qualify Render
capacity/PITR, or authorize trading. Media/archive locators retain exact bucket,
key and opaque object version identity.

## Bootstrap and admission

1. Using a database administration connection, run
   `baseline.ProvisionGroups(ctx, conn)`. This creates five fixed NOLOGIN
   capability groups with no superuser, database creation, role creation,
   replication, row-security bypass, inherited membership, or login authority.
   Existing groups with excess capabilities are refused rather than modified.
2. Run `baseline.Apply(ctx, conn)` as the restricted schema owner. The database
   must have no user objects or custom schemas. In particular it refuses any old
   `schema_migrations`, old domain tables, and unknown empty schemas. Installation
   and its identity/checksum receipt commit together under an advisory lock.
   Concurrent installers serialize. A second identical application is a no-op;
   a different checksum requires an explicit reviewed future upgrade.
3. `baseline.ProvisionLogin(ctx, conn, group, password)` creates only the five
   fixed `<group>_login` identities. It refuses unsafe existing identities instead
   of repairing them. Each inherits exactly its own group with ADMIN and SET
   disabled, no CREATE/TEMP, and a finite connection cap. Passwords must be
   32–128 URL-safe ASCII characters; they are converted locally to salted SCRAM
   verifiers before SQL, and secret-related errors are sanitized.

   The zero-argument operator command uses
   `baseline.BootstrapFromFiles(ctx, conn)`: actual database ownership is required;
   it validates all five `BASELINE_{API,BROKER,AUTHORIZER,CONSOLE,BACKUP}_PASSWORD_FILE`
   variables, then provisions groups, applies the immutable schema and required forward upgrade,
   and provisions logins.
   Files must be absolute, regular, and not group/other writable. Generic paths
   reject final symlinks. Only with `RUNTIME_PLATFORM=render`, the five exact
   `/etc/secrets/baseline-{api,broker,authorizer,console,backup}.password` paths
   permit Render's relative projected-secret symlinks. Resolution is confined
   to an opened `/etc/secrets` root; absolute links and links escaping the mount
   are refused. The resolved file still receives the same size, permissions and
   password-format checks. The immutable image reads root-owned group-1000
   projected files as UID 65532, GID 1000.
   Extra role variables are refused. Passwords never belong in CLI arguments,
   logs or repository files. Partial bootstrap is safely retryable and does not
   activate any service.
4. Every connection must call `baseline.Verify(ctx, querier, expectedGroup)` and
   set `baseline.SearchPath` to
   `pg_catalog,catalogue,application,operations,authorizer,console_auth,console_observe,pg_temp`.
   Verification binds PostgreSQL18, baseline identity/checksum, the required forward receipt/function, and the workload's
   exact capability. It rejects schema owners, privileged roles, cross-workload
   membership and database/schema creation authority. The trusted path contains
   no runtime-writable schema and puts temporary objects last. `public` is not
   searched; it holds only the trusted `pg_trgm` extension and denies CREATE.
5. The SQL owner must not hand ownership or CREATE privileges to service logins.
   Future schema changes must preserve the same default-deny grants. Restore
   procedures must reapply and verify role membership before exposing traffic.

Native Render connection encryption and exact-host routing are separate from
these SQL permissions. An encrypted transport is not proof of workload grants.

## Explicit provider recovery forward upgrade

The immutable `schema.sql`, `grants.sql` and `database_identity` checksum remain
unchanged. `upgrades/provider-recovery-budget-v1.sql` replaces only the known
`operations.provider_ogmios_session_admit` function, retaining its signature and
capabilities. It caps replacement reservations at six per rolling hour and
24 per rolling 24 hours under the same port lock. Resolved episodes still count;
the predecessor token's initial failure does not. Reservation consumes budget
even if the process dies before dialing. Expired windows release capacity at
their exact database timestamp; polling receives at most five minutes of deferral
and rechecks the durable window before any new reservation.

Fresh bootstrap applies this upgrade after the base. For an existing database,
use the exact immutable image command
`/app/entrypoint operator upgrade-provider-recovery-v1` in a separately admitted,
temporary owner workload. This command accepts no SQL, filename or other argument.
Required inputs are `DATABASE_OWNER_URL_FILE=/etc/secrets/database-owner.url`,
`DATABASE_UPGRADE_DEADLINE_UNIX` (canonical UTC seconds, future and at most 30 minutes
away), `RUNTIME_PLATFORM=render`, `DATABASE_CONNECTION_MODE=render-private-tls`,
`DATABASE_SSL_SERVERNAME=dpg-dbiv2bcs728c738d67f0-a`, mainnet network and trading off.
`DATABASE_URL` must be absent. The fixed file contains only the existing private
owner URL for database `aggro`, user `aggro_owner`, and that exact internal host,
without URL query overrides. It is read only by this command, bounded to 8192 bytes,
regular and not group/other writable; Render's confined relative projected links
and read-only 0644 files are supported. Never copy the owner URL into permanent
runtime environments, arguments, logs or artifacts.

SQL work is bounded by the remaining deadline and 56 seconds, reserving up to
four seconds for rollback and pool drain within the 60 second command budget.
Cleanup may finish after the admission deadline. The owner transaction has a
30 second context, 20 second statement timeout and 5 second lock timeout. Expiry
is checked before owner connection and transaction. The owner transaction takes
the baseline advisory lock and refuses a busy maintenance fence. Quiesce all
provider consumers/qualification jobs before admission. It refuses a changed
original function, base identity, grants, unknown receipt or changed installed
function. Replacement and the separate `operations.forward_upgrades` receipt
commit together; an identical repeat verifies and does nothing. Runtime roles
can read the receipt but cannot change it. The sanitized result contains
`upgrade`, `artifactSHA256`, `applied`, `baseIdentity` and `tradingEnabled:false`.

For initial installation, the order is immutable image publication, explicitly
admitted owner upgrade, exact receipt/function readback, then runtime rollout.
Old images continue checking
the unchanged base identity and are compatible with the function signature; new
images refuse connections until the forward upgrade is present. Do not roll out
new images first or silently adopt a retired migration ledger. This runbook does
not itself authorize execution or grant owner authority. After successful
installation, routine image-only delivery verifies the existing upgrade through runtime startup;
it does not recreate the temporary owner workload.

Backup dumps include the forward receipt and function; the manifest's base schema
checksum still identifies the immutable base, not the forward revision. After
restoring an older base-only dump, apply this reviewed upgrade before starting a
new runtime. A base checksum or an older recovery proof alone cannot establish
that the forward upgrade was installed or exercised in a native restore.

## Role capabilities

| Capability group | Scope |
| --- | --- |
| `aggro_render_api` | Catalogue reads, authenticated collection CMS columns, media/rate-limit/write-receipt state; fail-closed loyalty suspension. Signed resync can insert only the four required job columns and read idempotency/completion fields; it cannot claim or update jobs. No provider admission, private authorization state or signing authority. |
| `aggro_render_broker` | Catalogue projections, jobs/checkpoints/leases/schedules, provider admission and recovery, archive outbox and SQL observations. Restricted loyalty confirmation fields. No private authorization envelopes, activation, operator repair authority or backup/restore evidence fabrication. |
| `aggro_render_authorizer` | Private wallet authentication, quote/candidate/authorization state and required read evidence. No program activation or general operational writes. |
| `aggro_render_console` | Console sessions and safe observation views/functions. No raw authorizer state, queue mutation or provider credentials. |
| `aggro_render_backup` | Whole-database SELECT, including private state required for recovery; writes only backup receipts and retained object-version references. No operational mutation or signing authority. |

Login caps are API 4, broker 10, authorizer 4, console 4 and backup 2. These
include two deployment revisions (broker main pool 4 plus observer 1 per revision).
The backup runs one snapshot SQL session plus one pg_dump connection. Provisioning
requires at least 30 usable server connections: 24 runtime slots plus 6 operator
slots, after PostgreSQL's reserved slots.

PostgreSQL capabilities do not grant AWS KMS/S3 or Render management authority.
Those identities remain separately bound to the correct workload. Backup dumps
contain private state and require independently scoped private object storage.

The retained `console_observe.database_diagnostics()` and `database_activity()`
functions are owned by the database owner and expose only their safe projections.
They do not grant `pg_read_all_stats` to runtime roles. When the native owner lacks
statistics authority, unavailable activity counts remain NULL and diagnostic
capabilities report partial coverage. PostgreSQL18 vacuum-byte/item and WAL I/O
fields are used explicitly; missing authority never becomes a fabricated zero.

## Object mapping and preserved semantics

`backend/baseline/object-map.json` maps every retained former-public table,
sequence and function to its new schema. Existing `console_auth` and
`console_observe` names remain. Most unqualified domain statements can use the
trusted path above; explicit `public.<object>` references and schema-filtering
queries must be changed to the map. Do not rewrite arbitrary caller SQL at
runtime. Namespace qualification and role admission belong in the reviewed
source and pool setup.

- `catalogue`: collections/assets, listings/offers/sales/activity and all market
  member projections/views, broad catalogue history, selected output/transaction
  evidence, original datum preimages and volume accounting.
- `application`: media references, authenticated CMS write receipts, rate limits,
  loyalty programs and confirmed credits.
- `authorizer`: wallet challenges/sessions/payment proofs, quotes/candidates and
  fee-authorization recovery envelopes. These are private even though wallet
  authentication itself remains available while activation is off.
- `operations`: jobs, work windows, queue failures, discovery/checkpoint state,
  leases, provider quotas/recovery, evidence outbox/retention and operator fences.
- `console_auth` and `console_observe`: existing isolated admin authentication and
  filtered observation contracts. Google capacity-controller views are absent.

The final baseline preserves the previously reviewed market member triggers,
price-scope classification, exact fee bounds, original CBOR strings, nullable
history evidence, reference/spending inputs, transaction order, durable queue
idempotency and claim tokens. `NULL` remains unknown; an empty JSON array/object
remains known empty. `transaction_fee` remains exact decimal text bounded by
uint64, not floating point. Collection and history coverage are independent of
listings; no listed-only filter is introduced.

Only two serialization sentinels are seeded: the evidence archive guard and an
unowned maintenance fence. Settings, credits, authentication state, pending
transactions, schedules, jobs and history cursors start empty. Historical replay
must never reconstruct discarded credits or resubmit an old envelope.

The obsolete capacity-control tables/functions, Google resize intent, historical
migration ledger and old grant-reconciliation functions are absent. Maintenance
supports migration/replay/repair; schema-owner functions are not granted to the
five runtime groups. Native infrastructure policy is not expressed as a Google
capacity table.

## Objects, schedules and independent backups

`application.media` stores exact `object_bucket`, `object_key` and opaque text
`object_version_id`. Archive objects use `pack_version_id` and
`manifest_version_id`, also opaque text. A nonempty version other than the S3 unversioned sentinel `null` is
required. Media content has explicit SHA256 and byte bounds. Callers must use S3
VersionId and verify content; ETag is never a content digest.

`operations.durable_schedules` stores the due time, schedule generation and last
job identity. Schedules default disabled. The broker must lock/fence a due
schedule and atomically enqueue idempotent work while advancing its generation.
The table is a persistence contract; runtime scheduling/crash recovery is a
separate integration requirement.

`operations.backup_runs` requires a completed backup manifest's exact bucket/key/VersionId,
SHA256, size and completion time. `backup_object_versions` pins every object
version referenced by that dump. Only the operator can remove a receipt or pin;
the backup role cannot delete them. Retention logic must keep versions referenced
by current SQL, the native PITR window or any of seven retained independent dumps.
The [independent backup command](render-backups.md) creates real PG18 snapshots,
chunks and manifests. These schema checks do not prove that seven daily backups
exist or that native RPO/RTO has been met.

## Local qualification

Use supplied PostgreSQL18 binaries and a complete Go1.27.3 toolchain:

```sh
python3 scripts/qualify-render-baseline.py \
  --runtime-bin /absolute/path/to/pg18/bin \
  --client-bin /absolute/path/to/pg18/client/bin \
  --go /absolute/path/to/go1.27.3/bin/go \
  --output /private/tmp/aggro-baseline-qualification
```

The output directory must be new. The harness checks binary versions, creates a
fresh temporary cluster on loopback, verifies **TCP** server version/readiness,
runs baseline race tests and vet, then stops the owned server and removes its
data. `receipt.json` records results and cleanup independently. The harness does
not download binaries, contact a cloud provider or use an existing database.

An already-running disposable cluster may use
`BASELINE_TEST_DATABASE_URL=postgresql://<test-owner>@127.0.0.1:<port>/aggro_baseline_ci`
and `go -C backend test -race -count=1 ./baseline`. The tests reject any other
database name, non-loopback address, URL query override or PostgreSQL major. They
reset that explicitly named test database; never supply a production owner.

Tests cover atomic/idempotent bootstrap, concurrent installers, legacy refusal,
workload grants/admission, CREATE/TEMP/SET ROLE denial, private-state denial,
activation-state denial, exact fees, unknown-versus-empty history, original CBOR,
shared provider budgets, actual restricted API/store/authorizer flows, owner-only
password-file provisioning and opaque media/backup version requirements. The
harness also runs a real PG18 custom dump and restore with a concurrent source
mutation, proving SQL and object references share one snapshot. Native Render
role behavior and native recovery qualification remain separate. A local PG18 result is not native Render
capacity, cost, deployment or recovery evidence.

## Explicit runtime and test connections

Production connections require `RUNTIME_PLATFORM=render` and
`DATABASE_CONNECTION_MODE=render-private-tls`; there is no implicit local or
Cloud SQL connector path. Runtime pools have fixed role ceilings and verify
the baseline before becoming available. A temporary owner operator uses
`store.OpenOwnerOperator` with the explicit `operator` workload and pool size1;
it verifies actual database ownership, PostgreSQL18 and the installed checksum
without installing or repairing anything. Maintenance uses only the durable
`operations.maintenance_*` routines; failed operations retain their fence
until exact-identity recovery records its receipt.

Database tests use `internal/testdb.Open(t)`, which admits only a literal
`127.0.0.1` URL for `aggro_go_ci`, checks the connected peer and PostgreSQL18,
and holds shared advisory lock714903518 while replacing the disposable
schemas with this baseline. `OpenNamed` supports separately named
`aggro_*_ci` fixtures. `OpenExisting` is for test subprocesses or replicas
whose parent already owns that lock: it verifies baseline identity and never
resets data. These helpers are not production startup APIs.
