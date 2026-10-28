# Review GKE retirement and attributable billing

NFT-200 owns retirement after the actual NFT-198 hosting cutover. Seven stable
days on the new platform, verified recovery, rollback-window closure, a complete
frozen-writer inventory and separate exact-resource retirement authority precede
retirement. Cold target qualification starts none of those clocks. NFT-201's
full-index/catch-up or optional Dingo work is separate; it does not justify keeping
an unused GKE cluster indefinitely.

`scripts/plan-gke-retirement.py` is a local review packet generator. It has no
cloud/auth clients, subprocesses, execution mode, deletion requests or commands.
Every result says `execution: not-authorized`, `authorizesRetirement: false` and
`realizedSavingsClaimed: false`. A candidate is only an item to review. Native
readbacks and separately authorized mutation belong to the operator.

```sh
python3 -B scripts/plan-gke-retirement.py --inventory /private/tmp/safe-inventory.json --out /private/tmp/retirement-review.json
python3 -B scripts/plan-gke-retirement.py --inventory /private/tmp/safe-inventory.json --evidence /private/tmp/retirement-evidence.json --out /private/tmp/retirement-review-updated.json
python3 -B -m unittest discover -s scripts -p test_plan_gke_retirement.py -v
```

Output paths must be new; files use mode0600. Omit `--out` for stdout. Exit2 means
review gaps/deferred resources remain, exit1 means input was refused, and exit0
only means supplied evidence is internally consistent. Exit0 never grants
permission. `--now` accepts an explicit UTC timestamp for reproducible offline
review; historical input is not fresh execution evidence.

## Snapshot and review facts

The supported metadata-only snapshot has schemaVersion1, kind
`P-NFT-13-safe-preparation-inventory`, project `ben-gcloud` and context
`gke_ben-gcloud_us-central1_aggro`. Its eight `reads` sections are `workloads`,
`postgres`, `storage`, `routing`, `disks`, `forwardingRules`, `addresses` and
`sqlInstances`; each has status `observed`, observedAt and data. The first four
contain Kubernetes `items`; the others are arrays. Do not supply Secrets,
credentials, private payloads or raw environment values. Inputs must be bounded
regular nonsymlink JSON files; duplicate keys and nonfinite values are refused.

IDs are exact metadata tuples, not name-prefix selectors:

- `k8s/<namespace-or-_cluster>/<Kind>/<name>`, scoped to the fixed context.
- `gcp/compute/<projects/...>` from the native Compute selfLink.
- `gcp/sql/<connectionName>`; Cloud SQL is always retained, including the protected
  main SQL instance. This tool cannot make it a retirement candidate.
- `gcp/container/projects/ben-gcloud/locations/us-central1/clusters/aggro`; its
  original/observed native cluster UID requires a separate metadata receipt.

The default packet deliberately lacks ownership, writer, completeness, cutover
and authority evidence. It does not infer any of them from labels, names, empty
arrays, resource age, a healthy Pod or a current UID alone. The bounded snapshot
also does not establish complete network, bucket, external-consumer or image
inventory. Missing facts remain gaps.

An optional evidence JSON object contains:

| Field | Supplied fact |
| --- | --- |
| schemaVersion, inventorySHA256 | Integer1 and SHA256 of exact snapshot bytes |
| clusterIdentity | resource, expectedUID, observedUID and receiptSHA256; compare original identity with fresh native identity |
| inventoryComplete, scopeCoverage, dependencyInventorySHA256 | Explicit completeness and separate reconciliation receipt; scope names are the planner's `COVERAGE` constant |
| records | One explicit review record for every reported ID, including the cluster identity row |
| cutover | Actual cutover/stability/recovery/writer/authority/registry evidence below; null while unqualified |
| billing | Actual retirement and comparable billing evidence below; null while missing |
| preparation | Optional registrySuspension/imageClosure metadata; these do not substitute for cutover or authority |

Each review record has `id`, `expectedUID`, `ownership` (`dedicated`, `shared` or
`unknown`), `ownershipSHA256`, `superseded`, `dependsOn`, `activeReferences`,
`referencesComplete`, `obligations`, `writer`, `frozen`, `freezeSHA256` and
`freezeObservedAt`. Unknown facts may be null/false, never invented as complete.
Only a matching UID and ownership receipt can support a candidate. Every writer
requires fresh UID-bound freeze evidence, not merely a requested replica count.
Unknown writer classification blocks retirement review globally.

`dependsOn` means consumer-to-provider. Native owner UIDs and HTTPRoute parents
are included automatically. PVC/PV claim UIDs and CSI disk handles form coupled
storage groups. An in-use native disk/address or referenced Gateway stays
blocked. A retained/deferred consumer blocks its provider; a blocked storage
member preserves its coupled chain. Cycles also block dependent providers.
Candidates are ordered consumers before providers for review, without producing
a mutation request. Fresh post-stage readbacks must resolve consumers/cascades
before any later separately approved stage.

Backups, ScheduledBackups, ObjectStores and snapshots are retained. Explicit
obligations also retain resources: `rollback`, `retained-backup`, `soft-delete`,
`archive`, `shared-network`, `media`, `console`, `registry`, `recovery-config`,
`recovery-images`, `migration-checkpoints`, `source-required`. Preserve old
Barman/WAL/base backups and archive generations until every recovery obligation
is reconciled; no arbitrary object age-pruning is implied. Missing native plugin
retention policy remains unknown. Do not drop a source PVC/PD because the CNPG
object or cluster was selected; inspect reclaim/cascade policy and exact UID
readbacks, plus residual billed resources and backup/platform health.

## Cutover, images and separate authority

The `cutover` object binds clusterUID, completedAt and receiptSHA256, plus
stableSince/stableThrough/stabilitySHA256. The stable interval must start at or
after actual cutover, span at least7x24hours and have a fresh ending observation.
`writerInventorySHA256`, `recoverySHA256` and rollbackClosedAt preserve complete
fencing and recovery; closure cannot precede the seven-day rollback boundary.
`retirementAuthoritySHA256` and `authorityResourceUIDs` bind the separately
approved exact IDs/UIDs. Omission or a changed UID blocks review.

Require imagePinsSHA256, recoveryClosureSHA256, registryPrunerDisabled true,
registryOverlapInventorySHA256 and sharedPublisherLockSHA256. Every observed
mutable workload image also needs an `imagePins` map from its original reference
to an immutable `repository@sha256:<digest>`; already immutable references are
preserved. Reconcile all Run/GKE revisions, Jobs, workers and rollback images.
The existing Kubernetes registry pruner and shared Lease are not replaced merely
by moving its CronJob image to Run. Do not restart canceled cleanup automation.

`preparation.registrySuspension` may bind id, uid, observedAt, receiptSHA256,
suspended true and idleVerified true to a newer exact-UID suspension receipt.
It can explain an older enabled snapshot; it cannot establish seven stable days
or a qualified shared publisher/deployer/pruner lock. `preparation.imageClosure`
records receiptSHA256, roots/digests counts, completeRunGKEOverlap and
sharedPublisherLockQualified. Partial native closure is useful preparation,
not proof of complete future Run references or permission to prune images.

## Billing evidence after actual retirement

`billing.retirement` records clusterUID, completedAt, receiptSHA256,
afterInventorySHA256, residualsReconciled true and exact removed `{id, uid}`
records. Unknown/protected removed identities or a newer inventory still showing
the same UID remain gaps. Retain the historical before inventory for billing;
its expiry deliberately prevents using it for fresh retirement review.
The UID-bound cutover must precede the supplied continuous stable interval.
Rollback closure must follow at least seven stable days and occur no later than
retirement. The stability observation must cover retirement and cannot be in the
future; its ending observation may be historical for this billing review.
Missing stability proof or contradictory chronology remains a billing gap even
when later comparable billing windows are complete.

Both baseline and post windows need startUTC/endUTC, fullyIngestedDays,
ingestedThroughUTC, evidenceSHA256, basis (`billed-export` or `invoice`), currency,
scopeSHA256, costCategories and attributionComplete true. Require seven or more
consecutive complete UTC days, complete ingestion through the end, matching
window lengths/currency/scope, baseline before cutover and post starting after
actual retirement. A UID-bound actual cutover receipt is mandatory for baseline
ordering. Baseline end must also be at or before post start independently;
identical or overlapping windows cannot qualify even when cutover evidence is
missing. A partial day, export lag or seven calendar labels with holes
cannot qualify. Comparable load and adjustment review requires comparisonSHA256,
loadComparabilitySHA256 and adjustmentsSeparated true.

Coverage includes compute, SQL, disks, network/IPs, backup, storage/soft-delete,
archive, registry/collector, provider and other cloud services. Keep
media/storefront/engineering and one-time migration/backfill costs separate and
visible. Account for credits, prices, discounts, overlap and retained tails.
`COSTS` names the exact metadata categories. This planner checks window/scope
consistency; it does not compute savings, validate invoices or convert estimates
into realized spend. Record actual SKU/usage/cost evidence and launch envelope
separately in NFT-200. Full-index steady-state acceptance remains NFT-201.

See [GKE operations](gke.md), [Cloud Run safety/cleanup](cloud-run.md) and
[migration recovery](migration-recovery.md). Complete resource/reference and
billing proof belongs in Linear; this runbook is a technical contract.
