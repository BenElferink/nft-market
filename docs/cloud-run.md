# Cloud Run target definitions and offline preflight

`deploy/cloudrun` prepares secret-free, reviewable GCP API request plans. It does
not enable APIs, read credentials or live infrastructure, invoke a scheduler,
create a resource, deploy, resize, restore, sign or activate trading. The CLI has
no apply command. Existing [GKE operations](gke.md) remain available until a
separately approved migration and retirement.

Use the mapped [infrastructure issue](https://linear.app/yulegent/issue/NFT-191)
and [canonical implementation contract](https://linear.app/yulegent/document/blink-adoption-and-autoscaling-implementation-plan-and-agent-handoff-df53d179e99a)
for authority and target qualification. Source validation is separate from cloud
creation, deployment verification, recovery acceptance and activation.

Cloud Run Service creation selects the exact resource ID through the `serviceId`
query parameter and omits the top-level `name` field, which the native
`CreateServiceRequest` requires to be empty. Preserve the returned operation and
service UID/URI for reconciliation and subsequent requests; an uncertain create
outcome requires checking that operation and exact service before any retry.

## Inputs and naming

Copy `deploy/cloudrun/target.example.json` outside the repository and complete
its null fields. Nulls deliberately prevent rendering a fictional usable target.
Do not replace them with guessed production identities, image hashes, connection
capacity, costs or measurements. The fixed project is `ben-gcloud`, region
`us-central1`; the existing VPC reference is `aggro`. Resource IDs derived from
the explicitly proposed `resourcePrefix` remain proposed until exact target
approval and readback. The renderer creates a proposed parallel HTTPS frontend;
it never adopts or edits the GKE-controlled `aggro-api` address/gateway.

All deployed images require an immutable `@sha256:` URI in the existing
`us-central1-docker.pkg.dev/ben-gcloud/nft-market` repository, the same source
revision and an HTTPS review evidence reference. Provide API, console, worker,
private authorizer and controller images. The source references are evidence
inputs, not permission to publish or deploy them.

Network inputs name the proposed Direct VPC subnet and private-service-access
range, their explicit CIDRs, and the complete reviewed existing CIDR inventory.
The validator rejects overlaps, public ranges and insufficient address reserves.
The existing VPC's ownership and all consumers still require later confirmation.
The evidence bucket is a new explicit proposed input, never an alias for the
source backup, media or build buckets. See the timestamped
[resource ledger](https://linear.app/yulegent/document/nft-181-resource-ledger-and-bounded-chain-data-measurements-2026-10-23-823ac4ee90e4)
for existing names and ownership; definitions are not a fresh cloud inventory.

The proposed `authorizerUri` and `controllerUri` must be exact HTTPS `run.app`
origins for their selected service IDs. Confirm the actual returned URIs before
relying on audiences or DNS. Never replace HTTPS URLs with literal VIP addresses
or change TLS hostname verification to make a private call succeed.

## Runtime and database budgets

| Workload | CPU / memory | Instance bounds | Concurrency | SQL pool |
| --- | --- | --- | --- | --- |
| API | 1 / 512 MiB | min 0, max 8 | 20 | 2 |
| Console | 1 / 512 MiB | min 0, max 2 | 20 | 2 |
| Authorizer, gated | 1 / 1 GiB | min 0, max 2 | 4 | 2 |
| Combined worker | 1 / 2 GiB | initial manual 1; policy 1–2 | not HTTP | 4 |
| Controller, gated | 1 / 512 MiB | min 0, max 1 | 1 | 2 |

The collector runs inside the combined worker with a separate one-connection
pool and `aggro_console_collector` login. It creates no separate always-on
allocation. Its credential is `CONSOLE_COLLECTOR_DATABASE_URL`, accessible only
to the worker identity. The web console has its own database and owner password
hash secret references and receives no provider or signing credentials.

The `sql.roleBudget` object is the shared `DATABASE_ROLE_BUDGET_JSON` schema:

```json
{
  "schemaVersion": 1,
  "instanceConnectionName": "project:region:approved-instance",
  "maxConnections": 200,
  "reservedConnections": 10,
  "roles": [
    {
      "role": "aggro_api",
      "connectionLimit": 32,
      "workloads": [{"name": "api", "poolSize": 2, "maxInstances": 8, "revisionOverlap": 2}]
    }
  ]
}
```

This abbreviated shape illustrates syntax only: its instance and 200/10 values
are not target evidence and it omits the seven other mandatory roles. Complete
allocations are API 32, authorizer 8, indexer 16, console web 8, collector 4,
controller 4, migrator 2 and operator 2. Count all eight roles plus a positive
internal/recovery reserve. For each role, declared pool × maximum instances ×
revision overlap must fit the enforced login cap. Their total plus reserve must
fit 70% of the reviewed conservative minimum `maxConnections`. Runtime verifies
actual `SHOW max_connections` is at least that minimum and independently checks
the 70% rule and exact bounded, non-superuser LOGIN roles. A qualified increase
may keep the conservative manifest; a lower actual capacity requires a reviewed
manifest/profile. Do not copy the source's observed 200 to an unmeasured target.

Cloud Run service maxima can temporarily be exceeded. Revision-overlap
accounting and PostgreSQL role limits remain necessary; instance settings are
not a hard connection or billing ceiling. The role SQL artifact sets bounded
logins without passwords or broad grants. A separately authorized privileged
operator provisions per-role credentials before migrations; the existing migrations
retain table/function privilege ownership. `aggro_console_diagnostics` remains
NOLOGIN. Receipt checks require LOGIN and explicit false superuser, create-DB,
create-role, replication and bypass-RLS flags for every fixed login role; missing
or duplicated role observations remain gaps. Cloud SQL built-in-auth user creation
can automatically grant `cloudsqlsuperuser`. Use restricted custom SQL roles, and
run the provisioning transaction as a separately authorized administrator after
credential setup. PostgreSQL 16 requires CREATEROLE plus an existing ADMIN option
on each preexisting workload role. New role creators receive ADMIN authority with
INHERIT and SET disabled by default; this does not authorize SET ROLE for migration
or database ownership work. The artifact adds no memberships or administrator
fallback. It refuses any existing direct superuser, create-DB, create-role,
replication or bypass-RLS attribute, applies only permitted ALTER options, and
asserts every required attribute and connection cap before commit. It revokes a
direct `cloudsqlsuperuser` membership only when that membership exists and the
administrator already has the required ADMIN authority, then refuses any remaining
unreviewed membership. Otherwise the entire transaction aborts for explicit
operator reconciliation. Local PostgreSQL checks do not qualify Cloud SQL's
actual administrator authority or grant provenance. Verify the complete recursive
membership closure for each workload role; preflight requires `membershipClosureComplete=true` and
an empty `memberOf` list. Runtime identities never execute GRANT/ALTER/REVOKE.
A direct NO* flag or NOINHERIT alone cannot prevent SET ROLE escalation.

The generated runtime uses `RUNTIME_PLATFORM=cloud-run`,
`DATABASE_CONNECTION_MODE=cloud-sql-connector`, an exact
`CLOUD_SQL_INSTANCE_CONNECTION_NAME`, the shared budget and explicit pool limits.
The credential's database hostname must be the `cloudsql` sentinel expected by
the authenticated connector mode. Do not add TLS-disabling query parameters or
fall back to the existing verified-TLS connection mode. The connector supplies
authenticated encryption; Direct VPC/private IP supplies the network route.

## Private routes, gateway and cache

Direct VPC egress is `PRIVATE_RANGES_ONLY`; the subnet enables Private Google
Access. The private DNS zone matches only the authorizer's exact hostname, with
A records `199.36.153.8`, `.9`, `.10`, `.11`. It does not override all `run.app`
or route provider traffic through NAT. The authorizer stays internal ingress
with only the API identity's invocation grant. Preserve application issuer,
audience/caller and release validation after platform TLS termination. Public
invocation with a valid token and loss of the private route must fail closed.

API and gated authorizer both explicitly set `FEE_AUTHORIZER_TRANSPORT=cloud-run`,
the same exact HTTPS URL/audience and the exact API service-account caller.
Cloud mode uses system roots, pinned private DNS/literal-IP dialing, no proxy or
redirect fallback and both application and platform ID-token headers; see
[fee-authorizer transport](fee-authorizer.md). It emits no custom CA/serving
certificate/key settings. `K_SERVICE` comes from the real platform, never from
source configuration. The authorizer candidate listens on `:8080` and uses a TCP
startup probe, which needs no caller token or proxy/Host-header exceptions. Its
`/health/live` handler remains an application check, not signing readiness. The
authorizer resource/invoker/signing grant remains outside the default resources
until the independent transport, identity/key/release and target proofs qualify.

The shared external HTTPS gateway uses separate regional serverless NEGs for
API and console. External Run ingress is restricted to internal/load-balancer
traffic; deliberate anonymous frontend invocation does not remove console owner
login, canonical hostname or browser CORS checks. Unknown frontend hosts redirect
to the canonical API origin. DNS certificate authorization outputs and gateway
ownership/cost must be reviewed before creating or moving public DNS records.
No serverless backend health check, GKE HealthCheckPolicy or connector/NAT fleet
is rendered.

The renderer reads the sole authoritative
`backend/internal/api/cache-policy.json` and binds SHA-256 of its exact raw
bytes. See [public-read cache policy](public-read-cache.md). Allowlisted JSON
market GETs have five-second shared TTLs and metadata GETs 60 seconds, with browser
`max-age=0`. Public media retains its separate established `max-age=300` contract
from [media delivery](media-delivery.md). Cloud CDN uses
`USE_ORIGIN_HEADERS`, full host/protocol/query keys and `Origin` in the key;
Cookie/Authorization requests bypass the CDN. Console CDN, negative caching and
stale serving are disabled. No query whitelist/blacklist, signed URL caching or
`FORCE_CACHE_ALL` is installed. The origin remains responsible for the exact
JSON allowlist, ownership-query rejection and private/error `no-store` responses.
No default, maximum or client TTL override is emitted: Google supports these
overrides in other cache modes, not `USE_ORIGIN_HEADERS`. The JSON 5/60-second
limits come from the origin headers and exact allowlist, not a backend TTL cap.
Preserve media headers and test both contracts during target qualification.

## SQL, archive and IAM safeguards

SQL explicitly selects PostgreSQL 16 Enterprise, dedicated general-purpose
`db-custom-1-3840`, `db-custom-2-8192` or `db-custom-4-16384`, single-zone, SSD and
deletion protection. Private IP, connector enforcement, trusted-client TLS and
Data API disabled are explicit. No public authorized network is emitted. Native
daily backups and seven-day PITR are enabled; at least eight automated backups
protect the seven-day log boundary. `backupTier` is output-only, so it is not
invented as a writable field: later readback must report native STANDARD backups.
Actual recovery requires the demonstrated retained window, RPO ≤5 minutes and
RTO ≤4 hours. Single-zone recovery is not automatic HA.

Initial disk sizing uses `max(100, 50 × ceil(U_post / 35))` GiB, including current
schema/index/restore/WAL/scratch needs, and refuses requirements above 500 GiB.
Initial allocation uses 50 GiB increments; native subsequent auto-increase can
use other increments. Keep `storageAutoResize=true` and limit `"500"`.
**Google may override these settings for critical database maintenance.** This
configured guardrail is not an absolute storage or billing guarantee. A drift
or allocation above 500 blocks further controller growth and requires operator
reconciliation. Preserve data and existing capacity; do not loop setting a limit
below actual allocation, stop SQL, delete backups/history or assume automatic
shrinking. Track the exception and its operator decision in
[NFT-215](https://linear.app/yulegent/issue/NFT-215).

The regional private archive has uniform bucket access, public access prevention
and object versioning, with no age-based deletion rules. Writers eventually get
only create/get, verified readers get get, and no runtime deletion permission is
planned. Generation-bound create/read verification remains in the application.
Set `archive.prefix` without a trailing slash (at most 199 ASCII bytes). The
planner adds the runtime separator to both the worker environment and scoped
archive grant, so both use the same canonical prefix of at most 200 bytes.
Archive write/eviction grants and activation stay gated; generations must outlive
every referencing SQL row and retained backup.

IAM output is an additive policy plan requiring fresh policy etags, not a full
project-policy replacement. Runtime identities cannot resize, grant access or
sign. Console diagnostics define exactly `run.services.get`,
`run.workerpools.get`, `cloudsql.instances.get`, `cloudsql.backupRuns.list` and a
separate `monitoring.timeSeries.list` role. Run reads bind to named resources;
SQL reads use the exact instance condition. Monitoring list is a project-level
read: bounded target filters are application restrictions, not field-level IAM.

Controller update permissions remain gated to the exact SQL instance and worker
pool. `actAs` is scoped to the worker identity and registry read to the exact
repository. IAM update permissions do not enforce a count, tier, field mask or
budget; reviewed controller code must. Only the separately approved authorizer
identity/key/release can acquire signing permission. None is installed by this
offline default.

## Commands and evidence boundaries

```sh
cp deploy/cloudrun/target.example.json /private/tmp/aggro-cloudrun-target.json
# Complete the non-secret proposed inputs and review them before these commands.
PYTHONDONTWRITEBYTECODE=1 python3 deploy/cloudrun/tools/operations.py validate --config /private/tmp/aggro-cloudrun-target.json
PYTHONDONTWRITEBYTECODE=1 python3 deploy/cloudrun/tools/operations.py render --config /private/tmp/aggro-cloudrun-target.json > /private/tmp/aggro-cloudrun-plan.json
PYTHONDONTWRITEBYTECODE=1 python3 deploy/cloudrun/tools/operations.py diff --config /private/tmp/aggro-cloudrun-target.json --previous /private/tmp/aggro-cloudrun-previous.json
PYTHONDONTWRITEBYTECODE=1 python3 deploy/cloudrun/tools/operations.py preflight --config /private/tmp/aggro-cloudrun-target.json --observed /private/tmp/aggro-cloudrun-receipts.json
PYTHONDONTWRITEBYTECODE=1 python3 deploy/cloudrun/tools/operations.py rollback-plan --config /private/tmp/aggro-cloudrun-target.json --previous /private/tmp/aggro-cloudrun-previous.json
PYTHONDONTWRITEBYTECODE=1 python3 deploy/cloudrun/tools/operations.py cleanup-plan --config /private/tmp/aggro-cloudrun-target.json --observed /private/tmp/aggro-cloudrun-receipts.json
```

All commands are offline. `validate` checks source inputs, not Google acceptance.
`diff` returns 2 for differences. Missing receipts make preflight/cleanup return
1 with named gaps. A complete preflight says `provided-receipts-match`, meaning
only consistency of supplied evidence; it performs no target probe or operation.
`--now` is for reproducible offline replay/tests, not a way to establish current
freshness. Supply receipts with project/region, config/source/cache identities,
UTC time/evidence provenance, actual SQL settings/capacity/roles, services,
private-route negative checks, cache/origin checks and recovery proof. Tests in
`test_cloudrun.py` show the bounded schema with explicitly synthetic data.

Controller target binding is plain public configuration plus a receipt SHA. Its
worker UID, full revision and SQL creation time must come from target readback.
If unknown, the controller definition is omitted. Even with a binding,
`CAPACITY_EXECUTION_ENABLED=false`; controller/scheduler, authorizer release,
Adder source, archive writes and eviction remain disarmed. Scheduler API
re-enablement itself requires explicit approval and catch-up review, because
missed jobs may run. No schedule or API-enable request is emitted.

The target plan must name its expiry, cleanup owner, maximum overlap USD and
fresh cost evidence. Preserve the $450 growth refusal and forecast alerts;
these are not hard spend caps. Include old hosting, backup/soft-delete/archive
retention, registry/collector, provider usage and any parallel frontend in overlap
costs. TTL expiry refuses new growth and surfaces an operator action, never an
automatic deletion.

Rollback plans restore reviewed immutable workload images only after schema,
private-routing and connection checks. After target writes, reconcile SQL,
checkpoints and receipts before resuming any old writer; DNS-only rollback is
insufficient. Cleanup plans require exact creation fingerprints/readback and
separate deletion/protection approval. They preserve archive generations and
source/shared resources; network cleanup requires all consumers reconciled.
Recovery plans validate the original manifest structurally and keep its original
fingerprint after cost/measurement evidence or overlap TTL expires. They do not
refresh historical dates to manufacture freshness. Provisioning/preflight still
require current evidence; recovery execution requires fresh identity/ownership,
capacity, schema, routing, etag and explicit approval evidence separately.
No cleanup or rollback request is executed by this tool.

The current registry cleaner depends on Kubernetes inventory and its shared
Lease. Moving only its CronJob image to Run is unsafe. Before target images can
be pruned or GKE retired, qualify complete Run/GKE-overlap revision/job/rollback
inventory and one shared publisher/deployer/pruner lock. Keep the old cleaner suspended throughout overlap; a dry-run report alone is
not a safe handoff. Prepare the secret-free [registry preservation packet](registry-preservation.md)
covering every supplied GKE/Run/revision/job/worker and frozen recovery reference.
Complete inventory plus a separately reviewed ongoing-disabled disposition or
shared coordination outside retired GKE is still required. Existing registry/image,
backup and source rollback obligations survive cluster retirement.

Prepare the [single-writer cutover packet](platform-cutover.md) and
[GKE retirement packet](gke-retirement.md) for exact identity, writer, transfer,
rollback, dependency and billing review. Both remain offline review artifacts;
their supplied receipt hashes do not establish live readiness or permission.

## Image and local verification

`continuous-worker` copies `/backend` plus the separately built
`backend/compat/adder/cmd/aggro-adder` executable. Both stages use their own
module declarations with `GOWORK=off`; Dingo is not included. Existing standalone
indexer, API and console targets remain. `capacity-controller` is its own image
and executable; `private-fee-authorizer` retains a separate target.

```sh
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s deploy/cloudrun/tools -p 'test_*.py'
# Optional SQL behavior QA: uses only cached postgres:16.13, no network/host ports.
AGGRO_CLOUDRUN_LOCAL_SQL_QA=1 PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s deploy/cloudrun/tools -p 'test_sql_provisioning.py'
# Optional native SQL QA: local PG16 binaries; fresh private loopback clusters only.
AGGRO_CLOUDRUN_PG16_BIN=/absolute/path/to/pg16/bin PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s deploy/cloudrun/tools -p 'test_sql_role_provisioning_pg16.py'
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s deploy/gke/tools -p 'test_*.py'
docker build --platform linux/amd64 --target continuous-worker -t aggro-worker:local -f backend/Dockerfile .
docker build --platform linux/amd64 --target capacity-controller -t aggro-controller:local -f backend/Dockerfile .
```

Cloud Run requires Linux x86_64 support. Its worker pools use manual instance
counts, not service autoscaling or min/max fields, and provide only ten seconds
between SIGTERM and SIGKILL. The explicit runtime profile drains in seven seconds
with a one-second cleanup budget; Kubernetes's legacy 35-second allowance is not
available there. Source fixtures do not qualify real platform shutdown, provider
accounting or regional quota/feature availability. The documented Run catalog
includes us-central1 and the v2 WorkerPool API exists; actual project eligibility
and observed target behavior remain approval-gated qualification inputs.

Primary references: [WorkerPool API](https://docs.cloud.google.com/run/docs/reference/rest/v2/projects.locations.workerPools),
[container contract](https://docs.cloud.google.com/run/docs/container-contract),
[Direct VPC](https://docs.cloud.google.com/run/docs/configuring/vpc-direct-vpc),
[private networking](https://docs.cloud.google.com/run/docs/securing/private-networking),
[SQL connector](https://docs.cloud.google.com/sql/docs/postgres/connect-run),
[SQL settings](https://docs.cloud.google.com/sql/docs/postgres/instance-settings),
[PostgreSQL log-retention boundary](https://docs.cloud.google.com/sql/docs/postgres/known-issues),
[Cloud CDN backend policy](https://docs.cloud.google.com/compute/docs/reference/rest/v1/backendServices),
[Cloud CDN TTL mode restrictions](https://docs.cloud.google.com/cdn/docs/using-ttl-overrides),
[SQL IAM conditions](https://docs.cloud.google.com/sql/docs/postgres/iam-conditions),
[Cloud SQL role defaults](https://docs.cloud.google.com/sql/docs/postgres/users).
