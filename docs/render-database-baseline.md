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
   it validates all four `BASELINE_{API,BROKER,AUTHORIZER,BACKUP}_PASSWORD_FILE`
   variables, then provisions groups, runs `baseline.Install` (the immutable schema,
   the provider recovery upgrade, the console retirement, the trait facet tables
   and the UTxO RPC expiry reclaim in one transaction on an empty database;
   recovery only on an existing one) and
   provisions logins.
   Files must be absolute, regular, and not group/other writable. Generic paths
   reject final symlinks. Only with `RUNTIME_PLATFORM=render`, the four exact
   `/etc/secrets/baseline-{api,broker,authorizer,backup}.password` paths
   permit Render's relative projected-secret symlinks. Resolution is confined
   to an opened `/etc/secrets` root; absolute links and links escaping the mount
   are refused. The resolved file still receives the same size, permissions and
   password-format checks. The immutable image reads root-owned group-1000
   projected files as UID 65532, GID 1000.
   Extra role variables, including `BASELINE_CONSOLE_PASSWORD_FILE`, are refused. Passwords never belong in CLI arguments,
   logs or repository files. Partial bootstrap is safely retryable and does not
   activate any service.
4. Every connection must call `baseline.Verify(ctx, querier, expectedGroup)` and
   set `baseline.SearchPath` to
   `pg_catalog,catalogue,application,operations,authorizer,pg_temp`.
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

### Reading a refused admission

A runtime that fails to connect or fails `baseline.Verify` logs
`database admission failed: step=<step>` (the backup cron prints
`backup database admission failed: step=<step>`). The step is a fixed word; the
log never carries the host, login, role, SQLSTATE text or driver message. Unless
noted, the step is the first failing check, in this order:

| Step | Meaning |
| --- | --- |
| `auth` | The server refused the login (SQLSTATE 28P01 or 28000). |
| `role-conn-limit` | The server refused the connection for a connection cap (SQLSTATE 53300). |
| `connect` | Any other failure to open or use the connection. |
| `timeout` | A connect, startup or admission-check deadline ended first. |
| `identity` | PG18 or the baseline identity/checksum receipt is missing or differs. |
| `forward-receipts` | A `forward_upgrades` row is unknown, the required recovery receipt is missing or differs, or the login cannot read the table (a revoked SELECT is logged here, not as `receipt-acl`). |
| `console-absent` | The console retirement receipt exists but console schemas or roles remain. |
| `receipt-acl` | The `forward_upgrades` table's ownership or grants differ. |
| `session-admit-fn` | The UTxO RPC reclaim receipt exists but the session admission function differs from the reviewed body. |
| `recovery-fn` | The provider recovery admission function differs from the reviewed body. |
| `login-capability` | The login's own privileges, memberships or connection cap differ from the workload capability. |
| `owner` | Operator commands only: the connection is not the actual PG18 database owner. |

A step names the check that did not pass, not always why. A connection dropped
mid-check (a restart or failover) is logged as the check it interrupted, and a
shutdown during startup is logged as `connect`. Retry once before acting on a
step; a step that repeats is real.

Diagnose a repeating step without database access: `forward-receipts` after a
release usually means the database holds a receipt this image does not know
(deploy the newer image), `receipt-acl` or `*-fn` means the database or image was
changed out of band, and `login-capability` means the workload's login differs
from `LoginForGroup`.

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

## Console retirement forward upgrade

`upgrades/console-retirement-v1.sql` is a second forward artifact, recorded as a
second `operations.forward_upgrades` receipt (`console-retirement-v1`). The immutable
`schema.sql`, `grants.sql`, `Identity` and checksum are unchanged. The artifact
runs as the database owner in one transaction (5 second lock and 20 second
statement timeouts, the baseline advisory lock, an idle maintenance fence,
`VerifyIdentity` and an exact `{recovery}` receipt set). It refuses, never
repairs, and never terminates sessions or uses `DROP OWNED`:

- a live session of either console role, an unexpected membership, owned objects,
  default privileges, or privileges in another database (for example `CONNECT`
  on a second database);
- any console schema content other than the reviewed inventory (5 tables,
  42 views, 5 functions);
- any normal or auto `pg_depend` dependency from an object outside the two
  schemas on an object inside them (a column of a console type, a default calling
  a console function, a policy, rule, constraint, trigger or view on a console
  relation). `DROP SCHEMA ... CASCADE` would silently drop these, so they refuse
  up front. As a second guard, a digest of every other relation, column (type and
  dropped flag), default, policy, rule, function, type, constraint, trigger and
  ACL is compared before and after the drop; any change raises and rolls back.

A refusal reports a stable reason code only, never catalog text: for example
`console-sessions-present`, `inventory-mismatch`, `external-dependency`,
`external-privileges`, `digest-changed`, `fence-busy`, `receipt-mismatch`,
`insufficient-privilege` (SQLSTATE 42501; the likely cause is a missing ADMIN option on the console roles),
`lock-timeout` and `sqlstate-<code>` for anything else. The operator prints
`fixed owner upgrade refused: <code>`.

It revokes the console grants, drops the two schemas, then the login and group
roles, and the Go wrapper inserts the receipt and verifies the post-state. The
data holds only hashes, expiry times, derived samples and a lease; nothing needs
keeping. Take a backup after decommissioning the service.

A fresh `baseline.Install` runs base, recovery and retirement in one transaction,
so no console role is ever committed. Existing databases are never retired
implicitly; only the operator commands do it, both taking no arguments and using
the same owner inputs as the recovery upgrade:

- `/app/entrypoint operator check-retire-console-v1` runs the whole transaction and
  rolls back (`wouldApply`, `committed:false`);
- `/app/entrypoint operator upgrade-retire-console-v1` commits (`applied`,
  `committed`). A repeat verifies and returns `applied:false`.

Output fields are `upgrade`, `artifactSHA256`, `applied` or `wouldApply`,
`committed`, `baseIdentity` and `tradingEnabled:false`.

`/app/entrypoint operator provision-retired-console-group-v1` (no arguments, same
owner inputs) prepares an older dump restore: it idempotently creates only the
NOLOGIN NOINHERIT `aggro_render_console` group, refuses an unsafe existing one and
prints `group`, `created` and `tradingEnabled:false`. It connects with the
owner and PostgreSQL 18 checks only, so it also works on an empty restore target with
no baseline identity yet; every other command still requires the identity. It
refuses with `already-retired` once the retirement receipt exists.

Runtime verification requires the recovery receipt and accepts the console
retirement and [UTxO RPC expiry reclaim](#utxo-rpc-expiry-reclaim-forward-upgrade)
receipts as optional: retirement with the console schemas and roles absent, and
the receipt table readable by exactly the four groups. Roles are compared by name,
so a dropped role never breaks the check. Requiring the retirement receipt is a
later change.

Runbook (operator; agents never run it against production):

1. Wait until the four-role delivery is live.
2. Delete `nft-market-console` (this is the real session guard: the upgrade's
   `REVOKE CONNECT` only takes effect at commit, so a console session opened
   during the transaction could still connect until then; the upgrade refuses on
   any live session it sees and never terminates one), the `console.aggro.pro` DNS record, `CONSOLE_ORIGIN`
   and `CONSOLE_PASSWORD_HASH`.
3. Confirm a backup receipt dated after step 2.
4. Merge and deploy this change; confirm the runtime accepts the pre-state.
5. Start the temporary owner workload with the recovery upgrade's inputs.
6. Run `check-retire-console-v1`, then `upgrade-retire-console-v1`, then the upgrade
   again and expect `applied:false`.
7. Read back both receipts and that the roles and schemas are gone; restart a runtime.
8. Remove owner access and delete `baseline-console.password` and
   `BASELINE_CONSOLE_PASSWORD_FILE`.

The owner needs ADMIN on the console roles (the dry run shows this). A database
that grants the console login elsewhere is refused. The 49 functions that still
name the console schemas in `SET search_path` are unaffected: missing schemas are
skipped and runtime logins cannot create them.

## Flexible plan admission upgrade

`upgrades/provider-flexible-plan-v1.sql` adds two functions,
`operations.provider_ogmios_flexible_admit` and
`operations.provider_request_reserve_flexible`, executable by the broker role
only, and one table, `operations.provider_request_windows`, which only the backup
login may read, as it reads every operations table (#365). It changes no existing
object. Like the other additive upgrades
it writes **no** `operations.forward_upgrades` receipt, and it leaves every
admission routine that a released image verifies byte for byte untouched, so an
older image keeps starting after it. `baseline.VerifyProviderFlexiblePlan` checks
both exact bodies, attributes, owner and grants, and the table's columns,
defaults, owner, constraints, index and exact privileges, when an active broker
starts with `PROVIDER_PLAN=flexible`; on
Free nothing checks or calls them.

For an existing database, run the exact image command
`/app/entrypoint operator install-provider-flexible-plan-v1` with the same fixed
owner inputs and bounds as the other fixed upgrades. It takes no arguments,
creates the objects in one short transaction without touching data, and is
idempotent: run it twice and expect `applied:true`, then `applied:false`. A
differing object is refused with `post-state-mismatch`, never replaced.

Release order:

1. Publish the image and run the install above from it.
2. Deploy the broker and the API with the image, still on Free.
3. On the broker and the API set `PROVIDER_PLAN=flexible`,
   `KUPO_REQUESTS_PER_SECOND=15` and `UTXORPC_REQUESTS_PER_SECOND=15`, and
   redeploy each. The broker logs no admission stall; the walk resumes within
   minutes.

Rollback: an image older than this change rejects `PROVIDER_PLAN=flexible` and
any rate above 5 at startup, so remove the three variables (back to Free) before
rolling an image back. The objects can stay; older images ignore them.

## Collection trait facets upgrade

`upgrades/collection-trait-facets-v1.sql` adds two empty tables and changes no
existing object:

- `catalogue.collection_trait_facets(chain, policy_id, trait, value, count)`:
  `count` is the number of the policy's units with that pair. Trait and value are
  publisher text of any length, so the only index is `(chain, policy_id)`.
- `catalogue.collection_trait_facet_sets(chain, policy_id, refreshed_at)`: a row
  means the policy's set was computed. This separates "no traits" from "not yet
  computed".

The API and backup roles can read them and the broker can also write them. The
authorizer has no access. These are the privileges the catalogue-wide `GRANT`
lines of `grants.sql` give, so those lines reproduce them after a restore without
privileges. The whole file cannot be reapplied to a retired database, because it
names the console schemas.

Like the metadata datum index, this upgrade writes **no**
`operations.forward_upgrades` receipt. Every released image refuses a receipt it
does not know, so one would make rolling the code back impossible. Instead,
`baseline.VerifyCollectionTraitFacets` checks the exact columns, owner, indexes
and privileges, and that no constraint, trigger, rule or child table was added,
when the API and the active broker start. Both refuse to start
without the tables. Standby and request-only brokers, the authorizer and backup
do not check them.

For an existing database, run the exact image command
`/app/entrypoint operator install-collection-trait-facets-v1` with the same fixed
owner inputs and bounds as the recovery upgrade. It takes no arguments, creates
both tables in one short transaction without scanning or rewriting data, and is
idempotent. A table that differs is refused with `post-state-mismatch`, never
repaired. The output is `upgrade`, `applied`, `baseIdentity` and
`tradingEnabled:false`. Filling the tables is a separate command outside the
fixed-upgrade window; follow the
[release and backfill runbook](operator-maintenance.md#collection-trait-facets-nft-445).
After restoring a dump taken before this upgrade, run the same install and backfill
before starting a current API or active broker.

## Assets desk name index

`upgrades/assets-desk-name-index-v1.sql` adds one partial index,
`catalogue.assets_desk_name`, on
`(policy_id, left(lower(COALESCE(NULLIF(name,''),asset_name)),256), asset_name)`
for Cardano quantity-one assets that are not CIP-68 reference, fungible or rich
fungible tokens. The name is cut to 256 characters because a btree entry over
2,704 bytes would fail the asset write. The index orders a collection's unlisted
NFTs for the desk's keyset pages
([catalogue API](catalogue-api.md#collection-desk-pages)). It changes no
existing object, adds no privilege and writes **no** forward-upgrade receipt, so
a code rollback needs nothing.

A fresh install creates it inside its single transaction. On an existing
database, `/app/entrypoint operator install-assets-desk-name-index-v1` builds it
with `CREATE INDEX CONCURRENTLY`: reads and writes of `catalogue.assets`
continue, and the build runs without parallel workers. This is not a fixed
upgrade, because a concurrent build over every asset outlasts the 56-second fixed
window. It is an ordinary owner operator command with a two-hour bound, an
explicit exception to the 30-minute owner deadline above (see
[operator maintenance](operator-maintenance.md#collection-desk-keyset-index-267)).
It requires an idle maintenance fence, holds the maintenance lock while it builds,
and never drops or repairs an index. An existing index is only verified: an exact
valid one answers `applied:false`, and anything else, including an INVALID index
left by a cancelled build, is refused. To recover from an INVALID index, the
owner runs `DROP INDEX CONCURRENTLY catalogue.assets_desk_name` and reruns the
command. A build that reaches its bound is stopped by the server
(`statement_timeout`), so it releases the fence and locks rather than running on.

`baseline.VerifyAssetsDeskNameIndex` checks the exact definition, validity and
owner. The API runs it at startup and only logs a warning when it fails: the desk
is correct without the index, only slow on large collections.

## Asset latest image index

`upgrades/asset-latest-image-index-v1.sql` adds one partial index,
`catalogue.assets_policy_latest_image`, on
`(chain, policy_id, created_at_slot DESC NULLS LAST, fetched_at DESC, asset_name DESC)`
for assets with an image that are not CIP-68 reference tokens. Its keys and
predicate are exactly those of the latest-mint media lookup (`latestMintCTE` in
`internal/store/catalog.go`) that collection refreshes and discovery run (#257),
which reads it newest first; change them together. It changes no existing object, adds no privilege and
writes **no** forward-upgrade receipt, so a code rollback needs nothing.

The index is optional. No service checks for it, a fresh install does not
create it, and queries return the same rows with or without it; only their plan
changes. On an existing database,
`/app/entrypoint operator install-asset-latest-image-index-v1` builds it with
`CREATE INDEX CONCURRENTLY` under the same rules and two-hour bound as the desk
index above (see
[operator maintenance](operator-maintenance.md#asset-latest-image-index-257)).
An existing index is only verified: an exact valid one answers `applied:false`,
anything else is refused. `baseline.VerifyAssetLatestImageIndex` checks the
exact definition, validity and owner.

## UTxO RPC expiry reclaim forward upgrade

`upgrades/utxorpc-expiry-reclaim-v1.sql` replaces only
`operations.provider_session_admit`, keeping its signature, owner, `SECURITY
DEFINER`, search path and broker-only `EXECUTE`. It adds the bounded UTxO RPC
reclaim described in [provider admission](provider-admission.md#utxo-rpc-expiry-reclaim)
and changes no table, constraint or grant: receipts go into the existing
`operations.provider_session_recoveries` table with `confirming_role` set to
`automatic-expiry`. The upgrade writes a third `operations.forward_upgrades`
receipt (`utxorpc-expiry-reclaim-v1`); the immutable base files, `Identity` and
checksum are unchanged. A fresh `baseline.Install` applies it with the others.

The owner transaction has the same bounds and admission as the other forward
upgrades (owner only, 5 second lock and 20 second statement timeouts, the baseline
advisory lock, an idle maintenance fence and `VerifyIdentity`). It requires the
existing receipt set to verify and the installed function to equal the base body
exactly; otherwise it refuses with `receipt-mismatch` or `function-mismatch` and
changes nothing. An identical repeat verifies and returns `applied:false`; a
changed function or receipt afterwards refuses with `post-state-mismatch`.

Runtime verification accepts the database with or without this receipt; with it,
the function must equal the reviewed artifact. **Released images before this
change refuse the new receipt.** So the new image must be live before the
upgrade, and rolling the image back requires the revert first.

Runbook (operator; agents never run it against production):

1. Merge and deploy the image carrying this change to every runtime service
   (API, broker, authorizer, backup). Confirm each starts on the pre-upgrade
   database. No runtime image older than this change may stay running.
2. Quiesce provider consumers: suspend the broker's ingestion and any
   qualification jobs so no provider session admission is in flight.
3. Start the temporary owner workload with the recovery upgrade's owner inputs
   (`DATABASE_OWNER_URL_FILE`, `DATABASE_UPGRADE_DEADLINE_UNIX`, Render platform and
   connection mode, trading off).
4. Run `/app/entrypoint operator upgrade-utxorpc-reclaim-v1` (no arguments). Expect
   `upgrade`, `artifactSHA256`, `applied:true`, `baseIdentity` and
   `tradingEnabled:false`. Run it again and expect `applied:false`.
5. Read back the receipt row in `operations.forward_upgrades` and its
   `artifact_sha256`, then remove owner access.
6. Restart the runtime services so they verify the receipt and function, then
   resume provider consumers.

Rollback: with the same owner inputs and consumers quiesced, run
`/app/entrypoint operator revert-utxorpc-reclaim-v1` (no arguments, from an image
that has it). In one transaction it verifies the installed reclaim, restores the
base function body from `upgrades/utxorpc-expiry-reclaim-v1-revert.sql`, deletes
the reclaim receipt and verifies the base function and remaining receipts. It
prints `upgrade`, `reverted`, `baseIdentity` and `tradingEnabled:false`; a repeat
returns `reverted:false`. Only after that may an older image run. Reclaim rows
already written stay in `operations.provider_session_recoveries` as history.

## Role capabilities

| Capability group | Scope |
| --- | --- |
| `aggro_render_api` | Catalogue reads, authenticated collection CMS columns, media/rate-limit/write-receipt state; fail-closed loyalty suspension. Signed resync can insert only the four required job columns and read idempotency/completion fields; it cannot claim or update jobs. No provider admission, private authorization state or signing authority. |
| `aggro_render_broker` | Catalogue projections, jobs/checkpoints/leases/schedules, provider admission and recovery, archive outbox. Restricted loyalty confirmation fields. No private authorization envelopes, activation, operator repair authority or backup/restore evidence fabrication. |
| `aggro_render_authorizer` | Private wallet authentication, quote/candidate/authorization state and required read evidence. No program activation or general operational writes. |
| `aggro_render_backup` | Whole-database SELECT, including private state required for recovery; writes only backup receipts and retained object-version references. No operational mutation or signing authority. |

Login caps are API 4, broker 10, authorizer 4 and backup 2. These
include two deployment revisions (broker main pool 4 plus 1 reserved source-lease connection per revision, so 10 with no headroom).
The API login may instead carry 32 (#373): eight pool connections per instance
for two instances and two overlapping revisions. Provisioning still creates it
with 4; `backend operator raise-api-login-capacity-v1` raises it and runtime
verification accepts either. An API pool above two (`DATABASE_MAX_CONNECTIONS`,
at most 8) refuses to start unless the login cap is at least four times the
pool. While the cap is 32, re-provisioning the API login refuses (the
provisioning routine expects 4); lower the cap to 4 first.
The backup runs one snapshot SQL session plus one pg_dump connection. Provisioning
requires at least 26 usable server connections: 20 runtime slots plus 6 operator
slots, after PostgreSQL's reserved slots.

PostgreSQL capabilities do not grant AWS KMS/S3 or Render management authority.
Those identities remain separately bound to the correct workload. Backup dumps
contain private state and require independently scoped private object storage.

The console schemas, role and their diagnostic functions are retired by the
console retirement forward upgrade below. The tools
`operations.provider_admission_metrics()` and
`operations.provider_session_recovery_metrics()` remain.

## Object mapping and preserved semantics

`backend/baseline/object-map.json` maps every retained former-public table,
sequence and function to its new schema. Most unqualified domain statements can use the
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
- `console_auth` and `console_observe` exist only in the immutable base files and
  in databases not yet retired; the console retirement upgrade drops them. Google
  capacity-controller views are absent.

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
