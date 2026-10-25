# Registry reference preservation review

`python3 scripts/plan-registry-preservation.py --inventory INPUT.json --out NEW-PACKET.json`
produces an offline, secret-free review packet for the fixed Artifact Registry
repository `projects/ben-gcloud/locations/us-central1/repositories/nft-market`.
It reads one normalized JSON file. It does not import a cloud client, inspect the
environment for credentials, run subprocesses, resolve tags, verify OCI bytes,
change the registry or resume pruning. There is no apply mode.

The packet reports known required immutable roots and their reasons, conservative
OCI relationships, unresolved references, preservation dispositions and evidence
gaps. Every output has `execution: not-authorized`, `authorizesDeletion: false`
and `authorizesReactivation: false`. Even `supplied-metadata-consistent` means
only that the supplied metadata passes these checks. This is neither an execution
plan nor proof that collection was complete or trustworthy.

## Normalized input

Version 1 has exactly these top-level fields:

| Field | Contract |
| --- | --- |
| `schemaVersion` | Integer `1`. |
| `observedAt` | UTC collection timestamp. |
| `repository` | The exact repository resource name above. |
| `scopes` | Exactly the eight named collections below; unknown collections are `null`. |
| `frozenPins` | Collection of explicit frozen migration, recovery, rollback, release or static-publication pins. |
| `catalog` | Collection of immutable image URIs known to be present in the repository. |
| `oci` | Collection of manifest relationship metadata, with its source evidence hashes. |
| `pruning` | The suspension guard and explicit future pruning disposition below. |

A collection is `null`, or has exactly
`{observedAt, complete, evidenceSHA256, absenceBasis, items}`. `complete` is
`true`, `false` or `null`; an unavailable, truncated or partial list must never be
normalized to `true`. `evidenceSHA256` is a lowercase 64-character SHA256 of the
retained source receipt, or `null` when unavailable. The planner records the input
file's actual byte hash separately. It does not open, fetch or authenticate a
referenced receipt. UTC timestamps use `Z` or `+00:00`, with up to six fractional
digits. Evidence older than 24 hours, evidence newer than collection, future
collection, missing hashes and incomplete/unknown coverage remain gaps. Override
`--now UTC` only for an explicitly dated reproducible offline review; it does not
refresh evidence.

`absenceBasis` is `observed-list`, `zero-parents` or `unknown`. An observed complete
empty list is distinct from an unknown list. `zero-parents` is supported only for
Run revisions/executions/worker-pool revisions and requires a fresh, complete,
hash-bound inventory with zero corresponding parents. A timed-out list is
unknown; it never proves zero resources. Do not infer parent absence from a child
query or infer global absence from a single region.

The exact scope names are:

| Scope | Include every supplied reference, including inactive resources |
| --- | --- |
| `gkeWorkloads` | Workload templates, init/ephemeral containers and runtime Pod images, including scaled-down, suspended and terminal objects when inventoried. |
| `runServices` | Every service template image. |
| `runRevisions` | Every revision, including revisions receiving no traffic. |
| `runJobs` | Every Job template. |
| `runExecutions` | Every execution, including completed executions. |
| `workerPools` | Every worker-pool template. |
| `workerPoolRevisions` | Every worker-pool revision. |
| `otherConsumers` | Other regions/projects, CI, external publishers/deployers or other known consumers of this repository; leave `null` when coverage is unknown. |

The six Run collections are restricted to resource names beginning
`projects/ben-gcloud/locations/us-central1/`. Their coverage is regional, not
project-wide. `otherConsumers` provides an explicit place for unresolved wider
coverage. GKE additionally requires `context`, `clusterUID`, and
`namespaceCoverage: all-namespaces`; the context is
`gke_ben-gcloud_us-central1_aggro`. A supplied current cluster UID is an observed
identity, not historical ownership evidence. Partial namespace coverage stays a
gap. No source or traffic state is inferred from a name.

Each scope item has exactly:

```json
{
  "resource": "projects/ben-gcloud/locations/us-central1/services/example",
  "uid": "observed-native-uid",
  "parent": null,
  "containers": [{
    "name": null,
    "source": "template",
    "image": "us-central1-docker.pkg.dev/ben-gcloud/nft-market/public-api@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "resolvedImage": null,
    "resolutionSHA256": null
  }]
}
```

This example uses a synthetic digest. Resource/UID fields are opaque public
identifiers, never URLs or payloads. GKE resource names start `k8s/`. Child items
must identify a `parent` resource in the corresponding parent collection; other
items use `parent: null`. Missing/conflicting UIDs, empty/unknown `containers`,
unknown requested images and `source: unspecified` remain gaps. Container source
is `template`, `runtime`, `init`, `ephemeral` or `unspecified`. A native unnamed
container uses `name: null`; stable record/container ordinals preserve its
provenance. Duplicate template/runtime records retain separate reasons.

Image values are canonical image references without a URL scheme or credentials.
An immutable reference contains a full repository path and a lowercase SHA256
digest. A tag without a supplied immutable resolution stays unresolved. A
`resolvedImage` must be immutable, from the same image repository, and have a
`resolutionSHA256` when different from the request. Both supplied immutable
values remain roots. An OCI index and its platform child may differ; supplied
child relationships explain the difference. A missing relationship remains a gap
and both digests are preserved. External immutable images are retained as
`outside-registry-preserve-reference`, without a registry deletion classification.

Frozen pin items are exactly `{image, reason, evidenceSHA256}`. `image` must be
immutable and `reason` is `migration`, `recovery`, `rollback`, `frozen-release` or
`published-static`. A published worker with static verification is an explicit
pin; it is not evidence that a worker is deployed or running. The operator must
supply all frozen migration/recovery/rollback commitments or retain a coverage
gap. Do not fabricate pins or completeness to fill the contract.

Catalog items are immutable URIs in the fixed repository. OCI items are exactly
`{image, children, subject, evidenceSHA256}`: image/children/subject are immutable
URIs in that repository; `subject` may be `null`, and `children` may be empty.
Only manifest relationships belong here, not raw manifests, config/layer payloads
or keys. All OCI relationships and provenance hashes remain **unverified imported
metadata** (`OCIBytesVerified` and `providerProvenanceVerified` remain false).
Required closure conservatively preserves children, subjects, referring parents,
referrers and related siblings. Missing nodes/catalog entries/provenance stay
gaps, but known related nodes are still preserved. Unreferenced known digests
are `preserve-unclassified`, never deletion candidates. Config/layer storage
remains provider-owned; this packet does not authorize separate blob cleanup.

## Suspension and future coordination

`pruning` has exactly `{disposition, dispositionSHA256, guard, coordination}`.
The honest initial `disposition` is `unknown` unless a separate explicit decision
exists. It remains a gap. The alternatives are `ongoing-disabled` and
`reviewed-shared-coordination`, each requiring `dispositionSHA256`. Suspension
alone does not establish either human decision.

`guard` is `null` or exactly:

```json
{
  "context": "gke_ben-gcloud_us-central1_aggro",
  "resource": "k8s/registry-cleanup/CronJob/registry-retention",
  "expectedUID": "9c734ff7-f6ee-4822-9126-81ff9103f75f",
  "observedUID": "9c734ff7-f6ee-4822-9126-81ff9103f75f",
  "suspended": true,
  "idleVerified": true,
  "observedAt": "2026-10-25T00:00:00Z",
  "evidenceSHA256": null
}
```

The example intentionally lacks evidence and therefore remains a gap. Both UIDs
must match the guarded original CronJob. Fresh hash-bound suspended/idle evidence
is required; a replacement CronJob cannot silently inherit this guard. The
planner never changes this object.

For `unknown`/`ongoing-disabled`, `coordination` is `null`. For
`reviewed-shared-coordination`, it is `null` (gap) or exactly
`{outsideGKE, allActorsCovered, lockResource, observedAt, evidenceSHA256}`.
Both booleans must be true, evidence must be fresh/hash-bound, and `lockResource`
must be an explicit identifier outside `k8s/`. This is only recorded reviewed
metadata: the tool neither implements nor proves a shared lock. Future
reactivation requires separate execution review/authority and a qualified
publisher/deployer/pruner transition outside GKE. Moving only the CronJob image
to Run does not establish that transition. Unknown future consumers stay gaps.

## Review and checks

Input is bounded to 8 MiB, each collection to 5,000 items and each container list
to 256 entries. The parser refuses unknown fields, duplicate JSON keys, nonfinite
numbers, symlink inputs and detected input changes. Use only normalized safe
metadata: no environment/config dumps, tokens, secrets, payloads or credentials.
Errors withhold raw metadata. `--out` creates a new mode-0600 file exclusively and
never overwrites an existing packet. Retain the normalized input, its hash, source
receipt hashes, planner source revision/hash, explicit `--now` when used, and
output together for review. No output status is pruning readiness or authority.

Exit codes are `0` for internally consistent supplied metadata, `2` for a valid
review with gaps, and `1` for refused input/output. Re-run collection only through
a separately authorized read-only workflow; this planner has no collection mode.
The synthetic full contract example is `fixture()` in the focused test file.

```sh
python3 -B -m unittest discover -s scripts -p test_plan_registry_preservation.py -v
```
