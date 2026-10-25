# Go backend on GKE Autopilot

Defaults are project `ben-gcloud`, cluster `aggro`, region `us-central1` and Artifact Registry `us-central1-docker.pkg.dev/ben-gcloud/nft-market`. Publish separate `/public-api`, `/cardano-chain-indexer` and `/cardano-market-indexer` images; this is Artifact Registry, despite older GCR terminology. Infrastructure provisioning is separate from application rollout. The optional [operator console](console.md) uses separate explicit console commands, an additional `admin-console` image and the isolated `console` namespace; ordinary backend operations do not activate it.

`public` contains the Go API exposed through an HTTPS GKE Gateway. `cardano` contains separate chain and market indexer Deployments plus the private holder-fee authorizer for a reviewed `holder-v1` release. `postgres` contains private PostgreSQL 16, the internal transaction pooler, migration Jobs and backup/recovery resources. No database service has an external address.

[NFT media delivery](media-delivery.md) uses native browser image loading and
local stock artwork after an image error. No media optimizer, gateway-pool
configuration, signing secrets or additional service account is required.
Remove retired `MEDIA_GATEWAYS` and `MEDIA_DELIVERY_*` entries from operator env
files; the secret loader rejects these unsupported settings. Older API env
entries do not enable media processing in the simplified runtime.

The API allows its exact canonical storefront origin, explicitly enabled local
development origins, and the fixed preview pattern
`https://nft-market-*-yulegent.vercel.app`. The middle must contain 1–43 lowercase
ASCII letters, digits or hyphens, start and end with a letter or digit, and keep
the complete first DNS label within 63 characters. Ports (including `:443`),
credentials, paths/trailing slashes, queries, fragments, nested subdomains and
noncanonical origins are rejected. Branch and deployment URLs matching this rule
need no Secret patch or API restart. Other project names and differently
truncated Vercel URLs remain denied; see [Vercel generated URLs](https://vercel.com/docs/deployments/generated-urls).

This is a hostname naming rule, not ownership verification or authentication.
Every matching origin can read public API responses and attempt writes; wallet
proofs, signatures, rate limits and trading gates still apply. The origin gate
applies to all API routes when `Origin` is present. Requests without `Origin`
retain their existing behavior. Allowed responses reflect the exact request
origin with `Vary: Origin`; credentialed CORS is not enabled. Canonical
`STOREFRONT_ORIGIN`, `/config`, contract release and trading status are unchanged.

`STOREFRONT_PREVIEW_ORIGINS` is retired with no replacement setting or opt-out
flag. Remove it from operator env files before using the secret loader, which
rejects the key before any mutation. New runtime images ignore leftover values.
For a separately authorized migration, capture the old immutable API image and
the exact legacy Secret field for rollback, then roll out only the new API image
while retaining the field. Verify readiness, existing previews, a matching
preview absent from the old list, and rejected origins before conditionally
removing only that field from `public/backend-api`. Do not use the general secret
loader for this targeted cleanup: it also updates credentials and rolls other
workloads. Rollback must restore the captured field before rolling back the API
image; otherwise restarted old replicas lose preview access. This change needs
no indexer, database, fee or trading-activation rollout.

## Prerequisites and order

Install Go 1.27.3, Docker Desktop/Buildx, gcloud, its `gke-gcloud-auth-plugin`, kubectl, Helm and Python 3. Authenticate gcloud to the billed project. If the SDK's system Python is incompatible, select a supported Python with `CLOUDSDK_PYTHON`; the Makefile does not silently alter your SDK. All tools must be available on `PATH`.

```bash
make doctor
make infra-plan
make infra-bootstrap
make gke-credentials
make deploy-infra ENV_FILE=deploy/gke/.env.local
```

`infra-plan` is read-only. `infra-bootstrap` creates billable resources: a dedicated VPC/private subnet, Cloud NAT, private-node Autopilot cluster, scoped service identities, private media/backup buckets, immutable Artifact Registry tags, static Gateway address and Certificate Manager resources. Repeated runs reuse existing resources. The pinned operators are CloudNativePG 1.30.1, Barman Cloud 0.15.1 and cert-manager 1.21.2. cert-manager leader election uses its own namespace for Autopilot. Legacy peered control planes get a scoped webhook rule; PSC clusters verify the existing private subnet/proxy firewall path. Operator admission is verified during live installation.

`gke-credentials` selects and verifies `gke_ben-gcloud_us-central1_aggro`. Every deployment, secret, status, backup and restore target requires that explicitly selected context and verifies its endpoint/CA against the named Autopilot cluster. It refuses another context. Override `PROJECT`, `REGION`, `CLUSTER` and `CONTEXT` together when targeting another cluster.

`deploy-infra` installs the pinned dependencies, applies backend Secrets, initializes PostgreSQL and distributes its public CA certificate. Application images and indexing do not start at this stage. Provisioning prints the exact API A record and certificate authorization CNAME; configure these at the authoritative DNS provider. TLS readiness requires propagated DNS and an active managed certificate.

## API and pooler replica configuration

`API_REPLICAS` and `POOLER_INSTANCES` each accept only `1` or `2`, defaulting to
`2` independently. Make forwards them as `--api-replicas` and
`--pooler-instances` to the direct Python CLI; invalid values fail before cloud
commands or the registry lock. These configure the public API Deployment's
`spec.replicas` and CNPG Pooler's `spec.instances`. They do not resize PostgreSQL,
change indexer/console replicas, lower resource requests, or alter API routing,
PodDisruptionBudget, images or credentials.

For offline review with an existing local immutable release record:

```bash
make render VERSION=v0.1.0 API_REPLICAS=1 POOLER_INSTANCES=2
# Equivalent direct CLI configuration:
python3 deploy/gke/tools/operations.py render --version v0.1.0 --api-replicas 1 --pooler-instances 2
```

Rendering grants no execution authority and establishes no capacity or savings.
The choices are invocation configuration, not Secret-file settings or fields in
the immutable release record. Keep approved values in the operator's persistent
Make environment or invocation configuration, and pass equivalent options to
every direct CLI invocation that renders or reapplies these owners. Omitting
an override restores the default `2`. In particular, API deploy/rollback and
replay completion reapply the API count; infrastructure application reapplies
the pooler count. `deploy-api` does not apply the Pooler, and `deploy-infra` does
not apply the API Deployment. Neither is a shortcut for a replica-only change:
those existing operations also perform their normal unrelated rollout work.

A proposed reduction needs fresh matching cluster/resource UIDs and current
readiness, traffic/SQL connection capacity, autoscaler ownership and all restart
or reconciliation authorities. Review loss of redundancy and the unchanged
API `minAvailable: 1` disruption budget, capture the previous counts, and verify
that rollback can re-admit Pods. Billing suspension can block both the initial
change and restoring replicas; a source option alone does not make rollback
operationally available. Stage one separately reviewed owner change at a time
with UID/resourceVersion preconditions and post-change health/capacity checks.
A pooler change targets `postgres/Pooler/aggro-pooler`, not its generated
Deployment, which CNPG can reconcile back. Preserve source writers, database,
backups and the suspended registry cleaner. Replica preparation neither proves
hosting cutover nor shortens its separate recovery/retirement gates.

## Operator resources and measured sizing

Operator install and upgrade default to `deploy/gke/operator-resources/production.json`
in Make, the direct operations CLI and the profile loader. This managed profile
requests `100m` CPU and `256Mi` memory for the Barman Cloud controller, preserving
`250m` CPU and `512Mi` memory for each of cert-manager's controller, cainjector
and webhook. Every component requests `1Gi` ephemeral storage with a matching
limit; CPU and memory limits remain unset. The PostgreSQL Barman sidecar remains
separately configured at `250m` CPU and `512Mi` memory, including its existing
limits. A controller-only sizing rollout must not apply the ObjectStore or roll
PostgreSQL.

`OPERATOR_RESOURCE_PROFILE` (or `--operator-resource-profile` for the direct CLI)
explicitly selects another profile. The frozen `baseline.json` retains `500m`
CPU and `2Gi` memory for all four operators as an explicit rollback input.
Profile values make reservations reproducible; they do not establish measured
peak requirements or realized savings. cert-manager's three component resource
settings persist in Helm values; Barman's Deployment resources are inserted into
the pinned upstream manifest before it is applied.

The installer treats the pinned cert-manager chart defaults, enabled CRDs,
leader-election namespace and selected resource profile as the complete Helm
configuration. Every upgrade resets previous Helm values before applying those
inputs, which also removes obsolete CPU/memory limits when returning to the
baseline. Manual Helm customizations are not retained. Inspect `helm get values
cert-manager -n cert-manager --kube-context gke_ben-gcloud_us-central1_aggro`
before a rollout and encode any required additional customization in the managed
installer before proceeding. Before applying the Barman manifest, the installer
reads any existing Deployment and replaces only the operator container's resource
block when it differs from the selected profile. This explicitly removes omitted
limits, including limits previously written by another field manager. The patch
tests the Deployment UID, resource version and container name; a concurrent
change aborts the operation rather than patching a replaced object or container.
Server-side apply ownership conflicts still stop the install and require
inspection; the installer does not force ownership of unrelated fields. Verify
the admitted resources after every successful install or upgrade.

These are four operator components. The PostgreSQL Barman instance sidecar has
separate `ObjectStore.spec.instanceSidecarConfiguration.resources` settings;
[changing those settings can roll PostgreSQL instances](https://cloudnative-pg.io/plugin-barman-cloud/docs/usage/#configuring-the-plugin-instance-sidecar).
Do not change that sidecar, PostgreSQL resources or replica counts as part of an
operator sizing adjustment. [cert-manager recommends supplying resources for all
three long-running components](https://cert-manager.io/docs/installation/best-practice/).

### Read-only baseline and peak evidence

With the expected context already selected, this command only reads the cluster:

```bash
make operator-resource-report > /tmp/operator-resources-before.json
```

The report compares current Deployment templates with admitted Pods, reports
per-container resources, effective Pod requests and current usage where Metrics
Server is available. It includes Pod UIDs, restart/termination state, nodes and
bursting evidence. Controller attribution requires explicit controller references
and matching UIDs through Pod, ReplicaSet and current Deployment. Historical or
incomplete ownership evidence cannot establish current Deployment coverage.
Treat missing metrics, pending Pods, absent components and
unavailable cluster evidence as coverage gaps. Templates describe desired state;
the admitted Pod is the resource-accounting evidence. A report is neither a peak
measurement nor a Cloud Billing export. Keep secret-free evidence, sampling
windows and decisions in the Linear ticket; keep credentials and full unrelated
manifests out of comments.

Before selecting smaller requests, record the cluster version, node cgroup mode,
compute class, scheduling/eviction modifiers and `kube-system/efficiency-daemon`
status. For ordinary general-purpose Pods, [verify bursting support using the
GKE-managed DaemonSet](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/pod-bursting-gke#verify_that_your_cluster_supports_bursting);
version alone is insufficient. Opportunistic bursting is not guaranteed capacity.
[Current general-purpose constraints](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/autopilot-resource-requests)
include a CPU:memory ratio of 1:1–1:6.5 vCPU:GiB, minimum `50m`/`52Mi` with
bursting or `250m`/`512Mi` without it, and `0.25`-vCPU rounding without bursting.
Check constraints for the actual compute class and scheduling configuration;
Autopilot can increase requests. Ephemeral-storage limits must equal requests.

Collect a time series for every component across a representative workload
window, including scheduled backup, sustained WAL activity, certificate
issuance/renewal, webhook admission and recovery. Prefer monitoring CPU rates,
memory working-set/usage, throttling, ephemeral storage and restart/OOM events at
a resolution that captures short peaks. Save the sample interval, peak, sustained
load, missing intervals and Pod replacements. Repeated `kubectl top` snapshots
can aid investigation but do not prove that short peaks were observed. Observe
already scheduled operations during a watch; creating a Backup, restore cluster,
Certificate or renewal request is a mutation requiring an authorized test window.

Choose each component's requests and optional limits from that evidence with
documented headroom for startup and reconciliation bursts. Memory requests must
cover safe operation without relying on spare node memory. A low idle sample or
an illustrative monthly saving does not justify smaller production requests.
If renewal or recovery was not observed, keep the baseline and record the gap.

Inspect every admitted regular container, ordinary init container and restartable
init sidecar. Effective requests must account for concurrently running sidecars
at each init stage, the steady application-plus-sidecar sum, the largest startup
stage and Pod overhead, resource by resource. [Kubernetes schedules from effective
Pod requests](https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/#resource-sharing-within-containers).
Autopilot initializes missing init requests when a Pod is created; changing an
application container later does not necessarily recalculate those init requests.
Verify the replacement Pods instead of inferring a saving from a template diff.

### Operator lease failures and recovery evidence

Investigate unexpected operator restarts before reducing requests. Capture
cert-manager controller, cainjector and webhook, Barman Cloud and the
CloudNativePG controller together: concurrent failures across independently
scheduled operators can indicate a shared API/network interruption, but timing
alone does not establish its cause. An exit code of 1 is not an OOM diagnosis;
retain the termination reason, previous-container logs and incident timestamps.
The CloudNativePG controller is included for incident correlation, although its
resources are outside the four-component resource profile.

With the expected context already selected, take a bounded read-only snapshot:

```bash
make operator-lease-report > /tmp/operator-leases-before.json
# Later, after an observation interval; this compares locally saved identities.
make operator-lease-report OPERATOR_PREVIOUS_SNAPSHOT=/tmp/operator-leases-before.json \
  > /tmp/operator-leases-after.json
```

The report reads operator Deployments, ReplicaSets, Pods, metrics and Leases in
`cert-manager` and `cnpg-system`, retaining the four pinned controller Lease
names and reporting each expected Lease's coverage. It emits selected
health/identity fields rather than
complete manifests, logs, environment variables or credentials. The webhook does
not elect a leader; check its Pod readiness alongside the elected controllers.
Missing workloads, metrics, Lease data or timestamps are coverage gaps. A
restart delta is meaningful only for the same Pod UID and container with a
nondecreasing restart count. Replaced/missing Pods or reset counts require
investigation; a fresh Pod's zero counter does not erase the previous failure.
Holder changes require nonempty string identities in both observations;
missing or malformed identities remain unknown, including in saved snapshots.
Keep both snapshots and the observation interval in Linear.

[`Lease.spec.renewTime` records a renewal](https://kubernetes.io/docs/concepts/architecture/leases/).
Its age relative to the sample clock indicates renewal freshness; it is not the
duration of a lease GET or UPDATE request. Future timestamps suggest clock skew
or inconsistent evidence and must not become a healthy negative age. A command's
elapsed read time includes client startup/authentication and the workstation's
API path; it does not measure a Pod's in-cluster lease UPDATE latency. A fast
read and a recent renewal now cannot explain an earlier timeout or rule out an
interruption between samples. Collection start/end timestamps bound the series
of reads; the report does not collect per-request timings. cert-manager's
[lease duration, renewal deadline and retry period](https://cert-manager.io/docs/cli/cainjector/)
have different meanings; inspect the actual pinned configuration and do not
increase those timers or disable leader election to hide a recurrence.

For an incident, use UTC throughout and correlate evidence over the failure
window, including time before the first timeout and after leadership returns:

- Read the affected Pod's `--previous --timestamps` container logs promptly,
  with a bounded time range/tail, and current logs around reacquisition. Pod
  replacement and log retention can remove the previous-container evidence.
  Save only relevant, reviewed excerpts to Linear. Record the Pod UID, node,
  termination time/reason, leader identity and Lease transitions. Ready now
  establishes current readiness, not continuous availability.
- Inspect existing GKE operations with
  `gcloud container operations list --project ben-gcloud --location us-central1 --filter='targetLink:aggro' --format=json`.
  Describe the matching operation to retain its exact start/end times and
  status. Check cluster upgrade/configuration audit logs and node/system events
  around the same interval. [GKE recreates the API server during control-plane
  upgrades](https://docs.cloud.google.com/kubernetes-engine/docs/troubleshooting/upgrades);
  overlap supports a disruption hypothesis but is not proof of which request
  failed. No matching operation does not rule out API or network disruption.
- Query existing Cloud Logging operator/system records and Cloud Monitoring
  CPU, memory, restart and node-pressure series. Where already collected,
  inspect [API-server latency and error metrics](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/control-plane-metrics),
  especially `apiserver_request_duration_seconds` and
  `apiserver_request_total`, scoped to the cluster and Lease resource/verb.
  Compare requests from different nodes/components and distinguish timeouts,
  throttling, authorization errors and resource pressure. Empty queries can mean
  missing collection, retention, filters or permissions; they do not prove there
  was no incident. Enabling logging/metric packages is a configuration change
  and belongs in an authorized window.

Require a representative observation interval with no new unexpected restarts,
advancing renewals, Ready operator Pods and evidence of scheduled backup, WAL
archival and certificate/webhook activity. Preserve sampling gaps and unobserved
flows as open evidence gaps. An idle quiet interval alone does not establish
recovery under load or make lower requests safe. While a scheduled watch is
active, inspect already scheduled activity only; do not restart operators,
delete Leases, change replicas/timers/networking, trigger backups/renewals or run
restore tests. Keep resource reductions blocked until the baseline failures and
representative coverage have been resolved in Linear. Repeated unexplained
failures warrant a GKE support case with the correlated, secret-free evidence.

### Reviewed profile, authorized rollout and rollback

A profile has `version: 1`, a descriptive `name`, and exactly four `resources`
entries: `certManagerController`, `certManagerCainjector`, `certManagerWebhook`
and `barmanCloud`. Each entry supplies positive `cpu`, `memory` and
`ephemeral-storage` requests; optional limits use the same resource names and
cannot be below requests. A supplied ephemeral-storage limit must equal its
request. Preserve the baseline file and create a separate
reviewed profile with the evidence and headroom rationale recorded in Linear.
Keep that selected profile available for every subsequent infrastructure upgrade;
omitting the override selects the checked-in production profile. Use upgrade
tooling from a revision containing this profile and the matching defaults; older
revisions can restore their older allocations. Parsing validates structure and
quantities; only live admission establishes the cluster's resulting resources.

Do not run the following rollout commands during an active scheduled watch.
First obtain rollout authorization and notify the watch's chat of the expected
change and window. Preserve the previous selected profile and before report.
`deploy-operators` reconciles cert-manager and Barman without applying backend
Secrets, PostgreSQL or CloudNativePG. `deploy-infra` shares the same profile
handling and also reconciles the full infrastructure.

```bash
# Authorized window only; use the actual reviewed profile path.
make deploy-operators OPERATOR_RESOURCE_PROFILE=/tmp/operator-resources-reviewed.json
make operator-resource-report > /tmp/operator-resources-after.json
make backup-check
make restore-check
```

Require successful operator rollouts, all four components ready, expected
admitted requests/limits and no new OOMs, unexpected restarts, sustained
throttling or admission failures relative to the saved baseline. Verify a
completed backup, continuing WAL archival and the isolated recovery proof;
`restore-check` must also finish its cleanup. Check cert-manager Certificate
Ready conditions, renewal timestamps, webhook endpoints and successful
certificate admission/renewal in the approved test window. A ready Deployment
alone does not establish those flows. Keep mainnet trading disabled and preserve
the separate contract activation gate.

If any check fails, reapply the previous known-good profile with the same pinned
operator versions and verify replacement Pods and the affected flows. To restore
the checked-in reservation baseline:

```bash
# Authorized rollback window only.
make deploy-operators OPERATOR_RESOURCE_PROFILE=deploy/gke/operator-resources/baseline.json
make operator-resource-report > /tmp/operator-resources-rollback.json
```

An application `make rollback VERSION=...` does not restore operator Helm values
or Deployment resource profiles. Do not undo a sizing change by downgrading
operator/CRD versions or deleting certificates, backups or database resources.

Compare effective admitted CPU, memory and ephemeral requests before and after,
including replacement/terminating Pods during rollout. After billing data for
both windows has arrived, compare equivalent durations for the same project,
cluster, region and applicable CPU/memory/storage SKUs, separating rollout overlap,
credits, discounts and unrelated workload changes. [GKE cost allocation](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/cost-allocations)
can attribute costs through an already configured detailed billing export;
enabling it or a new export is a separate infrastructure change.
[Billing exports have no delivery-latency guarantee](https://docs.cloud.google.com/billing/docs/how-to/export-data-bigquery-tables).
Record incomplete billing windows as pending; admitted reservations and list-rate
estimates do not prove realized savings.

## Backend secrets

IPFS media uses only the free public gateway without credentials. Remove retired
`PINATA_GATEWAY_TOKEN` from operator env files; the Secret loader rejects it and
removes stale copies from backend Secrets before rolling workloads. See
[media delivery](media-delivery.md).

Create `deploy/gke/.env.local` from `backend.env.example`, restrict it to mode 0600 and fill the managed mainnet provider endpoints/keys and four distinct database passwords (including the private fee authorizer). This ignored file is parsed as literal data: no shell sourcing, expansion, command substitution or interpolation. Duplicate keys and malformed lines fail. No secret values are printed.

```bash
make secrets ENV_FILE=deploy/gke/.env.local
```

API, authorizer, indexer and migrator credentials are different. Migrator Secrets contain only the database connection; Ogmios, Kupo and Koios provider settings go to the API, authorizer and indexers. Emergency `BLOCKFROST_PROJECT_ID` and `BLOCKFROST_FALLBACK_UNTIL` settings go to those same workloads and never to the migrator. Passwords are percent-encoded in database URLs. Changes roll affected workloads through opaque revision annotations. The API and indexers connect to the internal pooler; migrations use the direct primary connection. PostgreSQL TLS verifies both the CA and expected hostname. Workload Identity provides GCS access; there are no service-account JSON credentials.
Indexer datum lookup uses retained Ogmios evidence in PostgreSQL, then Kupo, then Koios. Blockfrost is an emergency fallback, disabled even when its project ID is configured. To open it, set `BLOCKFROST_FALLBACK_UNTIL` to a future RFC3339 timestamp no more than one hour ahead and rerun `make secrets`; remove the window and rerun `make secrets` when the incident ends. The backend enforces a shared PostgreSQL budget of 10 Blockfrost attempts per minute and 1,000 per UTC day across workloads. Every attempt consumes budget; HTTP 429 is surfaced without an automatic retry. Monitor provider errors and budget use during the window, and verify the rollout of each affected workload. The key and window cannot override the shared budget; database reservation failure blocks the fallback. Run the schema migration job before rolling out these backend images: transactional migrations `012_datum_repair` and `013_blockfrost_budget` precede the four new concurrent datum-repair indexes. Keep fallback disabled for the initial rollout.

When the window is cleared, `make secrets` explicitly removes its old Kubernetes Secret data field before rolling the affected workloads. It also removes any old Blockfrost key/window fields from the migrator Secret. Secret apply alone does not guarantee removal of fields previously written through `stringData`.

Hash-only market outputs detach into durable repairs when their datum is missing, the provider is unavailable, or another lookup is in flight. The original window item completes once while the detached repair retains the lookup cause and the existing missing/outage cooldown. Produced outputs do not block otherwise verified spend reconciliation; unavailable spent-input datums still gate settlement. For ordinary unrecorded failures, if a witness commits before a new detached repair becomes visible, the next ordinary outage retry reuses its retained preimage after the five-minute retry delay. Recorded accepted-unavailable entries instead use explicit admission gating and zero-delay enqueue: no timer probe runs while bytes are absent, and a reveal before enqueue also permits immediate admission. Only authenticated preimages permit later listing or sale projections.

### Accepted-unavailable datums

This is an explicit reviewed data disposition, not an automatic result of a 404
or provider outage. Transactional migrations `022_accepted_unavailable_datums`
and `023_console_dormant_datums` must precede the matching indexer/admin rollout.
The schema migration alone accepts no entries. Source deployment and applying
the disposition to production require their usual separate authorization and
schema/recovery gates. Existing retry behavior remains until both are applied.

The immutable input `backend/registry/accepted-unavailable-mainnet-20261020.json`
contains the reviewed original 3,266 outref/hash/address entries (3,240 distinct
hashes), cross-checked against the complete evidence ledger attached to NFT-133.
Its SHA-256 is
`3110b229cfdb41a736c6cff6dbb20ea0517ca2d01ae9568f74462377ce64a34c`.
It is public chain data, not a secret or a list of proven valid listings. New
unrecorded failures, including a new output with the same hash, keep retrying.

Use an already configured, authorized mainnet backend environment with database
access. The command makes no provider/archive requests and creates no resources:

```bash
backend datum-accept-unavailable backend/registry/accepted-unavailable-mainnet-20261020.json
# Only at the separately authorized disposition-application stage:
backend datum-accept-unavailable backend/registry/accepted-unavailable-mainnet-20261020.json --apply
```

The default dry run checks every retained output/hash/address and matching
failure receipt, authenticates any already-present bytes and refuses conflicting
records; it writes no disposition or queue changes. Application is all-or-nothing
and idempotent and never clears receipts, marks repairs recovered or fabricates
market projections. Drain/pause ordinary market workers using the approved
maintenance procedure before application for a strict cutover without in-flight
lookups. A detected active claim causes refusal; the check does not cancel an
already-running provider request or fence a concurrently created invisible job.
Do not change lease/run_at/priority fields to force the command through.

After authorized rollout/application, inspect the exact cohort summary and
console `acceptedUnavailable`/`dormantJobs` evidence, verify no routine accepted
repair claims/provider calls, and verify new failures still progress normally.
The console retains the unavailable gap separately from operational failures;
zero runnable work does not establish full data completeness. Verified natural
inline/witness bytes wake matching work through the existing fenced transaction;
direct matched CBOR is hash-authenticated before reuse. No periodic archive
lookups, paid plans, manual fake bytes or generic failure clearing are needed.

Existing `provider usage` log summaries report workload, provider, operation, fallback reason, HTTP result category, attempted requests and total duration each minute; they contain no raw hashes, payloads, URLs or credentials. For a Kupo access probe, match the application's `Accept: application/json` and `User-Agent: Go-http-client/1.1`: an edge response `403` with Cloudflare code `1010` can reflect the probe user agent rather than invalid credentials. Check both a bounded known-outref query and a datum lookup; a Kupo `200 null` datum response means the preimage is unavailable.

Media identity can access its private media bucket; backup identity can archive into its private backup bucket; restore identity has read-only access to backup objects. Uniform bucket access and public-access prevention are enabled. Namespace NetworkPolicies allow explicit DNS, identity metadata, database/operator and Gateway paths. HTTPS egress permits public IPv4 destinations with private/link-local ranges excluded; it is not a provider-hostname allowlist. Go containers run without privilege, with a read-only root filesystem and no mounted Kubernetes API token.

Database role Secrets carry `cnpg.io/reload: "true"` so CloudNativePG reconciles password updates immediately. After rotation, verify the affected deployment finishes its rollout; readiness from older pods alone does not establish that the new credential works. See [CloudNativePG password management](https://cloudnative-pg.io/docs/1.30/declarative_role_management/#password-management).

## Images and immutable rollout

```bash
make image-build VERSION=v0.1.0 PLATFORM=linux/arm64
make image-push VERSION=v0.1.0 PLATFORMS=linux/amd64,linux/arm64
# release is the same publish-and-record operation:
make release VERSION=v0.1.0
make deploy VERSION=v0.1.0 ENV_FILE=deploy/gke/.env.local
make deploy-indexers VERSION=v0.1.0
make deploy-api VERSION=v0.1.0
make status
```

Choose a new version for every publish; tags cannot be overwritten. Each Make build/push target builds all three service targets in `backend/Dockerfile`, sharing the Go compiler and runtime layers. Local builds load the selected architecture; published images contain both amd64 and arm64. Publishing resolves each service version to its own immutable digest and writes a secret-free `deploy/releases/v0.1.0.json` containing all three images, deployment configuration, embedded SQL checksums and the optional public contract release. Migration Jobs use the public API image with the `migrate` command. Preserve the record securely for rollout/rollback; release records are ignored by Git. Deployments use digests, never mutable tags. Older `/backend` release records remain supported for compatible rollback. Hostnames, bucket names and registry are configurable Make arguments and must agree with the version's record. `DB_SIZE` configures provisioned storage separately; resizing an existing volume follows PostgreSQL/operator constraints.

### Strict scheduled registry retention

During Cloud Run/Cloud SQL transition, preserve the exact registry cleaner's
suspended guard. The GKE-only inventory and Lease described below do not cover
Run revisions, executions, worker pools or frozen migration/rollback images.
Do not use the activation command during overlap. First prepare the
[registry preservation review](registry-preservation.md) and obtain the separately
reviewed complete inventory/coordination handoff or ongoing-disabled disposition.
These historical GKE installation instructions do not grant reactivation authority.


The dedicated `registry-retention` worker keeps **three tagged release roots per
package** in the `ben-gcloud/us-central1/nft-market` repository after each
successful cleanup run. New pushes can temporarily accumulate additional
releases until the next scheduled 04:30 UTC run. Multiple tag aliases pointing
to one root digest count as one release. It covers
`admin-console`, `public-api`, `cardano-chain-indexer`,
`cardano-market-indexer`, and its own `registry-retention` package. It protects
images referenced by Pods and workload templates in `public`, `cardano`,
`console`, `postgres` and `registry-cleanup`, including migration/replay Jobs,
and preserves the child manifests/layers belonging to retained OCI indexes.
The newest roots fill the remaining slots. If more than three tagged roots are
protected for any package, cleanup fails without deleting anything; operators
must resolve those live references before retrying. Old tagged releases outside
this set are deleted, so local release records do not guarantee that their old
rollback images remain available.

Before initial installation, stop new publishers and rollouts and wait for
**all existing publishers and rollouts to finish**. Include operations started
before the Lease existed and commands from older checkouts or copied scripts.
An operation already running without the Lease does not acquire it retroactively.
Use an updated checkout containing the registry Lease integration for subsequent
publishing and deployment commands.

This is an explicit worker install, separate from application releases. Build
only its image using the pinned official multi-platform Python base; the runtime
uses Python's standard library and runs as UID 65532:

```bash
# Initial install: choose a fresh tag and resolve its pushed index digest.
docker buildx build --platform linux/amd64,linux/arm64 \
  --file deploy/gke/registry-retention.Dockerfile \
  --tag us-central1-docker.pkg.dev/ben-gcloud/nft-market/registry-retention:REVIEWED_VERSION \
  --push .
# Set this to that exact registry-retention@sha256:... image, never a tag.
export REGISTRY_CLEANUP_IMAGE=RECORDED_IMMUTABLE_WORKER_IMAGE
make registry-cleanup-render > /tmp/registry-retention-resources.json
make registry-cleanup-install
```

Render is offline and does not contact Google Cloud or Kubernetes. Installation
verifies the exact cluster endpoint/CA and Workload Identity pool, refuses
foreign resource-name collisions, and reconciles the owned identities/RBAC.
It creates `aggro-registry-cleanup@ben-gcloud.iam.gserviceaccount.com`, the custom
`aggroRegistryRetention` role, a binding **on this Artifact Registry repository
only**, and the `registry-cleanup/registry-cleanup` Kubernetes service account
with a Workload Identity binding. The role can inspect repository images,
packages, versions and tags, delete old versions/tags, and update repository
immutability for the bounded deletion window. Repository download permission
allows the OCI manifest reads that prove multi-platform child ownership. It has no upload, build, Compute,
Secret or other repository access. No service-account key is created.

The worker can only read/list workload metadata in those five namespaces and
get/update/patch the precreated `registry-cleanup/registry-retention` Lease.
It cannot create/delete Leases or access Secrets, logs, exec, or workload writes.
The namespace enforces restricted Pod Security. The Pod drops all capabilities,
uses a read-only root filesystem and finite `250m` CPU, `512Mi` memory and `1Gi`
ephemeral-storage requests/limits. Its NetworkPolicy denies ingress and permits
DNS, GKE metadata identity and HTTPS, including the private Kubernetes API path;
HTTPS egress is not a hostname allowlist. The projected Kubernetes token is
required for inventory and Lease access. No paid monitoring or new Google API is
enabled by this installer.

Installation and reinstallation leave the CronJob **suspended with dry-run
arguments**. Create a one-off dry-run Job from that template, wait for its
successful completion and review the JSON plan in its logs. Use the explicit
cluster context and namespace for every command:

```bash
kubectl --context gke_ben-gcloud_us-central1_aggro -n registry-cleanup \
  create job registry-retention-dryrun-REVIEWED_ID --from=cronjob/registry-retention
kubectl --context gke_ben-gcloud_us-central1_aggro -n registry-cleanup \
  wait --for=condition=complete job/registry-retention-dryrun-REVIEWED_ID --timeout=3700s
kubectl --context gke_ben-gcloud_us-central1_aggro -n registry-cleanup \
  logs job/registry-retention-dryrun-REVIEWED_ID
```

Repeat the publisher/rollout drain before the first apply Job and again before
schedule activation, including any pre-install-started operations and tools
from older checkouts. Confirm the installed schedule remains suspended while
reviewing the real dry-run result. Then create a separate one-off Job from the same
pinned template, adding both `--apply` and `--allow-immutability-change` to its
container arguments. Review that manifest before creating it. Verify successful
completion, retained/deleted roots, deployed image availability and restored
`dockerConfig.immutableTags=true`. Then enable the schedule with the same
verified worker digest:

```bash
make registry-cleanup-activate
# Stop future scheduled runs; an already running Job keeps its recovery window.
make registry-cleanup-suspend
```

Active cleanup runs daily at **04:30 UTC**, forbids overlapping CronJob runs,
retries zero times and has a 3,600-second active deadline plus a 90-second graceful
termination window to restore immutable tags. Job history is finite with a
24-hour TTL. Activation enables deletion arguments separately from installation;
changing the worker digest requires reinstalling suspended and verifying again.
For a worker upgrade, suspend the schedule and confirm all existing cleanup Jobs
have finished before publishing the replacement worker image. The initial raw
Docker build command above does not take the cooperating operator Lease.

Publishing, rollout, console migration and replay mutation commands cooperate
with the same renewing Lease around the complete operation. They fail closed
if the Lease is held, renewal is lost, or the installed cleaner's Lease is
missing. Before installation, they continue only after confirming both the
Lease and cleaner CronJob are absent. Offline render, local image builds,
read-only reports and initial cluster bootstrap do not take the Lease.

The Lease coordinates these repository tools; out-of-band `docker push`,
`kubectl` mutations and other clients do not honor it. Use the cooperating tools
from an updated checkout that includes the registry Lease integration. Older
checkouts and copied operator scripts remain uncooperative even after the
cleaner is installed. Stop concurrent external publishers/rollouts during
cleanup. Cleanup
rechecks registry/workload state before deletion and aborts on drift, but that
cannot make an uncooperative mutation atomic with a deletion. Immutable tags are
temporarily disabled only when explicit apply permission is present, and are
restored in a `finally` recovery path. Hard process/node termination can still
interrupt that path: suspend the CronJob, inspect any running Job and Lease
holder, and restore immutable tags explicitly before resuming publication.
Never steal/delete a live Lease or disable drift checks to force cleanup.

### Build health, cache verification and recovery

The dependency-download and compile steps mount the same Go module cache;
compilation also retains its Go build cache. These caches belong to the selected
BuildKit builder. Keep that builder and Docker Desktop running through compile,
export and publication. Restarting Desktop, changing its resource settings or
pruning the builder during a release can interrupt the build and discard useful
cache. A new builder or garbage-collected cache still requires cold downloads.
See [Docker cache mounts](https://docs.docker.com/build/cache/optimize/#use-cache-mounts).

Image commands check the Docker daemon and selected builder with separate
30-second deadlines before consulting or mutating registry state. Registry
lookups and Docker credential-helper configuration have 60-second deadlines;
only an explicit `NOT_FOUND` or the exact gcloud `images.describe` missing-image diagnostic allows publication. Permission, transport and ambiguous errors block publication. Each service build has a finite
deadline, defaulting to 1,800 seconds. Set an explicit positive
integer from 1 to 86,400 when a slower machine needs a different budget:

```bash
make release VERSION=v0.1.0 BUILD_TIMEOUT_SECONDS=2400
```

Plain BuildKit output is retained under an attempt-specific
`deploy/build-logs/` directory, including failed or timed-out attempts. The command
prints the log path and periodic elapsed-time updates. Use the step timings to
separate dependency download, compilation, image export and registry push; total
wall time alone does not identify the slow phase. Build logs are local ignored
operational artifacts, separate from immutable release records.

If a build times out or loses its connection, no release record is written.
Terminating the local CLI does not prove that remote BuildKit work has stopped.
Inspect the builder and the registry's three version tags before retrying. A
failed attempt may have pushed some images: do not overwrite tags, invent a
release record or deploy an incomplete set. Preserve the logs and use a fresh
version for the next complete publication. Do not automatically restart Docker,
prune shared caches or change resource limits as a recovery step.

For a deliberate cache regression check, run the opt-in verification script on
an available Docker host:

```bash
python3 deploy/gke/tools/verify_docker_cache.py --output-dir /tmp/backend-cache-check
```

It uses an isolated temporary builder and backend source snapshot, checks cold,
warm and source-changed builds for both supported architectures, and inspects
runtime image contents. It does not publish release tags or deploy workloads.
The verification builder is removed afterwards; existing builders and workloads
are preserved. Run this check after changing the Dockerfile or cache policy;
ordinary unit tests do not establish actual BuildKit cache behavior.

`make deploy` applies Secrets/config, waits for scoped PostgreSQL roles, runs a unique migration Job and awaits success. It then performs the first backup and isolated restore if no proof exists, checks schema/image compatibility and only then starts API/indexers. Indexer rollout requires the restore proof to belong to the current primary database UID and exact transactional migration schema. A migration or restore failure blocks backfill.

API rollout and rollback also wait up to ten minutes for the Gateway, HTTPRoute and health policy to reconcile, then verify `/health/ready` and `/config` through the public HTTPS hostname. Certificate validation, mainnet identity, configured origins and the exact contract release must match. Ready Pods alone do not establish public availability; Gateway fallback errors remain a failed deployment until routing converges.

All three published images use one private source snapshot. The release record includes its `backendSourceSHA256`; any backend or Dockerfile change during publication prevents recording a deployable release. Local env files and key files are excluded from the snapshot.

The fresh baseline is `backend/migrations/001_init.sql`. Once data collection begins, use additive migration files. Transactional migration IDs and checksums are immutable; session advisory locking serializes runners. Concurrent index files run separately after those transactions; each runner executes them again with `IF NOT EXISTS` and repairs invalid indexes. They have no separate per-file checksum/completion ledger. Never rewrite an already applied baseline or reset a production schema. The audit follow-up adds `002_queue_recovery.sql`, `003_search.sql`, `004_market_volume.sql` and concurrent access-path indexes; run the migration Job before rolling these images. Queue recovery metadata is internal and additive. Existing version records remain immutable: after the schema changes, prove any older-image compatibility in a new record before rollback.

Migration 004 briefly blocks sales writes while seeding exact per-policy volume
totals and installing transactionally maintained insert/update/delete triggers.
It waits at most 30 seconds for its table lock; retry the migration Job if that
lock cannot be acquired. Book/catalog refreshes subsequently read one indexed
total instead of summing all historical sales per item. Duplicate deliveries,
corrected prices/policies, deletes and transaction rollbacks update that total
atomically. Old application images still write through the same trigger; this
does not replace the required explicit rollback compatibility record.

## Backups, restore and rollback

PostgreSQL starts with one instance and continuous WAL archiving, a five-minute archive timeout, daily backups and seven-day recovery retention. Monitor archival status as well as the scheduled backup object. Barman expires complete backup/WAL chains according to this recovery window; do not independently age-delete individual objects. Bucket soft-delete retention is separate and can keep deleted objects billable until that period expires.

Full database backups use LZ4 compression; WAL archives retain gzip compression.
This reduces compression CPU work for future full backups without increasing
CPU or memory reservations. Measure backup duration and archive size against
comparable database sizes; faster compression can produce larger objects and
does not guarantee a particular speedup. The pinned Barman Cloud 0.15.1 sidecar
[includes LZ4 support](https://github.com/cloudnative-pg/plugin-barman-cloud/blob/v0.15.1/containers/sidecar-requirements.in).

Changing only `ObjectStore.spec.configuration.data.compression` affects the next
backup, not a backup already running. The plugin reads the ObjectStore when
starting a backup and caches it for ten seconds; wait at least 15 seconds after
an authorized configuration update before starting the next backup. This field
does not change the generated Pod specification, so a PostgreSQL restart is not
expected. Verify the primary Pod UID and restart count remain unchanged, WAL
archiving continues, and the next backup command uses `--lz4`. Keep sidecar and
PostgreSQL CPU/memory settings unchanged for this compression adjustment. See
the pinned [backup handler](https://github.com/cloudnative-pg/plugin-barman-cloud/blob/v0.15.1/internal/cnpgi/instance/backup.go)
and [cache implementation](https://github.com/cloudnative-pg/plugin-barman-cloud/blob/v0.15.1/internal/cnpgi/instance/internal/client/client.go).

Existing gzip backups remain usable alongside new LZ4 backups. Barman loads
`backup.info` for backup metadata and automatically detects each archive's
compression from its filename (`.tar.gz` or `.tar.lz4`), independently of the
current ObjectStore compression setting. Before accepting a compression change,
verify isolated recovery of an identified old gzip backup and a completed new
LZ4 backup, including required WAL replay, schema/data checks and recovery
cleanup. Record the exact backup IDs and restore provenance in Linear. See the
pinned [Barman catalog and extraction implementation](https://github.com/EnterpriseDB/barman/blob/release/3.20.1/src/barman/cloud.py).

```bash
make backup-check
make restore-check
make rollback VERSION=v0.0.9
```

`backup-check` waits for an actual completed Barman backup. `restore-check` creates an isolated recovery cluster using the read-only backup identity, waits for readiness and queries PostgreSQL version, migration records and catalog/book counts. It compares the restored and primary transactional migration IDs/checksums and stores a schema fingerprint linked to the source UID. A legacy or pre-migration proof cannot satisfy the current backfill/rollback gate; run a fresh restore check after every additive schema change. Ensure the regional SSD quota covers the primary, recovery volume and Autopilot node boot disks. The recovered cluster is temporary: on success or failure the operator removes only its marked recovery cluster, waits for its Pods/PVCs/PVs to disappear, and revokes its recovery-specific Workload Identity binding. The durable backup and recorded proof remain; keeping a recovery database running is unnecessary for the gate. A cleanup failure is an operator error, not a successful check. After a hard interruption, inspect the printed recovery name and remove only that cluster, its owned recovery volumes and its exact identity binding; verify the underlying disks are gone. Never delete the primary or backup objects to perform or clean up a restore check.

Rollback deploys a previously recorded digest only when the installed schema checksums exactly match the release's migrations. It does not reverse SQL or delete indexed data. After additive schema changes, older images require an explicitly established compatibility release; an unknown migration set fails closed.

Matching SQL checksums establishes the schema boundary, not support for every
ledger representation the current provider returns. Before reverting indexers,
verify the target against representative blocks from that provider. An indexer
that rejects Ogmios 7's omitted empty `outputs` cannot resume those transactions,
even with identical SQL. The captured regression fixture is exercised by
`go test ./internal/indexer -run TestHistoryRealMainnetOmittedOutputs` from
`backend`. Include the current test and its
`backend/testdata/parity/mainnet-mary-empty-outputs.json` fixture in an isolated
checkout of the target source before running it. A missing test or Go's
`[no tests to run]` result does not establish compatibility. The target must also pass
`TestHistoryCapturedDetailedCIP25` and `TestHistoryMetadataByteAssetIdentity` with
their current decoder tests and captured `mainnet-detailed-cip25.json` fixture;
a matching schema cannot compensate for silently omitted metadata. An incomplete
SQL006 repair is not a valid recovery/cutover proof.

For a confirmed deep rollback, use [isolated replay recovery](indexer-recovery.md).
Its separate start/verify/cutover commands enter maintenance, preserve the original
database and require fresh restore proof before resuming. They are not routine
health checks or replacements for normal image rollback.

## Contract release and early backfill

Leave `CONTRACT_RELEASE` unset while collecting external venue and catalog data. The managed MiniKupo port is used for live queries; Go derives historical state from Ogmios with `HISTORY_SOURCE=ogmios`. Its separate history cursor must authenticate from the native-asset boundary and cover each market/catalog range before that range can advance. Full-history `kupo` mode retains strict Kupo checkpoint requirements. See [historical indexing](ogmios-history.md). Missing or wrong-network proof blocks workers. `/config` continues to report trading unavailable until a reviewed Aggro release is installed and initialized.

Mainnet native-asset discovery authenticates the last Allegra point (height
5,406,746 / slot 23,068,793) before starting Mary, the first era with native
tokens. An existing pre-Mary cursor may advance across this empty prefix in
the same fenced transaction as normal discovery. Later saved points resume
normally; preview/preprod retain origin discovery. This is a public historical
chain checkpoint, independent of the marketplace contract seed. Mint/burn and
CIP-68 refreshes, worker counts, 48-unit pull budget, stability lag and immediate
continuation remain unchanged. A failed intersection or unexpected rollback
commits nothing; this optimization is never used to rewind or repair a fork.

The optional test `TestReadOnlyMainnetNativeAssetStart` requires
`NFT_MARKET_MAINNET_PROVIDER_QA=true` plus private backend `OGMIOS_URL` and
`OGMIOS_API_KEY`. It checks genesis identity, the intersection and the first Mary
successor without changing a database or submitting a transaction. Parse local
env files as literal data when supplying these values; never shell-source them.

After the operator freezes the real seed and Aiken release, publish a new image/record with:

```bash
make release VERSION=v0.2.0 CONTRACT_RELEASE=packages/contracts/releases/mainnet.json
make deploy VERSION=v0.2.0 CONTRACT_RELEASE=packages/contracts/releases/mainnet.json
```

Go and the browser verify the same immutable bytes, hashes and addresses. Initialize and review the registry through `/operator/registry`; the wallet controls all signatures. A configured file alone does not enable trading: the current root must be authenticated and initialized.

## API admission and cache budgets

Anonymous GET/HEAD admission is process-local, bounded to 6000 reads per minute
per replica and at most 8192 identities/routes in memory; catalog routes allow
shared SSR egress addresses within that budget. Writes have a separate 120-request
per-minute replica reserve and retain stricter per-route, per-client durable
PostgreSQL limits across replicas. Rejected requests do not touch the limiter
table. Accepted writes perform a bounded indexed expiry sweep at most once per
minute, retaining about an hour of limiter state. Provider routes keep their lower
route budgets. These are overload controls, not a load-tested availability SLO;
monitor rate rejections and upstream quotas when sizing the API.

SQL006 (`006_history_metadata.sql`) requires a stopped legacy chain indexer before
its metadata repair target is captured. The deployment migrator scales that
Deployment to zero and waits for all of its pods to exit when SQL006 is absent.
Keep it stopped after migration until the new schema-bound restore succeeds and
the fixed immutable image is selected. Do not manually restart a SQL005 writer or
reuse its rollback record. See [metadata prefix repair](ogmios-history.md#metadata-representation-and-prefix-repair)
for the separate checkpoint, completeness gate and preservation guarantees.

The holder-fee release also requires the [private fee-authorizer runbook](fee-authorizer.md): separate Workload Identity/KMS IAM, internal TLS, scoped DB role and reviewed classification/cutover. Generated holder deployments remain behind the existing trading activation gate.

### Backup and restore wait budgets

`make backup-check` and the backup stage of `make restore-check` use a two-hour
wait budget, configurable with `BACKUP_TIMEOUT_SECONDS` (positive seconds, at most
86,400). The command prints the Backup name before waiting. A timeout does not
cancel the server-side backup: inspect that same Backup's phase before starting
another. A completed backup and exact-schema isolated restore remain required;
longer waits do not relax either gate or change backup resources.

The isolated recovery readiness wait defaults to one hour. Configure it with
`make restore-check RESTORE_TIMEOUT_SECONDS=7200` or the direct operator CLI
`--restore-timeout-seconds 7200`. Positive integer values from 1 through 86,400
are accepted; invalid values fail before any backup or resource mutation. This
budget covers recovery Cluster readiness only; backup waiting retains its
separate `BACKUP_TIMEOUT_SECONDS=7200` default and cleanup retains its own bounded
wait. A readiness timeout still runs recovery cleanup and cannot publish a
verified-restore proof; schema, source UID and cleanup gates remain required.
