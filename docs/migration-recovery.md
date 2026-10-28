# PostgreSQL migration and evidence recovery

This runbook separates a disposable PostgreSQL 16 logical rehearsal from an
approved Cloud SQL recovery and the later single-writer cutover. Local success
does not establish target PITR, capacity, RPO or RTO. Holder-fee cutover remains
with NFT-119; application deployment and canonical replay remain with NFT-180.
NFT-198 owns the platform cutover, NFT-199 Adder/archive activation, and NFT-9
trading activation. Keep those approvals and evidence distinct.

## Local logical rehearsal

Use the pinned Go toolchain, Python 3, Docker Desktop and an already installed
`postgres:16.13` image. No image is pulled or built. From the repository root:

```sh
python3 scripts/rehearse-migration.py --out /private/tmp/aggro-recovery-review
```

Set `REHEARSAL_GO` to the pinned executable if Go is not on PATH. The output
folder must not exist. The launcher verifies a local Unix Docker endpoint and
pins all calls to it; host/context environment overrides and remote endpoints
are rejected. Only two new containers are created, on ephemeral loopback ports,
with one CPU, 512 MiB RAM and a 384 MiB tmpfs each. It creates no Docker volume,
cloud resource, provider client, signed transaction or production connection.
The run has a 20-minute deadline plus bounded cleanup. SIGINT/SIGTERM enter the
cleanup path; SIGKILL/host loss require receipt-based manual reconciliation.

Before creating roles, the Go command rejects unrelated databases, custom roles
and public objects on either server. It supports only the launcher's loopback
bootstrap account and separate source/target servers, and refuses existing
rehearsal databases. Cluster bootstrap is explicitly a local administrative
setup step. Migrations, dumps and restores use the separate NOSUPERUSER,
NOCREATEDB, NOCREATEROLE `aggro_migrator` role and a pool of one. Runtime roles
retain their reviewed caps and have no privileged group memberships.

The source is initialized from the exact embedded transactional migration bytes
through029, then representative application data is written. The production
`store.DB.Migrate` runner applies subsequent source migrations and concurrent
indexes. Before/after semantic hashes establish that the additive upgrade
preserves the pre-existing data. The inventory includes each file's SHA-256,
transactional/concurrent phase and expected concurrent index name:

| Phase | Contract |
| --- | --- |
| Through029 | Frozen PR51 references/spending/signers/mint/validity, order memberships and actual fees |
| 030 | Provider admission and durable quota evidence |
| 031/032 | Selective originals, immutable manifests/outbox, cold locators, pins and recovery coverage |
| 033/034 | Worker fencing and console stream projections |
| 036 | Capacity controller and durable maintenance fence |
| 037 | Safe console runtime views and functions |
| 038 | Fixed maintenance ownership/read/recovery capabilities for scoped operator and migrator roles |
| 039 | Fixed operator business/provider/archive capabilities and schema-qualified hot-datum mirror |
| 040 | Shared SQL observer ownership/fencing and durable task deadlines, with collector-only metadata writes |
| 041 | Durable automatic Ogmios recovery episodes/attempts, token-guarded outcomes and mixed-revision compatibility guards |
| 042 | Collector-only bounded recovery projection, preserved late-role grants and concurrent recovery/deferred-job indexes |

No migration035 is allocated here. Applied bytes are never edited or replayed.
The rehearsal inventory follows actual embedded files rather than assuming a
contiguous numeric sequence. Concurrent indexes run after transactional schema;
the production runner checks and repairs invalid concurrent indexes. They do
not have a separate per-file completion ledger, so definitions/readiness are
read back explicitly.

The fixture contains a canonical basket order, exact/wildcard targets, traded
activity memberships, large native quantities, unallocated basket accounting,
loyalty counters/earned credit/payment receipts, pending candidates and retained
signed authorization bytes, signed resync, unfinished claims/windows, cursors,
accepted-unavailable state, worker fences, and SQL NULL distinct from known
empty/zero historical evidence. These are labeled local data, not fabricated
mainnet proof or a whole-chain archive.

A dormant local SQL observer row carries an exact owner, fence, lease and five
separate task deadlines through the full dump/restore table fingerprints. Scoped
role probes require the collector's SELECT/INSERT/UPDATE metadata access and deny
DELETE; API, authorizer, indexer and console-web roles cannot read that row, and
the web role cannot update it. No collector process runs in this fixture. The
schema023 upgrade regression derives the exact applied identities and complete
ledger checksums from embedded transactional files, including042, rather than
accepting a fixed historical upgrade count. Its seven legacy data groups and
rolled-back byte/unknown controls remain separate from the newer metadata.

The post-upgrade fixture also contains automatic Ogmios recovery episodes in
retrying, escalated and resolved states, their candidate-attempt history and a
provider-deferred unfinished queue job. Full table, sequence and semantic
comparisons preserve predecessor/candidate identities, fencing tokens, failure
outcomes, retry deadlines and the job's payload, idempotency key and data-error
attempt budget. Rolled-back mutation controls must reject missing recovery
history, reset backoff and stale ownership; runtime roles retain fixed routine
access without direct recovery-table or privileged termination access.
Attempt chronology must respect the production retry progression. The throttled
fixture retains at least thirty seconds of cooldown after its recorded failure;
the resolved fixture retains its prior failure's retry deadline after ready.

Only after exact restored-state comparison does a literal-loopback Ogmios peer
exercise automatic continuation on the target. Its captured local identity and
natural retry deadlines remain part of the fixture; the check does not clear
unresolved episodes or reset their backoff. Keep the original snapshot separate
from the explicitly measured successor state, and verify the original chain
checkpoint and uncertain signed intent remain unchanged. This is logical local
recovery evidence; it does not prove an old remote socket closed or qualify an
actual provider account's session enforcement.

Four exact original payloads span three immutable local packs: two datums plus
transaction-body/witness components with parent identity, repeated source
observations, a dependency edge and a replay pin. Two datum copies are cold
fixture state; no operational eviction is invoked. The first successful,
fsynced custom `pg_dump` supplies its actual SHA-256 for backup coverage. The
archive's restore-proof API actually rereads those immutable generations/ranges.
A second full dump includes those receipts and proofs.

`pg_restore` runs into the empty target in one transaction with exit-on-error,
ACLs retained and `--no-owner`. No data-only restore into migrated tables and no
`--disable-triggers` path is used: membership/accounting triggers would otherwise
run while their derived rows are also restored. Roles and database/role defaults
are recreated explicitly; there is no `pg_dumpall` globals import. The separately
reviewed `deploy/gke/console-diagnostics.sql` binding restores the diagnostic
NOLOGIN owner after ownership remapping. Runtime roles never receive that role
or `pg_read_all_stats`.

Verification compares every fixture table's count and canonical row digest;
columns/defaults, constraints, trigger state, index definitions/readiness,
view SQL/options, function definitions/owners/security/search paths,
schema/table/column/function/database ACLs, role attributes/memberships,
extensions, database/role defaults and sequence state. It exercises positive and
negative SQL through actual runtime roles, cold original reads, missing/corrupt/
wrong-generation failures, migration replay and unused next sequence identities.

Artifacts are private and exclusive: `commands.log`, creation/cid receipts,
`prepare.json`, `baseline.dump`, `prepare-with-backup.json`, `source.dump`,
`verify.json`, `objects/` and `run.json`. Dumps and objects remain available for
review; they are not published or automatically deleted. Their sizes/timings
measure this small logical fixture only. `run.json` is successful only after
both exact created container IDs are removed and absence is verified. Ambiguous
creation reconciles the pre-recorded name/cidfile and both run labels; identity
mismatch or uncertain absence fails closed. After a hard interruption, inspect
those exact receipts and local daemon before removing a matching container;
never clean by a broad name prefix or delete another run's resources.

Focused checks:

```sh
go -C backend test -race ./internal/rehearsal ./cmd/migration-rehearsal
python3 -m unittest discover -s scripts -p 'test_*migration*.py'
```

### Existing schema023 regression

The logical restore fixture above begins with data seeded through029. The
separate opt-in `TestLegacy023ProductionUpgrade` covers an older database that
already contains data before024–029. Supply one **fresh disposable PG16 server**
with the same literal-loopback bootstrap URL contract as the rehearsal:
`postgresql://aggro_rehearsal_admin@127.0.0.1:EPHEMERAL_PORT/postgres?sslmode=disable`.
The existing URL and bootstrap guards reject credentials, remote routing,
production port55690, existing application databases/roles and nonempty schemas.
Keep the local container bounded and remove only its recorded exact ID after
the test; the test does not create or remove its server.

```sh
AGGRO_LEGACY023_LOCAL_URL="$FRESH_LOCAL_REHEARSAL_URL" \
  go -C backend test -race -count=1 -v ./internal/rehearsal \
  -run '^TestLegacy023ProductionUpgrade$'
```

Without that variable the test explicitly skips; an ordinary package pass does
not establish that the upgrade executed. On the fresh server, it initializes
the exact22 transactional migrations through023, seeds seven synthetic legacy
groups, then runs the actual production additive runner. It compares original
datum/transaction/output bytes, large economic values, signed-resync receipts
and unfinished claims. Added historical columns must remain SQL NULL rather
than known empty or zero, with output ordinals unknown and spending default
false. Rolled-back changed-byte and empty/zero controls exercise the comparisons.
The actual migration session must be the restricted migrator login without
superuser, role-creation, database-creation, replication, RLS-bypass or granted
role memberships. After upgrade and after a no-op replay, the test checks the042
recovery helper's owner, fixed search path, SECURITY DEFINER and collector-only
runtime execution grant. Real collector/web logins must receive native42501
denials for private recovery/job tables, recovery mutations and grant
reconciliation; the web cannot execute the helper. The collector receives the
exact bounded empty projection with physical-closure and billing flags false.
Original data, NULL semantics and every ledger identity/checksum are rechecked
after replay, and **each** expected concurrent index must exist, be valid and be
ready. This does not bind optional privileged diagnostics or broaden runtime
permissions.

This is local compatibility evidence, separate from the through029 dump/restore
and actual target recovery. It does not establish production-sized migration
duration, scratch/headroom, canonical replay or target privileges.

## Named-target review plan

`plan-migration-recovery.py` creates a review-only plan from the exact rendered
NFT-191 offline platform plan plus a fresh, secret-free source inventory. It has
no cloud clients, subprocesses, execution mode or approval switch:

```sh
python3 scripts/plan-migration-recovery.py \
  --platform-plan /private/tmp/platform-plan.json \
  --source-inventory /private/tmp/source-inventory.json \
  --recovery-forecast-usd 5.00 --maximum-recovery-usd 25.00 \
  --maximum-recovery-hours 4 --out /private/tmp/recovery-plan.json
```

The example USD values are proposed review limits, not a cost estimate or spend
authority. Supply a current gross forecast including temporary SQL/storage,
backup/WAL, archive reads and egress. A forecast over the stated ceiling is
refused. The plan binds the platform/config/source hashes, immutable revision,
exact proposed SQL and temporary restore resource names, one temporary resource,
maximum four-hour lifetime, cleanup owner and the separate platform overlap
budget/TTL. Source identities and all SQL writer resources must come from current
operator evidence; a syntactically valid supplied inventory is not live proof.
No named target or temporary restore becomes approved by generating this file.

The source inventory has exactly these fields: `schemaVersion:1`, RFC3339
`observedAt`, full `clusterResource`, current primary UUID `primaryUID`,
`database:"aggro"`, integer `databaseOID`, `schemaSha256`, and `writers` (each
entry has the exact `resource` and scoped `sqlRole`). Include API durable writes,
all chain/market/catalog workers, authorizer intent, console/CMS writes,
collector/controller writes and every migration/operator/repair/replay job.
Review completeness rather than assuming a replica count proves quiescence.

Before approval, refresh the exact source UID/OID and selected target
resource/createTime/connection name, migration/concurrent-index fingerprints,
images, effective role memberships/defaults, archive generations and backup
catalog. Require actual `max_connections` at least the reviewed minimum;
combined role caps plus internal reserve must remain at most70%, including
revision overlap. Migration/operator pools are one with role caps two. Require
post-migration usage plus restore/index/WAL scratch to leave at least30% free on
the selected tested disk/tier. Logical dump compression and payload deletion do
not prove provisioned headroom or a smaller-disk migration.

Cloud SQL customers do not have true SUPERUSER. Qualify explicit role creation,
trusted extensions and the NOLOGIN diagnostic binding using the actual allowed
operator privileges. An unsupported `pg_read_all_stats`/ownership operation is an
evidence gap; retain safe views and report diagnostics unavailable. Never repair
that gap by adding runtime `cloudsqlsuperuser`, CREATEROLE or statistics grants.
See [Cloud SQL users](https://docs.cloud.google.com/sql/docs/postgres/users) and
[PostgreSQL dump/restore](https://www.postgresql.org/docs/16/app-pgrestore.html).

## Target recovery proof, after separate approval

Read back native daily backups and seven-day PITR on the exact PG16 Enterprise
instance, including the actual STANDARD backup tier, current configuration and
latest restorable time. An offline definition is not evidence those settings
are enabled. Keep source Barman, retained backups, soft-delete and recovery
obligations until their retirement is separately verified.

Approve the exact source/target, restore resource, recovery point, operation
window, maximum temporary cost/lifetime and cleanup owner first. If transaction
markers need an isolated audit table/namespace, approve that operator DDL
explicitly; do not inject fake signed receipts or change migration history.
Record a committed before marker with UTC time/transaction identity/LSN, then a
after marker beyond the selected point. A forced PITR restore must contain the
before marker and exclude the after marker. Record actual provider operation
identity, selected/restorable times, SQL readiness and full application plus
archive generation/range/hash invariants.

Measure RPO from the final durable source event to the recovered event/point,
and measure RTO through usable application/evidence recovery, including failures
and reconciliation. Targets are at most5minutes and4hours respectively. Marker
ordering alone does not prove the RPO bound; a logical dump or a ready SQL
instance does not prove PITR or service RTO. Preserve unknown provider/submission
outcomes and signed bytes throughout; do not re-sign ambiguous intent.

Copy proof to Linear before cleanup. Delete only the separately approved exact
temporary restore identity whose creation receipt/createTime still matches,
then verify resource and dependent-disk absence. Never remove source SQL,
backups, referenced archive generations or shared resources by prefix/age.
Cleanup failure remains a failed gate with retained receipts and a named owner.

## Single-writer cutover and abort boundary

The shared durable maintenance boundary is required for migrations and repairs
that change application state, and for externally executed restores or canonical
replays. Follow [SQL maintenance ownership and operator commands](operator-maintenance.md)
for the exact command and fence ownership procedure. The fence serializes
against capacity changes and survives process death; it is not an expiring lease and does not itself quiesce application
writers. A crashed owner blocks resize until reviewed exact-owner/token recovery.
Pool-one operations must release/reuse the short-lived guarded connection
coherently; do not hold one pool connection while the operation waits for another,
or reacquire the migration advisory lock through a different held connection.

`backend replay-check SLOT` calls the read-only `Engine.ReplayCheck` verifier.
It authenticates the captured checkpoint and checks a read-only business SQL
snapshot. Shared provider admission still writes quota/lease accounting. The
verifier does not execute a restore or canonical replay and does not acquire a
durable maintenance owner. Its stopped-writer and checkpoint-consistency
requirements still apply. A passing check does not authorize the later mutating operation,
which must hold the durable boundary for its full execution and reconciliation.

After exact cutover approval, quiesce every inventoried source SQL writer,
drain/record claims and pending intent, and verify no writer or scheduled job
can resume. Complete the final transfer/reconciliation with matching immutable
release/schema identities. Freeze the old source, then start one target writer
from the exact saved canonical slot/hash with a new owner fence, using the
already verified ingestion source. Adder/archive activation is a later gate.
Coordinate quote compatibility, authorizer release, credits/candidates and
canonical replay with NFT-119/NFT-180; this platform step does not waive them.

Before any target write, abort may resume the reviewed unchanged source only
after clearing the exact completed maintenance state. After target writes,
stop target writers, preserve both databases and reconcile receipts, credits,
signed/unknown candidates, claims and canonical checkpoints before a reviewed
rollback. A DNS/image switch or blind schema downgrade cannot reverse data
cutover. Keep the source frozen and its backups through the approved stable
seven-day rollback window; retirement has its own inventory and approval.

Use the [offline cutover packet](platform-cutover.md) to bind the observed
source/target, all writer families and transfer/rollback evidence without
granting execution authority. The [GKE retirement packet](gke-retirement.md)
keeps later ownership, retention, stable-window and billing gates separate.
