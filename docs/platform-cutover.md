# Offline hosting-cutover preparation

`scripts/plan-platform-cutover.py` prepares the NFT-198 review packet for a later
single-writer hosting cutover. It complements the [recovery plan](migration-recovery.md),
[maintenance contract](operator-maintenance.md) and
[restricted operator capabilities](operator-capabilities.md). It does not replace
their actual target, recovery, writer-quiescence or approval requirements.

```sh
python3 scripts/plan-platform-cutover.py \
  --inventory /private/tmp/cutover-inventory.json \
  --out /private/tmp/cutover-review.json
```

The only output is a new JSON file with mode0600. Existing files and symlinks
are refused. There are no execution, approval, clock-override, cloud, SQL or
command modes. No reference is opened, no credential is read, and no command is
generated or executed. Use a fresh output path for a refreshed inventory.

**Prepared** means that a bounded input passed internal consistency checks and
has been bound by its raw SHA-256, along with the generator's source SHA-256.
Every output remains `execution: not-authorized`, `preparation: review-packet-only`
and `readiness.status: not-established`. A supplied evidence hash is labelled
`supplied-unverified`; it never becomes live proof, approval or launch
qualification. This tool does not establish that a purported evidence file
exists, belongs to the target, is current or satisfies its gate.

## Supplementary local preparation evidence

Keep a secret-free companion manifest for local artifact/rehearsal bindings,
complete writer/restart coverage gaps, image-retention obligations and abort
states. Bind each file by exact bytes/SHA-256, its original source revision and
actual recorded timestamps. A source tool revision may differ from the prepared
application image inputs; record both, and claim equivalence only for explicitly
compared payloads or source files. Never relabel local rehearsal database
identities, catalog hashes, migration receipts or canonical checkpoints as
production observations. Local images keep `publishedManifest: null` and belong
in this supporting manifest rather than the registry-image fields.

This companion is review material, with no commands to dispatch, writer controls,
cleanup authorization or permission to reactivate suspended pruning. Unknown
live inventory stays unknown. A historical image/UID or a suspended CronJob
observation is a retention/reconciliation obligation, not proof of current
absence, quiescence, publication or safe deletion. Keep GKE, Cloud Run revisions,
Jobs, recovery and rollback image pins until complete live inventory and the
shared publisher/deployer/pruner lock have been separately verified.

## Qualification, cutover and rollback timing

The retained SQL qualification window accumulates native recovery history while
GKE remains authoritative. Keep the existing indexers and other source writers
running during that wait; it is not a week-long production migration or a
frozen-source snapshot. Stopping only the two indexers also does not quiesce API,
collector, authorizer, scheduled or manual SQL writes.

At the separately approved final cutover, drain and stop every source writer and
its restart authority, capture the final canonical checkpoints and uncertain
outcomes, then perform the reviewed final transfer and reconciliation. Start the
single target writer lineage only after those checks pass. The source database
stays frozen/read-only throughout the seven-day rollback window after actual
cutover; do not resume old indexers while target writers run. Any rollback after
target writes needs reconciliation and explicit authority. Native SQL coverage
and these seven stable post-cutover days are separate gates; elapsed time in one
window does not satisfy the other or authorize retirement.

## Input contract

Use one secret-free JSON object with exactly these top-level fields. Unsupported
fields, duplicate keys, fractional/nonfinite JSON numbers and files over1MiB
are refused. Hashes are lowercase64-character SHA-256 strings. Revision is an
immutable40-character Git SHA. Timestamps use UTC `YYYY-MM-DDTHH:MM:SS[.ffffff]Z`.
Costs are nonnegative decimal **strings**, with up to six fractional digits.
No passwords, DSNs, tokens, environment values, command arguments or secret
payloads belong in this inventory or its references.

| Field | Required contents |
| --- | --- |
| `schemaVersion` | Integer1. |
| `observedAt` | Inventory collation time, no later than now and at most24h old. This never refreshes the separate native observation timestamps. |
| `release` | `revision`, desired `schemaSha256`, `migrationSetSha256`, `indexSetSha256`, and `images`. The fingerprint recipes must be the same in source, target and desired-release evidence. |
| `source` | `observedAt`, `clusterResource`, canonical CNPG `primaryUID`, `database: aggro`, `databaseOID`, the three observed schema/migration/index hashes, `evidenceSha256`, and `checkpoint`. |
| `target` | `observedAt`, exact `resource: projects/ben-gcloud/instances/NAME`, actual `createTime`, matching `connectionName: ben-gcloud:us-central1:NAME`, `database: aggro`, `databaseOID`, the same three observed hashes, `evidenceSha256`, and `dataState`. |
| `writers` | All eight families below, each with separate `source` and `target` coverage objects. These sides identify the SQL database written, rather than the platform hosting the process. |
| `transfer` | `method`, `destinationPreparation`, `destinationApprovalEvidenceSha256`, `emptyDestinationEvidenceSha256`, `dumpEvidenceSha256`, `postRestoreEvidenceSha256`. |
| `rollback` | `targetWriteState`, `handoffAt`, `handoffEvidenceSha256`, `firstTargetWriteAt`, `observationEvidenceSha256`. |
| `budget` | `costEvidenceAt`, `reviewExpiresAt`, `overlapExpiresAt`, `maximumUsd`, `overlapCostsUsd`, `retainedTargetMonthlyUsd`, `retainedSourceMonthlyUsd`, `cleanupOwner`. |
| `evidence` | Every gate name below, each mapped to its receipt/artifact SHA-256 or `null`. |

`release.images` has exactly `api`, `worker`, `console`, `authorizer` and
`controller`, with an optional pair of `chainIndexer` and `marketIndexer` keys
when the separate legacy images also need binding. Every nonnull image requires an
immutable `us-central1-docker.pkg.dev/ben-gcloud/nft-market/NAME@sha256:DIGEST`
reference. An unpublished API or console may be `null` for preparation, producing
an explicit release-publication gap. Local Engine IDs and config digests never
substitute for a published reference. An unselected, separately gated authorizer
or controller may be `null`.
An unselected worker or legacy indexer may also be `null`, producing a specific
image/manifest gap. Published chain/market images do not establish that a
combined target worker/process has been selected or qualified.
Referenced image evidence must separately bind each image's actual source and
review; a syntactically correct digest does not prove a build or publication.

Source and target database OIDs and observed hashes may be `null` to record a
specific missing-evidence gap. A mismatch against desired release fingerprints
also remains an explicit reconciliation gap; an older source schema is not
silently treated as the final migrated schema. `target.dataState` is one of
`unknown`, `empty`, `qualification-fixture`, `production`.
Each database observation must be no later than the overall inventory collation.
Historical observations are retained byte-for-byte and produce explicit stale
native-evidence gaps when older than24h. `nativeObservationReview` keeps each
supplied timestamp, whether its age is within24h, and a `supplied-unverified` or
`stale-supplied-unverified` status; `nativeIdentityVerified` always stays false.
A fresh wrapper timestamp cannot refresh native facts. Fresh actual identities
are still required at cutover; a historical packet cannot establish that a
workload is currently running, a database is empty or a writer is stopped.
Desired `release.schemaSha256` and `release.indexSetSha256` may also be `null`
when no consistent catalog fingerprint is available. The desired migration-set
hash remains required. Never relabel a source-file/DDL hash as observed catalog
evidence. For a migration-set recipe, use SHA-256 of UTF-8 JSON for the sorted
`[[migration_id, checksum], ...]` pairs with separators `(',', ':')`; derive
expected checksums from immutable Git migration bytes and observed checksums
from the actual `schema_migrations` receipt. Keep absent evidence `null`.

`source.checkpoint` is `null` or an object with `slot` (nonnegative integer),
`blockHash` (SHA-256-shaped32-byte hex), `observedAt` and `evidenceSha256`.
It remains **an observation** even when recent. It cannot be used as the final
handoff point while source writers are active. A fresh frozen-source
slot/`block_hash`, claims and submission-outcome reconciliation are separate
requirements.

## SQL writer coverage

| Family | Required target SQL role |
| --- | --- |
| `api` | `aggro_api` |
| `authorizer` | `aggro_authorizer` |
| `indexer` | `aggro_indexer` |
| `console` | `aggro_console_web` |
| `collector` | `aggro_console_collector` |
| `controller` | `aggro_capacity_controller` |
| `migration` | `aggro_migrator` |
| `operator` | `aggro_operator` |

Each family has this shape; repeat it for all eight families:

```json
{
  "source": {"state": "unknown", "resources": [], "evidenceSha256": null},
  "target": {"state": "unknown", "resources": [], "evidenceSha256": null}
}
```

Coverage `state` is `unknown`, `absent` or `present`. `absent` requires an empty
list; `present` requires at least one resource. An absent family still requires
a receipt proving its absence and restart authorities. `unknown` and absent
evidence become gaps. Coverage declarations do not prove completeness.

Each resource has exactly `resource`, `sqlRole`, `image`, `startAuthority` and
`state`. Resource identifiers begin with `projects/ben-gcloud/`,
`github/BenElferink/nft-market/` or `operator/`; they are identifiers, not URLs or
shell commands. Source SQL roles record the observed legacy role without
pretending it is already scoped. Target roles must match the table. `image` is
an immutable registry digest reference or `null` (an explicit pin gap).
`startAuthority` is `request`, `continuous`, `schedule`, `ci` or `manual`.
Resource `state` is `running`, `stopped` or `unknown`.
An unknown `sqlRole` may be `null`, producing a gap. Never infer it from a
Deployment, service-account or Secret name or inspect a credential to fill it.

Include all chain, market and catalog workers, CMS/console writes, collectors,
controller/accounting, migration Jobs, CI/manual repairs and restores. Include
provider-admission accounting even for `chain-check`/`replay-check`, archive
cache/pin writes during repair dry runs and queue-start commands. A shared
worker/collector can appear in both families with its separate SQL identities.
Duplicates within one side/family are refused. There are at most16 resources
per side/family and128 combined. Namespace names, replicas at zero or the
maintenance fence alone do not prove that a writer cannot resume.

## Transfer and rollback boundaries

`transfer.method` is `unselected` or `full-logical-restore-then-migrate`.
`destinationPreparation` is `unselected`, `use-verified-empty-database` or
`replace-exact-cold-database`. The last choice requires
`target.dataState: qualification-fixture`; the empty choice and an
`emptyDestinationEvidenceSha256` require an observed empty database.

The cold qualification database already contains a migrated schema and
synthetic markers. A later full source dump cannot be restored over it. A
reviewed packet must propose **separately approved replacement of that exact
database**, retaining the SQL instance, deletion protection and backups, then
prove the receiving database empty. A different receiving database requires a
separate identity-bound plan; this generator does not silently create one.
There is no data-only merge, trigger bypass, automatic database replacement or
instance deletion. Logical transfer must preserve ACLs with explicit
owner/default rebinding, migrate the restored source schema, and verify
constraints, original bytes, NULL/known-empty, signed payloads and application
and archive invariants. A local rehearsal is supporting evidence only.

The rollback write boundary starts at the **exact final handoff**, including
any target migration, repair or provider-admission write after it:

| `rollback.targetWriteState` | Required fields and review path |
| --- | --- |
| `unknown` | `firstTargetWriteAt: null`. An unobserved handoff has both handoff fields `null`. Select preserve-both-and-reconcile. |
| `none-since-handoff` | Exact `handoffAt`, handoff and observation evidence hashes, `firstTargetWriteAt: null`. Conditional source-resume review only. |
| `writes-since-handoff` | Exact handoff and observation hashes; `handoffAt <= firstTargetWriteAt <= observedAt`. Select preserve-both-and-reconcile. |

These supplied claims remain unverified. Before resuming source, separately
prove no target write, source unchanged, target/restart paths stopped and exact
maintenance recovery completed. After any target write or uncertainty, stop
target writers and preserve **both** databases/receipts; reconcile credits,
signed bytes, unknown submissions/candidates, claims and canonical/archive
checkpoints before a separately reviewed rollback. DNS/image rollback and blind
schema downgrade do not reverse data. Source resume is never automatic.

## Deadlines, costs and gates

Cost evidence must be at most48h old. Review expiry must be in the next24h and
no later than overlap expiry; overlap expiry is at most31days away. These are
review bounds, not funding authority. The overlap ceiling must be positive and
no more than the existing $450 refusal threshold. Known costs cannot exceed
it; it is not a billing cap or permission to spend that amount.
An undecided `costEvidenceAt`, `overlapExpiresAt`, `maximumUsd` or `cleanupOwner`
may be `null`, each producing an explicit gap. Review expiry is still required;
it describes evidence-preparation lifetime and promises no cutover date. The
cold-stage funding/TTL does not become a production-overlap budget. Any proposed
ceiling always remains `maximumIsApproved: false`.

`overlapCostsUsd` has exactly `sourceHosting`, `targetSql`, `targetServices`,
`network`, `providers`, `archiveAndBackups`, `registryAndCollectors`, `frontend`,
`rollbackRetention`. Use a decimal string or `null` for each. The packet sums
known costs exactly; any unknown component leaves the total forecast `null`.
If every component is unknown, even the known subtotal stays `null`.
Define a consistent, nonoverlapping scope for the whole overlap interval in the
referenced cost evidence. The two retained monthly costs are decimal strings
or `null`; include retained disks, backups and soft-delete obligations.
`cleanupOwner` is a bounded owner identifier. Expiry never deletes anything.

`evidence` requires exactly these keys, with SHA-256 or `null` values:
`identity`, `writers`, `nativeRecovery`, `canonicalReplay`, `targetCapacity`,
`rolesAndNetwork`, `quiescence`, `transfer`, `handoff`, `imageRetention`,
`cutoverApproval`, `rollbackApproval`, `retirement`. The generated gate rows
describe their requirements and owning issue. Every supplied reference still
requires independent provenance, freshness and content review.
`gatePhases` distinguishes first-cutover gates from `rollbackApproval`
(rollback-only) and `retirement` (retirement-only). Seven stable days **after**
cutover are a later retirement prerequisite, never an impossible prerequisite
for the first cutover. None of the phases is authorized or verified here.
Fresh source-bound NFT-180 recovery/canonical acceptance and exact cutover/
transfer authorization precede initial production quiescence, database
replacement, transfer/migration and traffic changes. Later post-restore
reconciliation does not waive that earlier gate.

The packet calculates when the instance reaches seven days of age but explicitly
does not equate age with actual seven-day native recoverability. Synthetic SQL
RPO/RTO is not full production/application recovery proof. After actual
cutover, retain the frozen source and backups for at least seven stable days;
that separate rollback clock has no finish date during preparation. Complete
overlap/recovery/rollback image pins and disable or hand off pruning under the
shared publisher/deployer/pruner lock before cutover or retirement. A known
registry namespace alone does not satisfy this gate.

Stage funding and retained SQL do not authorize production transfer, traffic
cutover, Adder/archive activation, authorizer release, signing/trading,
controller/scheduler activation or GKE retirement. See the separate NFT-119,
NFT-180, NFT-192, NFT-197, NFT-198, NFT-199, NFT-200 and NFT-264 gate rows.

Focused offline verification:

```sh
python3 -B -m unittest discover -s scripts -p 'test_plan_platform_cutover.py' -v
```

## Disposable local single-writer rehearsal

`scripts/rehearse-cutover.py` exercises the SQL handoff contract on two fresh,
locally cached PostgreSQL16.13 containers. It is separate from the production
binary and uses `backend/cmd/cutover-rehearsal`. Its default invocation displays
help without creating resources. To opt in, supply a new private evidence path:

```sh
python3 scripts/rehearse-cutover.py --run \
  --out /private/tmp/local-cutover-review
```

The launcher uses the explicit local Unix Docker socket at
`~/.docker/run/docker.sock` (override with `--docker-socket`). It never discovers a
Docker context, pulls an image, reads registry credentials, uses a Docker volume,
accepts a cloud target or creates a backup/restore clone. It uses an empty private
Docker configuration and disables PostgreSQL password/service discovery. Both
servers use new loopback ports (never55690), tmpfs data, one CPU,512MiB and128PIDs
per server. Readiness requires `pg_isready -h 127.0.0.1`; initialization socket
readiness is insufficient. The reviewed Go1.27.3 runtime must already exist at
`/private/tmp/aggro-go-1.27.3/go/bin/go`; dependency downloads are disabled.

The phases are deliberately distinct:

1. **Prepare and drain.** Reuse the immutable schema/recovery fixtures through042,
   including pending candidates, submitted signed CBOR, retained claims, exact
   large economic values, original archive bytes and NULL versus known-empty
   data, plus automatic provider-recovery history, exact retry deadlines and an
   unfinished provider-deferred job. Preserve the collector-only recovery helper
   and its concurrent indexes, and verify its restored allow/deny role boundary.
   Open real SQL sessions for all eight role families. API, indexer,
   authorizer, console-auth and collector sessions execute actual writes; the
   other families hold sessions without inventing additional privileges. Set
   all eight source and target identities NOLOGIN, prove existing source
   transactions still block checkpointing, then resolve acknowledged commits,
   an explicitly terminated authorizer transaction and rollbacks. Refuse the
   checkpoint until every source client has drained. Verify native login denial
   for every role on both servers. The maintenance fence alone does not do this.
   After closing the owned fixture actors, allow at most five seconds for native
   backend absence to become observable. Close/termination dispatch alone never
   satisfies the barrier; remaining clients, read errors or cancellation refuse
   the checkpoint. The held-transaction negative control remains immediate.
2. **Final frozen checkpoint.** Record source/target PostgreSQL system IDs and
   database OIDs, the final canonical cursor, immutable migration inventory and
   supported fixture table/catalog/ACL/sequence/invariant digests. System IDs must differ;
   equal database OIDs across independent clusters are valid. Every later SQL
   phase requires this private receipt's exact SHA-256 and rechecks the native
   pair before mutation. A deliberately wrong target identity must be refused
   before role mutation. Verify the target has no application namespace objects:
   inspect relations, functions and dependencies on the fixture namespaces, and
   reject nondefault schemas. Real committed enum and domain controls must each
   pass the former table/function-only check, fail the namespace-object guard,
   then be removed with native emptiness reverified before the checkpoint or any
   transfer. This catches namespace-owned types and other objects that would
   survive a table-only restore check.
3. **Interrupted-transfer negative.** Create one local final-transfer custom dump
   from the frozen source, then deliberately truncate only its payload tail.
   Verify its complete TOC remains readable and require native verbose restore
   evidence of table creation and table-data processing before terminal failure.
   Journal target-write uncertainty **before** dispatch. Use a single transaction
   and exit-on-error; reconcile the exact target back to empty after that
   terminal failure. Keep both states present and refuse source restart even
   when the failed transaction left the destination empty.
4. **Separately planned full transfer.** Only after that terminal failure and
   exact empty-target reconciliation, journal the second scenario's own intent
   and restore the complete final dump. This is a preplanned fixture scenario,
   never an automatic retry of an uncertain/nonempty restore. Explicit local
   admin/SET ROLE support permits transfer while application logins stay
   suspended; restore preserves the migrator's ownership and performs the
   reviewed diagnostic-owner binding. Compare the supported fixture snapshot
   against the source while **every target role remains paused**. Read all four
   original archive CBOR payloads through the restored locators and immutable
   local object generations; missing, corrupt and wrong-generation reads must
   fail. These are read-only checks, without backup registration or eviction.
5. **One target lineage and rollback refusal.** Admit only the target indexer,
   verify automatic Ogmios continuation against a literal-loopback peer without
   resetting persisted retry deadlines, and record its explicit successor state.
   Recheck the original checkpoint, signed intent and deferred-job data-error
   budget. Logical replacement does not prove remote physical session closure.
   Advance a dedicated new fixture claim, then dispatch a second transaction's
   COMMIT without consuming its acknowledgement and close that client transport.
   Record the acknowledgement as unknown and independently observe the eventual
   native attempt count. Suspend the target role again. Verify the frozen source
   remains unchanged and compare the target against its explicit post-recovery
   snapshot; only the dedicated new target claim's two documented fields may
   differ from that snapshot. Recovery tables remain in the comparison. Preserve
   original chain, economic and signed-intent invariants and both databases through the
   refusal checks. Every source restart remains denied after restore/data writes
   or uncertainty; there is no source-resume command or automatic rollback.

The two new marker IDs are `local-cutover-drained-receipt` and
`00000000-0000-4000-8000-000000000294`. They do not replace or weaken assertions
about the original signed receipt, pending/submitted intent, claim41, credit,
NULL/known-empty, economic or archive fixtures. The original tables are compared
before and after drain with only these exact new marker rows excluded. After
transfer, normalization covers only the new claim's token17→18 and its
intentionally uncertain attempt1→1or2; every other field remains exact.

This proves bounded **local SQL session and fixture behavior**. Captured catalog
queries cover the objects used by this fixture, not every possible PostgreSQL
object, extension or system-catalog change. The namespace-object empty-target
guard is broader than the fixture snapshot comparison; it must pass afresh
immediately before each restore. A matching fixture digest alone never proves
an arbitrary destination empty. Restart paths
(`request`, `continuous`, `schedule`, `ci`, `manual`) are modeled by the role's
native login barrier, not by actual Kubernetes/Cloud Run/CI processes. It does
not establish a complete deployed writer inventory, drain actual HTTP services,
stop a real scheduler or bind production credentials. Console operational reads
remain read-only; the console role's existing `console_auth` DML is exercised
separately. No production grants or migrations are added. The privileged local
fixture admin remains available only for capture, transfer and inspection; this
is an explicit local control channel, not evidence of a production write fence.

Evidence files are private, exclusive and retained with the final transfer dump,
local archive objects and command log. Work is bounded to20minutes; cleanup has
an independent70second ceiling. Cleanup verifies exact container IDs, names,
image and ownership labels before deletion and records exact-ID absence. A lost
create acknowledgement plus name404 remains unknown and requires reconciliation.
Disposal of these two exact local fixtures occurs only after both states have
been preserved through the refusal checks; it grants no production rollback or
retirement authority. Receipts always retain `productionCutoverQualified: false`,
`targetPITRQualified: false` and `sourceRestartAllowed: false`. Native Cloud SQL
coverage, production recovery/replay, deployment, target capacity, approval,
provider/load/cutover and GKE retirement gates remain open.
