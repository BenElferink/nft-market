# One launch-profile qualification proposal

`scripts/plan-launch-qualification.py` prepares an NFT-197 approval proposal for
one launch SQL tier and one continuous worker. It complements the
[local load smoke](load-qualification.md), [Cloud Run runtime](cloud-run-runtime.md)
and [recovery contract](migration-recovery.md). It performs no experiment and
cannot produce a controller `Publication`, qualify a profile or approve cutover.

The [qualification evidence collector](qualification-evidence.md) prepares bounded
metadata observations, and the [backup-cost reconciler](backup-cost-reconciliation.md)
separates observed incremental backup-size maxima from explicit cost forecasts.
Both support offline review. Their outputs do not automatically satisfy this
proposal's evidence gates or authorize native collection, funding or execution.

```sh
python3 -B scripts/plan-launch-qualification.py \
  --input /private/tmp/launch-input.json \
  --out /private/tmp/launch-proposal.json
```

Output is an exclusive mode0600 file; an existing file or symlink is refused.
Input is at most1MiB, with exact keys, no duplicate keys, JSON floats or nonfinite
numbers. UTC timestamps use `YYYY-MM-DDTHH:MM:SS[.ffffff]Z`. References are
lowercase64-character SHA-256 values or `null`, never URLs. Monetary decimals
are strings, and cost-component values are integer USD millionths or `null`.
No credential, environment payload, arbitrary command, provider URL or prose
field is accepted. The program has no network, subprocess, approval, execution
or clock-override mode; it opens only the explicit input, its own source for a
fingerprint, the fixed repository cache policy and private-read driver source, and the new output.

## Compact input contract

The complete synthetic shape is `fixture()` in
`scripts/test_plan_launch_qualification.py`. Its hashes and observations are
test data, not receipts to submit. Replace them with exact safe metadata or
`null`; never advance an observation time just because a proposal was prepared.

| Top-level key | Fields |
| --- | --- |
| `schemaVersion` | Integer1. |
| `release` | `revision` (40-character Git SHA), `apiImage`, `workerImage`. Images are immutable `public-api` / `continuous-worker` digests in `us-central1-docker.pkg.dev/ben-gcloud/nft-market`, or `null` with a gap. |
| `source` | `observedAt`, `evidenceSha256`, `primaryUID`, `databaseOID`, `sourceDatabaseBytes`, `dumpBytes`, `migrationSetSha256`, `schemaSha256`, `indexSetSha256`. Each may be `null`. |
| `sql` | Exact `resource`, `connectionName`, `createTime`; nullable `observedAt`, `evidenceSha256`, `databaseOID`, `observedMaxConnections`, `migrationSetSha256`, `schemaSha256`, `indexSetSha256`. |
| `apiObserved` | `observedAt`, `evidenceSha256`, `serviceUID`, `readyRevision`; retained cold-stage integer `minInstances:0`, `maxInstances:1`, `concurrency:1`, `poolSize:2`. |
| `workerObserved` | `observedAt`, `evidenceSha256`, `uid`, `readyRevision`, initially all `null`. A nonnull UID/revision must be a complete matching pair. |
| `proposal` | Nullable `apiMaxInstances` (1–8) and `apiConcurrency` (1–20). These are proposed limits, separate from the observed cold service. |
| `dataPlan` | `method: full-logical-restore-then-migrate`, `receivingDatabase: aggro`, `coldTargetDisposition`, `physical` (below). |
| `workload` | Nullable `totalSeconds`, `trafficSeconds`, `maxRequests`, `maxConcurrency`, `distinctKeys`, `coldStartSamples`, `idleObservationSeconds`, `interruptions`, `requestsPerSecond`, `selectorEvidenceSha256`; optional `characterization` selection below. |
| `provider` | `mode: unchanged-reviewed-source`, nullable `maximumExtraRequests`, `maximumExtraSessions`, `identityEvidenceSha256`, `meterEvidenceSha256`. |
| `funding` | Nullable `maximumExperimentUsd`, `costEvidenceAt`, `expiresAt`, `cleanupOwner`; complete `experimentComponentsUsdMicros` and `monthlyGrossComponentsUsdMicros` maps with nullable values. |
| `evidence` | Every gate below mapped to SHA-256 or `null`. |

This version binds retained SQL `projects/ben-gcloud/instances/aggro-run-sql`,
connection `ben-gcloud:us-central1:aggro-run-sql`, createTime
`2026-10-24T16:24:16.039Z`. A known SQL connection limit must be150; the source's
200 cannot be copied to it. Retained API UID is
`7413b6b9-6a9f-47f3-bc23-0fac5da75849`, with revisions under
`projects/ben-gcloud/locations/us-central1/services/aggro-run-api`.
The proposed worker resource is
`projects/ben-gcloud/locations/us-central1/workerPools/aggro-run-worker`; that
name and a published image prove neither creation nor ingestion. Unknown
observations remain unknown. Historical observations older than24h remain
unchanged and add a refresh gap; future observations are refused.

## Fixed profile and data boundary

The single proposal uses `db-custom-1-3840` (1CPU/3840MiB), declared100GiB,
one manually selected worker (1CPU/2048MiB), worker pool4 and separate collector
pool1. The worker continues while the API scales to zero. API is1CPU/512MiB,
min0/pool2, with the proposed max/concurrency above. Revision overlap remains2;
worker drain/common deadline/cleanup are7/8/1seconds. There is no second-worker
or larger-SQL proposal, no six-profile growth qualification and no controller
or Scheduler activation.

All eight existing role caps remain unchanged: API32, authorizer8, indexer16,
console8, collector4, controller4, migrator2, operator2. Their76 slots plus
reserve10 total86; the70% rule requires a minimum123 connections and allows105
at an observed150. This is connection-budget arithmetic only. Fresh actual
roles, recursive memberships, target OID and connector/private routing still
need independent evidence. Disarmed roles remain in the budget.

`sourceDatabaseBytes` is observed `pg_database_size`, including existing indexes;
it is not logical dump size, compressed size or expected target physical use.
For the retained55,890,451,479-byte source observation, the declared100GiB
planning envelope is:

```text
100 * 1024^3 * 70% = 75,161,927,680 bytes
75,161,927,680 - 55,890,451,479 = 19,271,476,201 bytes (~17.948GiB)
```

That residual is an upper-bound planning allowance for additional migration,
system, WAL/index and restore scratch; it is **not observed free headroom** or a
promise of the restored size. No resize is assumed or proposed. Catalog hashes
require catalog evidence; do not relabel DDL hashes or invent the target OID.

`coldTargetDisposition` is `undecided` or
`replace-exact-cold-database-after-separate-approval`. The cold039 database and
its two markers do not represent the live023 dataset and are not implicitly
disposable. Source safety plus separate data/disposition/funding approval must
precede any mutation. Preserve the SQL instance, deletion protection, backups
and earlier proof. Verify the exact receiving database empty before a full
logical restore; no data-only merge, trigger bypass or silent new database.
Restore/migrate and verify original bytes, NULL versus known-empty, economic and
signed-intent state, claims, owners/ACLs and representative cardinality/skew.

`dataPlan.physical` has nullable `capacityBytes`, `baseUsedBytes`,
`additionalWalPeakBytes`, `additionalIndexPeakBytes`,
`additionalRestoreScratchPeakBytes`, `observedAt`, `evidenceSha256`.
Base means actual whole-filesystem use on the representative target; increments
are conservative peak additions **beyond** that base. Do not count all existing
indexes twice or substitute source database/dump bytes. Actual capacity cannot
exceed the declared100GiB profile in this proposal. Known base greater than
capacity is contradictory. A complete reported budget over70% adds a failing
headroom gap. Known partial usage also has a `knownPeakLowerBoundBytes` subtotal:
when that alone exceeds70% of known capacity, unknown increments cannot conceal
the failure. Full peak/free totals stay `null` until every quantity is known;
no known usage leaves the lower bound `null`, not zero. Unknown capacity cannot
establish a free percentage. Passing arithmetic never becomes verified capacity.

## Bounded workload, costs and interruption

All workload limits may remain `null` during preparation. Before execution,
select an explicit low-traffic peak envelope and selector/response-validator
receipt; daily viewers do not determine peak concurrency. Parser ceilings are
4h total experiment,1h traffic/idle observation,1,000,000 HTTP attempts,160
concurrent requests,10,000 keys,100 cold samples and one interruption. These
are refusal bounds, not performance targets or permission to generate that
load. Proposed HTTP concurrency cannot exceed API max×concurrency. Request
budget must cover the rounded-up sustained rate×duration plus cold samples;
even partly specified limits must admit a possible complete workload within
the hard request/concurrency ceilings. A known rate uses the minimum1second
when traffic duration is unknown, and cold samples reserve at least1request.
Total time reserves at least9seconds
for the worker's8-second common drain deadline and1-second cleanup, beyond
traffic/idle phases. Startup and native owned-resource cleanup may need more
time; the reviewed execution packet and external lifecycle operators must
account for them separately. Unknown
phase lengths use only their minimum when checking impossibility, without
filling the input's unknown fields. Redirects/proxies are forbidden; requests have no body,
responses are bounded at256KiB. Bind the native private URI/identity before
traffic without accepting arbitrary external targets.

The eventual workload must validate actual response identities/owners/string
prices and separate popular warm/cacheable, unique and private/no-store cases.
Only the popular-cacheable phase supplies the95% hit denominator; never pool
it with warmup/private traffic. Cold-start distribution requires native target
observations. Worker evidence requires real canonical/provider/queue freshness,
not eight synthetic jobs. No actual signing or submission is proposed. The
existing loopback-only local harness cannot execute this target plan. The
separate [private-target read runner](private-launch-reads.md) collects bounded
HTTP evidence only after its exact target, funding and lifetime gates; neither
that runner nor this proposal supplies independent native/cache/cost proof.

At low rates, distinguish representative sustained browsing from a short warm
cache characterization. A single hot key requested once per second still
reloads under the five-second market TTL; a long phase cannot simply assume
95% hits. Specify the popular denominator, duration, sample count, cadence and
key skew before choosing execution. A tiny sample inside one TTL can demonstrate
cache operation and conditional latency without establishing sustained hit-rate
acceptance. Preserve measured low-rate fractions and leave separate proof open;
do not lengthen freshness or raise traffic to manufacture a pass.

### Selected low-rate characterization

The optional `workload.characterization` selects the reviewed low-rate experiment.
Missing or `null` legacy selection remains unknown and adds a pre-execution gap.
The schemaVersion stays1; other input keys remain exact. This selection is a
workload definition, with no native IDs, approval, real selector paths or expected
rows invented to make an execution packet pass.

The object has exactly `purpose: sustained-low-rate-characterization`,
`cachePolicySha256` (actual reviewed source hash or `null` while preparing),
`marketTtlSeconds:5`, `perRequestSeconds:15` and `phases`. The planner checks the
hash/TTL against the repository's `/listings/page` cache policy. This proves only
source-file identity; equivalence to a deployed image remains unverified.
Each phase has exactly `kind`, `requests`, `maxSeconds`, `distinctKeys` and
`keyGroup`:

| kind | requests | maxSeconds | distinctKeys | keyGroup |
| --- | ---: | ---: | ---: | --- |
| warmup | 1 | 15 | 1 | shared-feed |
| popular | 700 | 715 | 1 | shared-feed |
| unique | 32 | 47 | 32 | unique-feeds |
| private-authorization | 25 | 40 | 1 | shared-feed |
| private-cookie | 25 | 40 | 1 | shared-feed |
| wallet | 25 | 40 | 1 | wallet |

These ordered allocations are exact:808HTTP attempts,897seconds of phase caps,
1RPS and concurrency1. Four phases reuse one actual feed semantic key; unique
uses32 disjoint keys once each and wallet uses one distinct key:34total.
Five separately collected native cold samples reserve813total attempts, within
the existing1000-request ceiling. Unknown parent limits stay unknown; known
insufficient request, time or semantic-key budgets are refused. Global pacing
is inherited between phases, so later phases reserve their first interval plus
the15second request timeout. A phase cap is not measured elapsed time.

`workloadReview` reports this arithmetic, the exact source policy, and a700-attempt
popular measurement denominator. It records that665hits would be needed for the
unchanged95% target and that first-to-last popular dispatch spans at least699s.
Actual hits, elapsed times and cached-only p95 remain null before execution.
All popular attempts remain in its denominator; warmup, unique, private and wallet
traffic are excluded. Coalesced and rejected requests are separate outcomes,
never quietly reclassified as hits. The popular all-attempt p95 may mix hits and
misses; aggregate counters alone cannot recover a cached-only percentile.

The private-read packet must copy the selected object exactly and bind its phase
counts, caps and semantic keys to it. The assessment can establish complete
reviewed **characterization**, including an honest80–83% or other measured hit
fraction. It leaves `sustainedPopularAcceptanceEstablished:false` and the existing
HTTP acceptance flag false for this selection, including a synthetic100% result.
A short warm sample, a complete characterization or an offline TTL model cannot
close the unchanged sustained95% acceptance gate. NFT275 owns this definition;
NFT197 retains actual representative data, runtime and acceptance proof.

Read-only target SLOs preserve cached p95≤300ms, uncached p95≤1000ms, popular-only
hits≥95% and zero response-identity/invariant errors. Cold samples stay a separate
distribution. Transaction preparation/submission performance remains explicitly
unmeasured and outside this read-only experiment; its separate acceptance and
signing/trading authority are not waived.

Provider bounds include the existing source and proposed experiment together.
Known-zero extra requests/sessions cannot prove ingestion freshness. Leave
identity, eligibility, meter coefficients and quota attribution unknown without
real receipts. Do not require optional Adder/Dingo or enroll a paid provider.

Both cost maps require exactly the existing capacity components:
`sqlCompute`, `sqlStorage`, `backupRetained`, `walPitr`, `archiveStorage`,
`archiveVersions`, `archiveOperations`, `worker`, `api`, `console`, `authorizer`,
`gateway`, `egress`, `provider`, `controllerScheduler`, `collectorRegistry`,
`observability`, `dnsSecrets`, `stackOverlap`. Experimental incremental cost and
gross H730 monthly scope are separate. Explicit zero is known-zero; missing
values are `null`, and any unknown leaves the total unknown. No known values
means even the known subtotal is `null`. Cost evidence older than48h adds a
refresh gap. A proposed experiment ceiling is positive and at most450USD;
known experiment costs above it are refused. Known partial experiment costs
above the hard450USD ceiling are refused even with an undecided selected
ceiling; unknown components cannot make that proposal fit. Known monthly components above
450USD add an acceptance blocker under the existing growth-refusal policy.
Neither amount is a billing cap or authorization. Cold-stage funding and the
retained SQL base estimate do not fund this experiment or establish its total.

### Cost inputs and execution resource requirements

`costInputWorksheet` maps every cost component to its required quantity, liability
horizon and the billing/qualification owner role. Supplied amounts retain
`supplied-unverified` status; missing quantities/evidence stay unknown. A public
unit price alone cannot determine dump/staging transfer, backup retention,
provider sessions, logs, registry storage or existing-stack overlap. Collector
compute is part of the worker; `collectorRegistry` additionally covers runner/copy
Job vCPU/GiB-time through native cleanup and retained registry inputs. Experiment
liabilities and gross H730 costs stay separate. A qualification experiment does
not start the seven stable days after a separately approved cutover. The known
subtotal never becomes a complete forecast, selected ceiling or approval.

`executionRequirements` fingerprints the actual private-read driver and names a
future reviewed Python3.9+ image with ssl/fcntl, trusted TLS roots, private TLS/SNI
and the approved IAM identity. Image digest, resource limits and their evidence
remain null until selected/reviewed; the earlier curl-only probe image does not
satisfy these requirements. Require zero automatic retries, absolute stop and
cleanup deadlines, exact owned UIDs and no credential values in receipts. This
is no Job manifest, image publication or execution packet. The consumed retained
stage Job/clone allowance cannot fund or authorize it.

An optional proposed expiry is future and at most31days away, with room for
the proposed total duration. The output's24h review expiry is preparation
lifetime, not a test/cutover date. Actual approval must name absolute stop and
cleanup deadlines, owner, exact owned UIDs, credential lifecycle, cost scope and
interruption handling. Stop new work at expiry; retain ambiguous receipts and
reconcile before retry. Never prefix-delete source/shared SQL/backups, start a
clone or reactivate registry pruning.

## Preparing with local artifacts

A proposal can reference an application revision whose images have only local
static/capability evidence. Keep `release.apiImage`, `release.workerImage` and
`executionRequirements.runnerImage` null until their published immutable
identities are actually selected and reviewed. Attach a secret-free companion
manifest binding local Engine IDs, config digests, platform, exact payload and
inspection receipts by bytes/SHA-256. Those identifiers cannot substitute for
registry manifests or native adoption. Bind the original application revision
separately from the current preparation tools. If sources differ, identify the
compared runtime inputs and excluded local tools; source equivalence does not
prove byte-identical rebuilds, publication or target admission.

The companion can select proposed runner resources from local capability
measurements, without claiming they are admitted target limits. Preserve local
CPU/memory/PID/tmpfs limits as local evidence. Record the proposed target CPU,
memory and ephemeral-storage requests separately, with native admission,
private route, credential lifecycle and enforcement evidence still unknown.
Autopilot admission may change billable requests or reject the workload;
reconcile actual admitted quantities before funding or dispatch. The old
retained-stage Job/clone allowance never applies to these future operations.

Make the entire lifecycle fit the proposal's maximum four hours, starting at the
first resource mutation or uncertain creation, through exact native cleanup.
Reserve separate bounded intervals for admission/startup, the one full logical
transfer/restore, schema/data/headroom checks, HTTP traffic, idle/cold samples,
worker/interruption evidence and cleanup. The selected HTTP phases alone reserve
897 seconds; the 900-second traffic budget and local capability-smoke deadline
are not a complete resource lifetime. Five cold samples also need time beyond
the selected idle observation. Choose absolute start/stop/cleanup times only in
the later approved execution packet. A phase overrun consumes the common
lifetime; it does not extend another phase or authorize retry.

A direct private logical stream can be a proposed transfer choice. It still
requires fresh source identity, authorized data/disposition, an exact empty
receiving database, bounded copy resources/runtime, byte-count/hash custody and
successful restore/migration verification. Never turn the stream's lack of an
object-staging choice into zero backup, SQL growth, network or retention cost.
If the transfer cannot fit its bound, stop and reconcile the original operation;
review a new plan rather than automatically restaging or recreating it. Keep
source writers authoritative during qualification. Actual final writer drain
and restart-authority fencing belong to the separate
[cutover instructions](platform-cutover.md).

A proposed funding ceiling is a refusal bound chosen for review. Preserve the
original price observation time and nineteen-component worksheet, including
all unknown quantities and post-run liabilities. Conditional CPU/memory
subtotals do not complete a component that also includes unknown registry,
backup or retention costs. Keep both full forecasts null while any component
is unknown; do not infer that the ceiling fits. Bound companion review expiry
by both the packet lifetime and the dated price evidence's validity. The next
funding decision needs complete quantities/horizons, a reconciled total,
absolute deadlines, exact targets and cleanup ownership. The existing retained
SQL budget supplies none of that authority.

## Proposal versus acceptance

Pre-execution gate names are `releaseIdentity`, `sourceSafety`,
`dataAndDispositionApproval`, `emptyDestination`, `targetPrivateRoles`,
`providerBudget`, `fundingAndExecutionApproval`, `interruptionApproval`,
`cleanupAndPruning`. These describe boundaries **before load starts**, not
evidence that must already exist to prepare or approve a proposal: exact
approval precedes mutation, then empty-destination proof precedes restore, then
fresh identity/role/physical checks precede load.

Later acceptance gates are `representativeData`, `postMigrationCatalog`,
`physicalHeadroom`, `apiLoad`, `workerFreshness`, `coldStartAndScaleZero`,
`interruptionReconciliation`, `meteredCosts`, `recovery`. Native seven-day and
application/evidence RPO≤300s/RTO≤4h acceptance are distinct from a ready SQL
clone or synthetic marker proof. Reuse valid existing recovery evidence; this
proposal never requests another clone/forced backup. Seven-day recovery is not
an impossible prerequisite for merely preparing a proposal.

Every output remains `execution: not-authorized`, `preparation: review-only`,
`profileQualified: false`, `targetEvidenceVerified: false`,
`automaticSelectionAllowed: false`, `controllerPublication: null` and both
`cutoverAuthorized` / `registryReactivationAuthorized: false`. Supplied hashes
are `supplied-unverified`; unmeasured acceptance metrics stay `null`. Actual
experiment execution, evidence acceptance, controller publication, production
transfer/cutover and later retirement each retain their separate authority.

Focused offline checks:

```sh
python3 -B -m unittest discover -s scripts -p 'test_plan_launch_qualification.py' -v
```
