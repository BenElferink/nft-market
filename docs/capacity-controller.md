# Bounded capacity controller

The separate `backend/cmd/capacity-controller` service evaluates one pinned Cloud
Run worker pool and Cloud SQL instance. It is a private request service with min
zero. The planned invocation cadence is five minutes. The offline infrastructure
plan does not supply a Scheduler job; creating and enabling one requires separate
operator authorization. It must not coexist with another SQL/worker scaling controller.

Source implementation does not authorize deploying, scheduling or arming it.
The command defaults to `CAPACITY_EXECUTION_ENABLED=false`; SQL controls also
default to `armed=false,dry_run=true`. No qualification records are installed by
migration. Missing qualification, Free eligibility, billing coefficients or
attribution evidence therefore preserves current capacity even if somebody
changes an activation flag.

## Runtime and identity

Build from `backend` with `go build ./cmd/capacity-controller`. Use the documented
[Cloud Run runtime](cloud-run-runtime.md) and private authenticated Cloud SQL
connector, `DATABASE_MAX_CONNECTIONS=2`, workload `controller`, and the reviewed
role budget. One connection holds the platform/migration advisory lock while
the other obtains fresh SQL budget/queue observations. Count one instance and
two overlapping revisions: the controller login cap is four.

Required controller-specific settings:

| Setting | Meaning |
| --- | --- |
| `CAPACITY_TARGET_JSON` | Exact `Target` in `backend/internal/capacity/types.go`: mainnet, project, us-central1, worker pool ID/UID/full ready revision, SQL ID/connection name/creation timestamp, and 40-character source commit. |
| `CAPACITY_AUDIENCE` | Exact HTTPS origin of this private service, without path/query/fragment. |
| `CAPACITY_CALLER_SERVICE_ACCOUNT` | Scheduler's dedicated invoking identity. |
| `CAPACITY_CONTROLLER_SERVICE_ACCOUNT` | Separate runtime identity, verified against the metadata server and target project. |
| `CAPACITY_EXECUTION_ENABLED` | Defaults false. Changing it is an operator activation action, separate from source delivery. |

`POST /reconcile` accepts an empty body. It validates a Google-signed ID token's
audience, issuer, verified email and exact caller before SQL or platform work.
Use `Authorization: Bearer ...`; the signature-stripping
`X-Serverless-Authorization` route is deliberately rejected. The caller cannot
supply a target, capacity, qualification or activation setting. Every response
is `no-store`. Platform IAM/internal ingress must also restrict invocation; an
identity header supplied by a client is not authentication. See Google's
[service-to-service authentication contract](https://docs.cloud.google.com/run/docs/authenticating/service-to-service).

The controller identity needs scoped Run worker get/update, SQL instance
get/update, operation get/list, built-in Monitoring read, and private connector
access. Its PostgreSQL login is `aggro_capacity_controller`. It cannot publish
control/qualification/signal evidence or recover a maintenance owner. It has no
KMS signing permission, provider enrollment, scheduler mutation, resource
creation/deletion, SQL shutdown, backup deletion, storage resize or HA/node
provisioning capability. Keep the migration login and credentials out of the
controller service.

## Decisions and evidence

| Action | Sampled conditions |
| --- | --- |
| Worker 1→2 | Runnable oldest age >120 seconds and CPU >70% for five minutes, without provider or SQL bottlenecks. |
| Worker 2→1 | Age <30 seconds and CPU <35% for thirty minutes, without saturation or provider/SQL bottlenecks. |
| SQL up one tier | CPU >70% with persistent SQL-attributed delay for ten minutes, without a provider bottleneck. |
| SQL down one tier | Seven quiet days below 20% CPU, no saturation/delay/bottleneck, evidenced lower-tier headroom, and the 03:00–03:04 Asia/Jerusalem window. |

SQL tiers are dedicated Enterprise single-zone PostgreSQL 16:
`db-custom-1-3840` → `db-custom-2-8192` → `db-custom-4-16384`.
One action is admitted at a time; attributed SQL pressure takes priority. SQL
attempts that actually ran receive a 24-hour completion/reconciliation
cooldown, including failed operations that may have interrupted connections.
Worker count never reaches zero. Out-of-profile resources are an evidence gap,
not an instruction to force them back into a profile.

Windows are persisted observations at the five-minute invocation cadence, not
claims of uninterrupted high-resolution workload measurement. Metrics must
advance; repeating one old point cannot accumulate a window. Missing, stale,
contradictory or nonadvancing evidence, a gap over ten minutes, or a profile
change resets the windows. The binary embeds timezone data so DST handling
does not depend on files in its container image.

The native reader validates the exact worker UID/revision/ETag and SQL creation
identity/settings version/private profile on every operation. It reads:

* Native worker CPU distribution mean from
  `run.googleapis.com/container/cpu/utilizations`, scoped to
  `cloud_run_worker_pool` project/location/worker_pool_name/revision_name.
* Native SQL CPU from `cloudsql.googleapis.com/database/cpu/utilization`, scoped
  to the exact `cloudsql_database` project/database_id/region. Valid finite
  readings above 100% remain high pressure; the
  [SQL metric descriptor](https://docs.cloud.google.com/monitoring/api/metrics_gcp_c#cloudsql)
  explicitly permits utilization above reserved CPU.
* The latest ready worker's persisted queue classifier through
  `capacity_queue_age`. Its runnable calculation already excludes dormant,
  delayed, leased and exhausted work. A missing ready snapshot is unknown.
* Separately reviewed SQL/provider delay, saturation and lower-tier headroom
  signals from `capacity_signal_evidence`.

CPU queries request raw FULL points for ten minutes, with at most 1,000 returned
points and twenty series. Worker DELTA/DISTRIBUTION values use their native
mean; numeric-only `ALIGN_MEAN` is not applied to distributions. The code checks
returned descriptors, labels, value types, timestamps and freshness. The
[metric catalog](https://docs.cloud.google.com/monitoring/api/metrics_gcp_p_z#gcp-run),
[resource labels](https://docs.cloud.google.com/monitoring/api/resources#tag_cloud_run_worker_pool),
and [time-series API](https://docs.cloud.google.com/monitoring/api/ref_v3/rest/v3/projects.timeSeries/list)
define these contracts. Source fixtures do not replace actual-target descriptor
and continuity qualification.

SQL operation history has no supported status filter. The native adapter scans
up to ten pages, requesting at most 1,000 operations per page, and checks every
returned target/status. A completed first page with a continuation token is not
a reason to hold. A later active row, repeated token, unknown state, API failure
or unfinished scan preserves capacity. `sql_operation_scan_truncated` is an
explicit evidence gap; qualify the actual history volume/API page behavior
before activation and review any necessary larger/incremental reader separately.
There is no assumption that old PENDING operations sort before completed ones.
See [operations.list](https://docs.cloud.google.com/sql/docs/postgres/admin-api/rest/v1beta4/operations/list).

## Forecasts and qualifications

All amounts are integer USD millionths, gross H730 prices without credits.
`CostEvidence.profile` must match the observed current profile. Every current
component and every requested-profile delta needs an explicit entry, including
known zero: SQL compute/storage, retained backup/PITR WAL, archive storage,
versions and operations, workers, API/console/authorizer, gateway, egress,
provider, controller/Scheduler, collector/registry, observability, DNS/secrets,
and stack overlap. Presence is the known-zero distinction; omitted entries are
unknown. Refresh current-profile evidence after a completed change.

Costs older than 48 hours, metrics older than ten minutes, unknown provider
eligibility or unknown message/stream coefficients preserve capacity. Selecting
Free and observing a zero billing counter do not certify those inputs. The
controller cannot switch provider plans. Forecasts emit $250/$375/$450 alert
levels; growth whose complete requested-profile forecast exceeds $450 is
refused. These forecasts are not a billing ceiling.

Each allowed requested profile requires one unexpired qualification receipt
bound to the target fingerprint and exact source revision. It records measured
SQL max_connections and reviewed connection-budget coverage; a down-profile
also needs tested lower headroom. Immediately before dispatch the controller
rechecks authenticated current SQL/role limits through `DB.VerifyCapacity` and
validates both current and qualified future capacity against the complete role
budget. It never raises role limits or infers max_connections from CPU count.

Native SQL storage protection is separate, configured through infrastructure,
with a 500 GiB nominal auto-increase limit. The controller never deletes data or
backups to meet a forecast and never changes storage settings. Critical Cloud
SQL maintenance can override that limit; retain the separately tracked storage
qualification/intervention gate and the required free headroom.

## Publishing real attribution and model evidence

The automated controller does not infer SQL-attributed delay or healthy provider
capacity from low worker CPU, absence of an error, a zero invoice, or an empty
query. Use genuine scoped diagnostic receipts: correlate SQL-attributed
request/queue delay with SQL activity/waits and platform CPU; inspect actual
shared provider admission/rate/lease metrics; record saturation and tested
lower-profile peak demand separately. SQL waits alone do not establish the
cause of a request delay. Publication is a separately authorized operator step;
this source implementation does not perform those target observations.

Prepare a bounded `Publication` JSON artifact matching
`backend/internal/capacity/publish.go`. It includes the exact target,
`expectedVersion`, reviewed receipt SHA-256, cost model, qualification receipts,
timestamped signals, and four provenance digests for SQL attribution, provider
pressure, saturation and lower headroom. A known false requires provenance just
as a known true does. Leave an unavailable signal `null`; never fill healthy
defaults to make the controller run. CPU/queue values in such a file do not
replace native reads.

With the approved private connector configuration and separate schema-owner
migration login, pool one:

```sh
capacity-controller publish-evidence --file /approved/capacity-evidence.json
```

The publisher checks the actual PostgreSQL table owner, target, bounded JSON,
receipt identities and expected-version CAS. Its transaction uses the shared
maintenance advisory boundary. An exact retry after output/connection loss
recovers the same version; a different payload cannot reuse it. New records
remain disarmed/dry-run, and updates preserve activation flags. The ordinary
controller credentials are denied. No cloud API or capacity mutation occurs in
this publication path. A replacement automated producer must publish the same
real, timestamped evidence through a separately reviewed identity/workflow;
missing evidence remains a visible hold until then.

## Durable mutation, maintenance and recovery

Migration 036 adds compact control, sampled-policy, decision, intent and receipt
tables. Decision IDs are deterministic per target/control version/five-minute
bucket. A database-wide unique active-intent index and advisory key **1095191378**
serialize admission across controller processes and revision overlap. An
unresolved intent for an old target/revision blocks a new target's dispatch.
Read queries and JSON sizes are bounded; compact decision/operation receipts
remain durable and their growth belongs in the SQL forecast.

Before any PATCH, the controller commits its exact intent. SQL intent and the
durable `platform_change_fence` commit together. The native mutation changes
only worker count plus a preserved annotation map, or SQL tier plus preserved
labels and settingsVersion. Run ETag and SQL settingsVersion are CAS inputs;
the exact target/current count/revision are rechecked immediately before the
request. See native [Run patch](https://docs.cloud.google.com/run/docs/reference/rest/v2/projects.locations.workerPools/patch)
and [SQL patch](https://docs.cloud.google.com/sql/docs/postgres/admin-api/rest/v1beta4/instances/patch).

Timeout, cancellation or SQL loss after acceptance leaves a prepared/submitted
intent. A new invocation reconciles the exact operation or the committed target
intent marker and profile; it never blindly sends the request again. Even a
disarmed controller may perform this read-only reconciliation. An unknown
dispatch remains ambiguous until native proof or an operator receipt resolves
it. Do not manufacture a receipt merely because capacity appears unchanged.
Worker operation metadata is the native `google.cloud.run.v2.WorkerPool` Any
with exact name/UID, as declared by
[UpdateWorkerPool](https://github.com/googleapis/googleapis/blob/master/google/cloud/run/v2/worker_pool.proto).
The operation name, live target identity, intent marker and desired profile
must also match before successful reconciliation.

Only one unresolved intent may exist across the authoritative database. A new
source revision or target fingerprint holds before native observation while an
old intent remains unresolved. The database enforces the same global boundary;
changing configuration cannot bypass an accepted operation. Freshness and
qualification are evaluated again after connection-budget reads and before
intent creation, including the downsize window.

`migrate` holds the shared advisory session and durable `migration` owner
through all DDL and concurrent indexes. `console-grants`, loyalty activation/
rewind and accepted-datum `--apply` use a short acquisition session and retain
only their durable owner while business/provider work uses the same pool of
one. A crash retains the exact owner; no timer permits takeover. Read-only
`replay-check` authenticates before opening its SQL snapshot and rechecks the
frozen point inside it; external mutating replay/restore work still needs its
own durable guard and writer quiescence. Ordinary queue-kick is not a repair.
See [SQL maintenance ownership](operator-maintenance.md) for command classification,
restricted038/039 capabilities, bootstrap and reviewed recovery procedures.

To disable: leave Scheduler disabled/paused and execution disabled, then use the
schema owner to CAS controls to `armed=false,dry_run=true` while holding the
shared advisory transaction lock. Increment version exactly once; migration 036
rejects an update that does not do so. Disabling stops new admission. An already
admitted request may have reached the platform and still needs reconciliation;
do not force SQL cancellation, kill backups or issue a compensating resize.

For an abandoned maintenance operation, inspect the exact durable owner/token,
prove the old process/SQL work ended, retain a reviewed receipt digest, then use
`backend maintenance-recover KIND OWNER TOKEN RECEIPT_SHA256` (the fixed
`Guard.Recover` capability). It cannot clear an outstanding controller intent. For an
unresolved platform intent, verify the exact target, operation termination and
current qualified profile, then use the schema-owner-only
`capacity_resolve_intent(intent_id,target_hash,expected_operation,receipt_sha256)`.
This atomically records the operator resolution, cancels the matching intent,
clears its exact SQL fence and resets windows/cooldown. Wrong target/operation
or missing receipt fails; runtime roles cannot invoke it. Preserve the receipt
outside the database as operator evidence. No automatic schedule or recovery
receipt is created here.

## Read-only diagnostics and local checks

`public.capacity_diagnostics` exposes only fixed action/reason/status, configured
current/desired profiles, evidence ages/gaps, forecasts/alerts, activation state
and fixed caps. Unknown capacity/ages/forecast remain NULL. Console migration
037 wraps it in `console_observe.runtime_capacity`, retaining the console web
role's restricted schema access. Neither view exposes intent IDs, operation
names, owners, fencing tokens, credentials or raw model/diagnostic payloads.

The focused race fixtures cover sampled hysteresis, strict thresholds, DST,
cost/qualification refusal, CAS conflicts, duplicate invocations, interruption
after dispatch, disabled reconciliation, native narrow PATCH bodies, paginated
operation evidence, actual PostgreSQL advisory/row fences, owner-only evidence
publication and receipt recovery, and unauthorized caller/target rejection.
Use the repository's guarded disposable `aggro_go_ci` PostgreSQL URL:

```sh
go test -race -p 1 ./internal/capacity ./internal/maintenance ./cmd/capacity-controller
go vet ./internal/capacity ./internal/maintenance ./cmd/capacity-controller
go build ./cmd/capacity-controller
```

The native clients in these tests point only to local fake HTTP servers. Local
source checks do not establish target IAM, native metric arrival, actual tier
headroom, live provider continuity, forecast accuracy or an enabled controller.
