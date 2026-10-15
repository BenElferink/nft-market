# Go backend on GKE Autopilot

Defaults are project `ben-gcloud`, cluster `aggro`, region `us-central1` and Artifact Registry `us-central1-docker.pkg.dev/ben-gcloud/nft-market`. Publish separate `/public-api`, `/cardano-chain-indexer` and `/cardano-market-indexer` images; this is Artifact Registry, despite older GCR terminology. Infrastructure provisioning is separate from application rollout.

`public` contains the Go API exposed through an HTTPS GKE Gateway. `cardano` contains separate chain and market indexer Deployments. `postgres` contains private PostgreSQL 16, the internal transaction pooler, migration Jobs and backup/recovery resources. No database service has an external address.

## Prerequisites and order

Install Go 1.27.2, Docker Desktop/Buildx, gcloud, its `gke-gcloud-auth-plugin`, kubectl, Helm and Python 3. Authenticate gcloud to the billed project. If the SDK's system Python is incompatible, select a supported Python with `CLOUDSDK_PYTHON`; the Makefile does not silently alter your SDK. All tools must be available on `PATH`.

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

## Operator resources and measured sizing

Operator install and upgrade use `deploy/gke/operator-resources/baseline.json`
unless `OPERATOR_RESOURCE_PROFILE` selects a reviewed replacement. The baseline
explicitly preserves the observed Autopilot allocation for each of cert-manager's
controller, cainjector and webhook, and the Barman Cloud operator: requests of
`500m` CPU, `2Gi` memory and `1Gi` ephemeral storage, with an ephemeral-storage
limit of `1Gi`. CPU and memory limits remain unset, matching the admitted
baseline. This makes existing reservations reproducible; it does not establish
measured peak requirements or savings. cert-manager's three component resource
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

### Scoped control-plane telemetry plan

`make control-plane-telemetry-plan` prepares a read-only proposal for the selected
cluster. It does not update GKE, install policies, change log storage, send
notifications or run workload tests. Run it with the expected context already
selected and retain the reviewed JSON outside the repository:

```bash
make control-plane-telemetry-plan > /tmp/control-plane-telemetry-plan.json
```

The proposal adds the `API_SERVER`, `SCHEDULER` and `CONTROLLER_MANAGER` metric
and logging packages to the current component lists. Keep every currently enabled
package, the existing Managed Service for Prometheus setting, and all existing
log sinks, exclusions, destinations, retention settings and access controls.
Cluster update flags replace component lists, so copying a minimal example can
silently disable unrelated collection. Review the full union in the generated
proposal; unknown component values or missing configuration require review
rather than a guessed replacement. System metrics and system logging must already
be enabled; missing either prerequisite blocks the proposal and requires separate
authorization. Preserve an explicit before snapshot for rollback. Generated
configuration is a proposal, not evidence of successful collection or a
GKE-validated alert policy. The JSON contains complete component
lists in `before`/`after`, proposed argument arrays in `enable_argv`/`rollback_argv`
and disabled policies/queries in `observability`. Review arrays as arguments;
they are never executed by the planning command. If `change_required` is false,
skip the cluster update and verify existing collection instead. Logging metadata
covers project sinks and global buckets only. Inherited routes, regional buckets, sink filters
and exclusion contents need separate read-only review; the sanitized summary
does not prove that new logs will be retained or accessible.

The packages collect cluster-wide metrics/logs; Lease-scoped queries limit what
is inspected, not what is ingested or charged. API request metric labels do not
identify a particular operator Pod or Lease name. Attribute a specific failure
through bounded logs/audit records and the operator snapshots, with UTC windows
and Pod UIDs. [Control-plane metrics use Managed Service for Prometheus and
require system metrics](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/control-plane-metrics).
Check ingestion quota headroom and the actual GKE version before authorization.

#### Cost and retention assumptions

Use these USD list-rate scenarios for authorization, replacing assumptions with
measured usage after a permitted collection interval. They are not a quote,
billing export, observed cardinality or predicted bill. A disabled package has
no sample history from which to measure its future volume. Histogram buckets,
label combinations, API traffic and control-plane replicas can increase volume
substantially, so a small application count does not imply a small metric bill.

[Google Observability pricing](https://cloud.google.com/products/observability/pricing)
lists control-plane/Prometheus ingestion at `$0.06` per million samples for the
first 50 billion samples per billing account, with no free sample allowance.
Logs cost `$0.50/GiB` stored, after the shared `50 GiB/project/month` allowance;
that includes 30 days. Retention beyond 30 days costs `$0.01/GiB-month`.
Monitoring read APIs cost `$0.50` per million returned series beyond the shared
one-million-series billing-account allowance; console queries are exempt.

For the table, assume continuous collection every 30 seconds for 30 days:
`86,400` collection intervals. The series column means *scalar-equivalent
chargeable samples per interval*, including all label sets/replicas and each
histogram's `2 + nonzero explicit buckets`; it is not a raw metric-family count.
Multiply this column by `86,400 / 1,000,000 × $0.06`. Log volume is newly stored
control-plane data in one destination bucket, with no duplicate routing.

| Assumed sample units per interval | New logs per day | Monthly samples | Metric ingestion | Monthly logs / gross storage | Combined gross monthly cost |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 2,000 | 1 GiB | 172.8 million | $10.37 | 30 GiB / $15.00 | $25.37 |
| 10,000 | 5 GiB | 864 million | $51.84 | 150 GiB / $75.00 | $126.84 |
| 50,000 | 20 GiB | 4.32 billion | $259.20 | 600 GiB / $300.00 | $559.20 |

With the entire project logging allowance unused, the three incremental logging
charges would be `$0`, `$50` and `$275`; if other project logs already consume
it, use the gross values above. Separate billing-account sample tiers, shared
allowances, contractual discounts, credits and taxes from incremental usage.
These totals exclude query overages, external destinations and duplicate log
copies. Confirm existing routes before estimating volume; each charged bucket
copy can incur another storage/retention charge.

Keep existing retention for the initial proposal. Thirty days in the applicable
log bucket provides incident context without extended-retention cost; shortening
below 30 days does not reduce ingestion charges. If 90-day retention is later
authorized, steady-state additional retention for these same log volumes is
approximately `$0.60`, `$3.00` or `$12.00/month` (an extra two months of data),
plus the original storage charge. Do not change a shared bucket merely to retain
this cluster's evidence. [Prometheus data retention](https://docs.cloud.google.com/monitoring/quotas#data_retention)
is 24 months, with original resolution retained for one week, one-minute data
for the following five weeks and ten-minute data thereafter. Save incident
queries/results promptly when short interruptions need original resolution.

As verified on 2026-10-15, the linked pricing page says alert billing starts
**no sooner than 2027-09-01**, at `$0.35/metric reference/month` plus
`$0.50/million returned condition-query points`. Recheck before activation;
older per-condition estimates are not the current published schedule. Local,
disabled policy JSON creates no live alert evaluation. No notification channel
is created or selected by this proposal; an authorized owner must review
recipients and alert thresholds before any policy is enabled.

#### Authorized collection window and rollback

Do not apply this proposal during the scheduled watch. First obtain explicit
rollout authorization, agree the window and notify the watch's chat of the
expected control-plane change. [Changing control-plane log collection restarts
the control plane](https://docs.cloud.google.com/kubernetes-engine/docs/how-to/view-logs#control_plane_component_logs);
GKE documents continued availability for Autopilot, but this change would still
contaminate an uninterrupted observation window.

Immediately before an approved change, regenerate the plan and compare it with
the reviewed configuration. Stop on any drift in the cluster identity, component
lists, monitoring service, Managed Prometheus state, or log routing/storage.
Retain before Lease/resource snapshots and the reviewed full component lists.
The generated update command must only contain the additive component union;
it must not reset Prometheus configuration or alter sinks/exclusions. Apply
only in that window, record the resulting GKE operation start/end/status in UTC
and describe the cluster again to verify all original packages remain enabled.
Enabling collection cannot recover earlier missing metrics or logs.

Before enabling any alert, query the generated expressions over a representative
interval, check syntax, nonempty values, labels, request volume, expected
thresholds and missing-data behavior. The generated disabled policies are review
artifacts. The provisional Lease error and API flow-control rejection policies
require a positive five-minute rate throughout a further five-minute hold. They
target sustained errors: an isolated error can disappear from the rate window
before the hold completes and does not necessarily fire an alert. Use the
investigation queries and correlated logs for individual errors; review these
timing choices against measured incidents before activation.
Creating/enabling policies and selecting notification channels are
separate authorized changes; do not import the plan as an instruction to notify
anyone. A sustained healthy test interval must include scheduled activity, not
forced backups, renewals or restarts during a watch.

If a telemetry rollout causes trouble, record the operation and failures, then
restore the exact saved metric/log component lists in the authorized rollback
window, leaving every preexisting package and Prometheus setting intact. Recheck
cluster configuration and operator readiness/renewals afterward. Disable only
policies introduced by that rollout. Do not delete retained evidence, modify
shared sinks, shorten retention, relax Lease deadlines, reduce resources or
change contract/mainnet activation as a telemetry rollback. Keep the separate
mainnet-trading gate closed.

#### Collection verification and incident evidence

Treat every missing series, empty result, delayed sample, truncated response or
permission failure as a coverage gap until explained. Configuration enabled is
not proof that each expected metric has arrived. Verify each new component with
a real recent series and its source timestamp. Distinguish the first arriving
sample, normal scrape/export delay and a genuine absent-data interval. A metric
descriptor alone does not prove a populated time series. Check
`scheduler_pending_pods` for the Scheduler package. The documented
Controller Manager package exposes `node_collector_evictions_total`; an absent
event-driven eviction counter is inconclusive, so record that gap and inspect
controller-manager logs without forcing an eviction to manufacture a sample.
Do not assume arbitrary controller/workqueue metrics are included in the package.

Use the generated queries with the exact project, cluster and location labels.
For an incident, retain a baseline before the first error and recovery after the
last one; check the same UTC interval for:

- Lease GET/UPDATE/PATCH request counts and latency histograms, grouped by verb;
  separate 429 throttling, 5xx errors, authorization failures, conflicts and
  client-side deadline/disconnect messages. Check request counts beside
  percentiles: an empty/NaN percentile with no requests is not a healthy zero.
- API Priority and Fairness queue depth, rejected-request counter increases and
  queue-wait histograms, retaining `flow_schema`, `priority_level` and rejection
  reason. These are shared API signals; they do not alone identify a Lease or
  root cause. Validate metric support for the actual cluster version.
- Scheduler and controller-manager metrics/logs, operator previous/current logs,
  Pod UID/restart/termination/node state, advancing Lease renewals, resource
  pressure and GKE operations. Counter resets or replacement Pods require
  explicit comparison rather than subtracting unrelated restart counters.

Control-plane component logs use `resource.type="k8s_control_plane_component"`
and the `container.googleapis.com/apiserver`, `scheduler` and
`controller-manager` log IDs. Preserve existing routing/access settings; inspect
whether exclusions drop these logs or route them outside the query's bucket.
[Control-plane logs may expose sensitive operational information](https://docs.cloud.google.com/kubernetes-engine/docs/concepts/about-logs).
Review excerpts before adding them to Linear or a GKE support case. Retain only
needed UTC times, selected status/error/reason fields, component/Pod identities,
redacted request resources, bounded query text, operation IDs and sampling gaps.
Do not attach full raw audit payloads, credentials, tokens, environment values,
Secret data, connection strings, wallet data or unrelated request bodies.

A `receiveTimestamp - timestamp` difference measures log delivery delay, not API
processing time. Lease renewal age measures freshness, not the GET/UPDATE's
latency. Correlated slow/error samples, operator timeout/leadership records and
control-plane logs can support a hypothesis, but require consistent identity,
time and request evidence before attributing a cause. Keep sanitized incident
windows, observation gaps and later billing measurements in Linear; the runbook
and generated configuration remain the reusable technical reference.

### Reviewed profile, authorized rollout and rollback

A profile has `version: 1`, a descriptive `name`, and exactly four `resources`
entries: `certManagerController`, `certManagerCainjector`, `certManagerWebhook`
and `barmanCloud`. Each entry supplies positive `cpu`, `memory` and
`ephemeral-storage` requests; optional limits use the same resource names and
cannot be below requests. A supplied ephemeral-storage limit must equal its
request. Preserve the baseline file and create a separate
reviewed profile with the evidence and headroom rationale recorded in Linear.
Keep that selected profile available for every subsequent infrastructure upgrade;
omitting the override restores the baseline. Parsing validates structure and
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

Create `deploy/gke/.env.local` from `backend.env.example`, restrict it to mode 0600 and fill the managed mainnet provider endpoints/keys and three distinct database passwords. This ignored file is parsed as literal data: no shell sourcing, expansion, command substitution or interpolation. Duplicate keys and malformed lines fail. No secret values are printed.

```bash
make secrets ENV_FILE=deploy/gke/.env.local
```

API, indexer and migrator credentials are different. Migrator Secrets contain only the database connection; provider keys are sent only to the API/indexers. Passwords are percent-encoded in database URLs. Changes roll affected workloads through opaque revision annotations. The API and indexers connect to the internal pooler; migrations use the direct primary connection. PostgreSQL TLS verifies both the CA and expected hostname. Workload Identity provides GCS access; there are no service-account JSON credentials.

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

PostgreSQL starts with one instance and continuous WAL archiving, a five-minute archive timeout, daily backups and 14-day recovery retention. Monitor archival status as well as the scheduled backup object.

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
