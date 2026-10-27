# Operator console

The read-only owner console runs at `https://console.aggro.pro`, with runtime
support for the existing GKE stack and the Cloud Run/Cloud SQL profile. The standalone
React/Vite application in `apps/console` is built into the `admin-console` image
alongside the Go executable. Go serves those disk assets and the same-origin
`/api` routes. It does not load the storefront, wallet transaction packages,
Next.js or Vercel provider configuration. A missing or invalid asset directory
fails startup rather than serving a placeholder page.

## Trust and state boundaries

- `admin` serves the UI and authenticated API. Its `aggro_console_web` database
  role reads explicit safe operational projections and collected observations,
  and writes console authentication state. It has no Kubernetes service-account
  token or chain-provider credential. In the managed profile, an owner can request
  bounded native Google reads using a separately scoped read-only service identity.
  The console has no operational mutation, signing, deployment or resize route.
- `admin-collector` runs background collection. Its separate
  `aggro_console_collector` role reads the required operational projections and
  writes observation metadata. It cannot change marketplace, queue, indexer or
  chain state, or read authentication tables. Observations persist across web
  and collector restarts. Source failures become unavailable/stale sections;
  they do not turn into healthy zeros or block unrelated sections.
- Only the collector receives the fixed `OGMIOS_URL`/`OGMIOS_API_KEY` and a
  Kubernetes token. Namespaced RBAC permits `get`/`list` of Pods, controllers,
  Jobs, events, PVCs, CNPG cluster/pooler/backup resources and Pod metrics in the
  configured namespaces. It grants no Secrets, logs, exec, nodes/proxy, cluster
  administration or resource writes. A separate narrow ClusterRole grants only
  `get`/`list` of core nodes and Metrics API nodes to the collector, for node
  capacity and actual usage. It grants no node subresources. Node totals remain
  distinct from workload requests and limits. Resource summaries and history count
  each nonterminal Pod container once; completed/failed Pods remain in inventory
  but do not inflate current usage or reservations. Missing active metrics remain
  unavailable. Only running CNPG instance Pods are PostgreSQL exporter targets;
  pooler Pods remain visible in inventory. These are GKE-only sources. They are
  historical evidence when `RUNTIME_PLATFORM=cloud-run`; their old values cannot
  establish managed-runtime health.
- PostgreSQL owns authentication and observation state. Migration `014` adds
  console authentication; `015` adds safe observations, `016` adds persisted
  pipeline relationships, `017` adds sanitized PostgreSQL diagnostics, and `018`/`019` bound summary and hierarchy query costs; `020` adds structural unlinked-work reads, and `021` exposes stored policy asset aggregates. Managed roles exist before console rollout. Migrations install owner-only
  static `reconcile_grants()` functions; `console-migrate` calls them using the
  migrator identity after applying migrations, so late-created console roles
  receive grants even if an ordinary backend migration ran first.
  Collection uses fixed source queries and bounded sanitized observations;
  the browser cannot choose provider URLs, SQL, namespaces or Kubernetes paths.

## Managed-runtime evidence

`RUNTIME_PLATFORM=cloud-run` selects the managed profile. The Pipeline remains
the first workspace. Infrastructure adds Cloud Run resource generations,
revisions, configured limits and native instance samples; Database adds Cloud
SQL configuration, backup-run evidence, recovery-window evidence and archive
observations. Sources shows each source and its clocks. Retained Kubernetes,
PVC and CNPG observations are explicitly historical and appear in a collapsed
Infrastructure section. No old Kubernetes state is promoted to Cloud Run health.

Authenticated `GET /api/v1/runtime` reads fixed safe SQL projections. It returns
schema version 1, the selected platform and per-source status, reason,
`sampledAt`, `checkedAt` and data. Missing or stale evidence remains unknown;
an observed zero remains zero. Freshness limits are 45 seconds for worker
snapshots, ten minutes for capacity decisions and five minutes for native
platform samples. An available source is evidence availability, not a claim
that every observed workload, archive batch or controller decision is healthy.

The SQL response contains the latest five worker observations, shared provider
admission counters, the first 101 pending archive records as a bounded count,
the latest twenty archive batches, and the latest twenty safe capacity decisions.
The worker view exposes readiness, CPU, Go memory, pool usage, live lease
booleans and archive health without owner identities, fence tokens or raw
metrics. Archive failures use a fixed error code; no object locator, manifest,
raw provider error or original payload is returned. Counts and recent batches
do not prove complete archive coverage or object availability. Provider calls,
messages and stream events remain separate cumulative counters; their billing
coefficients and billing periods remain unknown. Capacity decisions show
refusals, evidence gaps, ages, USD forecasts, alert thresholds and the fixed
worker 1–2 bounds and configured SQL storage growth guardrail of 500 GiB. Cloud
SQL can override automatic growth settings and that limit for
[critical maintenance](https://docs.cloud.google.com/sql/docs/postgres/instance-settings#storage-capacity).
The setting is not a guaranteed storage or billing ceiling. These observations
grant no resize or arming authority.

### Automatic provider recovery

Sources and Pipeline's worker/provider evidence disclosure show **Automatic
Ogmios recovery** from the existing fifteen-second pipeline collector sample.
Migration `042_console_provider_recovery.sql` adds a fixed, collector-only SQL
helper. The web role reads the cached pipeline observation; neither page views
nor platform refresh requests execute this helper or open provider sessions.
The optional helper read has its own read-only transaction and three-second
deadline. A missing migration, denied permission or failed query leaves recovery
unavailable without discarding a valid pipeline sample. The existing observer
lease, task cadence, history retention and write reserve are unchanged.

The summary covers at most 100 retained Ogmios episodes, active first, with up
to 20 episode details and five recent attempts per episode. Counts are sampled,
not global totals. Truncation includes omitted details and attempts; IDs and
attempt totals remain decimal strings. Escalated counts can overlap connecting
or retrying counts because an escalation flag survives subsequent attempts.
Fixed failure categories, resolution, retry deadlines and the first 100
unfinished jobs with a recorded provider deferral are visible without owners,
tokens, port IDs, endpoints, credentials, raw errors, job payloads or signed data. Both indexes on
existing tables use the normal concurrent migration phase. The job sample
includes currently locked jobs so a locked backlog cannot cause an unbounded
eligibility scan. A recorded deferral does not establish that a job is still
waiting; its deadline is the earliest stored retry within the bounded sample.

The collector's sample/check clocks survive API reads. Samples older than two
minutes are stale; a failed latest pipeline observation keeps prior recovery
data explicitly historical. Missing, malformed and denied observations have no
sample or data and cannot become healthy zero counts. An observed empty history
is distinct from unavailable evidence and does not establish provider health.
Escalated episodes continue bounded automatic retries. This read-only view has
no release, reset or retry controls. Logical resolution does not prove physical
session closure, provider accounting retirement, Free eligibility or billing.
See [automatic recovery](provider-recovery.md) for runtime behavior and the
separate native qualification boundary.

The continuous worker also runs `RunSQLCollector` under a separate
`CONSOLE_COLLECTOR_DATABASE_URL` credential with the collector role and pool size
one. With at most two workers and two overlapping revisions, that consumes at
most four collector connections. The request console uses pool size two, for
at most eight connections with two instances and two overlapping revisions.
The collector retains pipeline, SQL database/activity and history observations
without HTTP viewers, Kubernetes access or cloud API calls. It does not keep a
request service warm. The existing GKE `admin-collector` remains supported.

Migration `040_console_periodic.sql` coordinates the SQL observer across upgraded
collectors sharing one database, including the managed and GKE profiles. A single
console-metadata lease owns pipeline, database/activity sampling, minute history
aggregation and history cleanup. Each task has a durable next deadline, so
takeover or restart does not replay missed intervals or repeat a completed
sample immediately. Source failures retain the existing last-good sample clock;
coordination failures publish nothing and retry while indexing continues. A failed
individual task leaves its deadline unchanged and does not suppress other due
samples or cleanup.

The lease uses the database wall clock, a monotonic fence and a 30-second
lifetime. Contenders retry after five seconds; database acquisition/lock latency
and the next task's execution add to the time before replacement evidence is
published. Tasks execute sequentially, renewing between tasks, with a 12-second
source-read deadline and a separate three-second write deadline. Publication,
history aggregation and cleanup lock/recheck the current owner/fence/expiry and
commit their next deadline in the same transaction. Late or cancelled work rolls
back. No session lock, extra lease connection or connection held between
operations is required; each worker retains its separate collector pool of one.
The web role cannot access lease metadata, and the collector gains no business
or authentication-table rights.

History cleanup deletes at most 500 rows in one pass across expired, future and
per-section excess samples. Existing time and section/time indexes select
candidates and fixed 10,080-point cutoffs; cleanup does not rank the whole table.
A full batch becomes due after five seconds, allowing interrupted backlogs to
resume between ordinary samples; a drained batch returns to the hourly cadence.
The seven-day retention, five-minute future tolerance and 10,080 points per
section remain unchanged. Individual worker process snapshots are collected
separately and are not deduplicated by this lease.

For rollout, apply the migration through the existing explicit migration
procedure, then drain/replace every old collector before claiming coordinated
collection. Older binaries still write without the new fence. A missing or
unavailable coordination table holds the new SQL observer in retry rather than
falling back to duplicate work or terminating ingestion. No live migration,
collector rollout, native backup schedule or registry-pruner change is implied
by the source implementation.

Native reads occur only when the authenticated owner presses **Collect platform
evidence**, which requests `GET /api/v1/runtime?refresh=platform`. Ordinary visible
SQL refreshes do not look up cloud credentials or call native APIs. Native
collection is limited to one attempt per minute per console process, four
concurrent reads, two seconds per request and a four-second total diagnostic
request deadline. Responses are capped at 2 MiB. The result is cached in memory;
process restart or scale-to-zero loses it and the source is unavailable until
requested again. No scheduler, paid telemetry, public HTTP warming or automatic
cloud writes are involved.

Configure only fixed resource identities:

| Variable | Meaning |
| --- | --- |
| `CONSOLE_CLOUD_PROJECT` | Exact Google project ID |
| `CONSOLE_CLOUD_REGION` | Exact regional resource location |
| `CONSOLE_CLOUD_RUN_SERVICES` | Comma-separated list of at most four service names |
| `CONSOLE_CLOUD_RUN_WORKER_POOL` | Optional worker-pool name |
| `CLOUD_SQL_INSTANCE_CONNECTION_NAME` | Exact `project:region:instance`, matching the above project and region |

The native client issues only fixed GETs for configured Cloud Run resources,
SQL instance configuration, the first five backup runs, the native recovery
window and at most 100 built-in metric series. Traffic and revision identities
are projected without container environment, URLs, IP addresses, certificates,
raw errors or credential values. Generation mismatch or reconciliation never
becomes ready. Instance metrics distinguish active/idle series and revisions;
absent, stale or out-of-target series never become zero or a total. Metric
source clocks retain the actual sample time, including while cached; resource
types and revision labels follow Google's [monitored resource definitions](https://docs.cloud.google.com/monitoring/api/resources).
SQL disk
usage comes from native metric samples separately from configured disk size.
Backup configuration, successful backup runs and a reported recovery window
are not a completed restore proof; `restoreVerified` remains unknown.

Google's [worker-pool GET](https://docs.cloud.google.com/run/docs/reference/rest/v2/projects.locations.workerPools/get)
requires the `cloud-platform` OAuth scope; SQL's
[instance GET](https://docs.cloud.google.com/sql/docs/postgres/admin-api/rest/v1beta4/instances/get)
also requires a supported broader API scope. The identity must separately have
only the reviewed resource-read and built-in Monitoring-read IAM permissions
from the Cloud Run deployment profile. OAuth scope selection does not apply
IAM grants. Native failures remain unavailable. An explicit Google `BILLING_DISABLED`
error is shown as billing disabled for that source; an unclassified HTTP403
is access denied with its cause unknown. An exact HTTP404 reports that the
configured resource was not found. Fixed messages never include raw provider
errors, account metadata or credentials, and diagnostics do not retry or
repair billing/IAM. Source implementation and local fixtures do not establish
target IAM, metric availability, deployment or recovery verification.

Migration `037` exposes only named views and fixed read-only routines in
`console_observe`, preserving restricted schema access and existing owner-only
grant reconciliation. It grants neither raw operational-table access nor
arbitrary SQL/function execution to either console role.

For the existing GKE profile, the `console` namespace has restricted Pod security and default-deny ingress and
egress. Both workloads request and limit 250m CPU/512Mi each. Web egress permits
DNS and the private pooler. Collector adds the Kubernetes API on 443, discovered
CNPG PostgreSQL Pods on 9187 and operator-supplied public IPv4 Ogmios CIDRs on
443. It has no metadata-service or generic internet path. NetworkPolicy cannot
follow DNS names: use the managed provider's reviewed stable egress destinations
and update the explicit CIDRs when those destinations change. Validation rejects
`0.0.0.0/0`, IPv6, and any range overlapping private, shared, loopback,
link-local, protocol-assignment, documentation, benchmark, deprecated relay,
multicast or reserved IPv4 space, including supernets containing those ranges.
Wholly public unicast provider networks remain supported; use the narrowest
reviewed destinations. Only web receives a ClusterIP Service and Gateway route.

## Replica and recovery evidence

Infrastructure separates native controller desired, observed, ready and updated
replica counts from observed Pod totals. It shows owner UID, generation and
observed generation. The generation comparison only reports whether an
identified controller has observed its current generation; it does not prove
readiness. Missing fields in older observations remain unknown, while an
explicit native zero stays zero.

CNPG Pooler owners have a separate table for `desiredInstances`, cluster
reference and inventory coverage, using the existing collector `get`/`list`
rights. This is configured intent. The console does not infer readiness from a
Pooler name or count its resources again in Pod totals.

Recovery compares fresh, valid UTC native endpoints against seven days using
their exact fractional precision. Missing, stale, invalid, reversed or future
observations leave the duration comparison unknown. The reported endpoint span
does not prove continuous recovery coverage, a verified restore, application
recovery or cutover readiness. Console observation history is separate from
Cloud SQL recovery evidence. Sources describes the selected runtime; it does
not combine source and target into a migration status or add operational
controls.

## Authentication and configuration

`CONSOLE_PASSWORD_HASH` is an Argon2id PHC value generated by:

```bash
go -C backend run ./cmd/backend console-password-hash < /secure/path/password-input
```

Provide the password through stdin using your local secret-handling workflow.
Store the generated hash, two distinct generated database passwords of at least
24 characters, and the fixed collector HTTPS Ogmios URL/key (default port or explicit port 443) in the literal env file
shown by `deploy/gke/backend.env.example`. Never source that file. Shell-looking
characters in hashes and passwords remain literal data. Console-only values are
optional and ignored by ordinary API/indexer secret generation.

Production uses stored `CONSOLE_ORIGIN=https://console.aggro.pro`,
`CONSOLE_DEV_LOOPBACK=false`, `CONSOLE_ASSET_DIR=/app/console`, private database
TLS with `DATABASE_SSL_CA_FILE` and `DATABASE_SSL_SERVERNAME`, and `LISTEN=:8080`.
The deployment records the verified Gateway frontend IP and trusted proxy CIDRs;
client headers do not choose the console's trusted origin. Password entry,
stateful sessions, lockout and CSRF checks belong to the Go API. Production
cookies require HTTPS. Keep the exact configured origin when testing through the
Gateway. Credential rotation rolls only the two console workloads and replaces
their Secret data so old credentials do not linger.

For local development, the existing Compose database binds only loopback. Start
it with `docker compose -f deploy/docker-compose.yml up -d`, then open
`psql postgresql://aggro:aggro@127.0.0.1:5432/aggro` and create the two local roles:

```sql
CREATE ROLE aggro_console_web LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE;
CREATE ROLE aggro_console_collector LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE;
\password aggro_console_web
\password aggro_console_collector
```

Use the `\password` prompts to choose distinct development passwords. From the
repository root, apply migrations and reconcile grants with the local owner
credential (the Compose password is a development fixture):

```bash
DATABASE_URL=postgresql://aggro:aggro@127.0.0.1:5432/aggro go -C backend run ./cmd/backend migrate
DATABASE_URL=postgresql://aggro:aggro@127.0.0.1:5432/aggro go -C backend run ./cmd/backend console-grants
pnpm --filter @aggro/console build
```

For the web process, set `DATABASE_URL` to a properly URL-encoded connection URI
for `aggro_console_web`; the collector uses its own `aggro_console_collector` URI.
The local owner credential is only for migrations and grant reconciliation. Set
`CONSOLE_ASSET_DIR` to the absolute `apps/console/dist` path and
`CONSOLE_PASSWORD_HASH` to the generated hash. To serve HTTP locally, explicitly
set `CONSOLE_DEV_LOOPBACK=true`, `CONSOLE_ORIGIN=http://127.0.0.1:8080` and
`LISTEN=127.0.0.1:8080`, then run:

```bash
go -C backend run ./cmd/backend admin
```

Loopback mode requires a loopback origin/listener and is an explicit local-only
exception. Run `admin-collector` separately with its own database credential and
source configuration when collection is desired. Local builds and fixture
observations do not establish production source availability.

## Explicit rollout

The existing three-image backend release and ordinary `infra-*`, `secrets`,
`deploy`, `deploy-api` and `deploy-indexers` targets retain their existing scope.
They do not provision console credentials, identities, certificate entries,
Gateway listeners or workloads. Console commands are explicit and source
changes do not execute them automatically.

Prerequisites are the existing private PostgreSQL cluster/pooler, migrator Secret
and database CA ConfigMaps, verified GKE context, shared `public/api` Gateway and
`aggro-api` certificate map/address, Docker Buildx, registry access and a reviewed
fixed Ogmios destination allowlist. Select actual application/operator namespaces
using `CONSOLE_NAMESPACES`; defaults are
`public,cardano,postgres,cnpg-system,cert-manager`.

Use a fresh immutable `VERSION` and pass the same `CONSOLE_HOST`,
`CONSOLE_NAMESPACES` and `CONSOLE_OGMIOS_CIDRS` values to each release command:

```bash
make console-image-build VERSION=v0.1.0
make console-release VERSION=v0.1.0 CONSOLE_OGMIOS_CIDRS="$REVIEWED_PROVIDER_CIDRS"
make console-render VERSION=v0.1.0 CONSOLE_OGMIOS_CIDRS="$REVIEWED_PROVIDER_CIDRS"
# The following commands change live infrastructure and require rollout authorization.
make console-bootstrap VERSION=v0.1.0
make console-secrets VERSION=v0.1.0 ENV_FILE=deploy/gke/.env.local
make console-infra VERSION=v0.1.0 CONSOLE_OGMIOS_CIDRS="$REVIEWED_PROVIDER_CIDRS"
make console-migrate VERSION=v0.1.0 CONSOLE_OGMIOS_CIDRS="$REVIEWED_PROVIDER_CIDRS"
make deploy-console VERSION=v0.1.0 CONSOLE_OGMIOS_CIDRS="$REVIEWED_PROVIDER_CIDRS"
```

`console-image-build` builds locally without publishing. `console-image-push` and
`console-release` publish one multi-architecture `admin-console` image and record
its immutable digest, source fingerprint and migration checksums in
`deploy/releases/console-VERSION.json`; they do not replace the three-image
release record. The publish operation uses a private stable source snapshot and
refuses existing tags. `console-render` is secret-free and has no cloud writes.
`console-bootstrap` adds only the console certificate/DNS authorization and map
entry; configure its printed DNS authorization and point the console hostname at
the shared Gateway address. Wait for certificate readiness before public access.
`console-secrets` updates only console role/workload credentials.
`console-infra` adds scoped roles, policies and the extra named Gateway listener.
It appends CNPG roles using a resource-version guard and preserves existing roles.
For releases containing migration `019`, `console-migrate` first runs the fixed
`deploy/gke/console-indexes.sql` as the database operator. It builds the ten
hierarchy indexes concurrently, with bounded lock/statement timeouts, and checks
that every index is valid, then refreshes planner statistics on the two indexed
tables and two fixed expression-statistics objects before running migrations. This avoids blocking indexer
writes while indexing existing history. A failed concurrent build must be inspected
and its invalid index repaired before retrying; the tool never drops indexes.
Fresh databases create the same indexes through migration `019`.
Migration `034` adds kind-specific stream candidate views with the same seven
safe identity/state/parent columns. Its companion
`migrations/concurrent/034_pipeline_stream.sql` builds one ordered partial index
on validated market windows through the ordinary migrator's concurrent-index
phase. It lets a bounded stream page read windows in key order instead of
sorting every historical window at the venue; no raw-table role grant is added.

`console-migrate` uses the console image with the existing migrator identity,
waits for both managed roles, applies embedded additive migrations and runs a
second migrator Job with `console-grants` to reconcile the fixed role grants.
Both Jobs use only the migrator database Secret and explicit mainnet/database TLS
settings, so console migrations do not inherit provider or contract-release
configuration from the ordinary backend ConfigMap. After both Jobs complete,
`console-migrate` executes the fixed `deploy/gke/console-diagnostics.sql` on the
primary as the database operator. It validates or creates the non-login
`aggro_console_diagnostics` role, grants inherited `pg_read_all_stats`, binds only
the two fixed diagnostic functions, and removes schema CREATE and public/web
EXECUTE privileges. The runtime roles never inherit the diagnostic role or broad
statistics access. Ordinary migrations need no CREATEROLE, console credentials,
or diagnostic-owner membership; before operator binding the basic database view
remains available with an explicit capability gap. Function execution grants are
reconciled by the operator binding, while ordinary grant reconciliation handles
only the safe relation views. This keeps repeated migrations usable after the
diagnostic functions change owner.
`deploy-console` requires the exact recorded migration set/checksums before
rolling the web and collector. Public API/indexer images also need compatibility
with an expanded schema before a later ordinary deployment; publish a matching
backend release rather than reusing an older schema record.

After an authorized rollout, verify HTTPS host/certificate routing, readiness,
login and logout, rejected origins/CSRF, an expired session, and each observation
section's age/status against real sources. Check a failed/stale source and
collector restart without losing prior observation timestamps. Verify narrow and
wide layouts, keyboard operation and the absence of provider/authentication
material in browser responses. Deployment rollout success is separate from this
authenticated live acceptance. Activating trading or production collectors is
subject to its own operator authorization.

## Verification

The console workflow checks generated API types, TypeScript, unit tests and the
Vite production build. The backend workflow covers Go and PostgreSQL behavior;
console browser coverage exercises the Go API. Docker CI compiles the
`admin-console` target for amd64/arm64 without publication. Deploy-tool unit tests
render namespace/network/RBAC boundaries, confirm credential recipients and
literal handling, and preserve unrelated command/release behavior. These checks
do not claim that infrastructure, database migrations or live sources are ready.

## Pipeline-first interface

Pipeline (`/indexers`) is the landing page; `/` and `/overview` redirect there
while retaining query state. Pipeline, Database and Failures are primary sections;
Infrastructure and Sources are secondary. Kubernetes workload/node/container
resources, topology and warnings are consolidated on Infrastructure. Database
retains relevant PVC and backup evidence through scoped observations.

The stage map visually separates normal indexing (ledger history, catalog projection
and market discovery) from fixers (metadata repair, datum repair and policy resync),
while retaining their dependency links and shared drill-down behavior. It
distinguishes history acceptance from verified coverage, metadata
repair, catalog shards/policies/assets, market venues/created-spent streams,
datum dependencies and resync work. Hierarchy children are loaded in keyset pages
of at most 100 records; opaque node IDs are UI handles, never authority. Parent
relationships come from persisted keys. Legacy or missing relationships remain
unlinked, and shared dependencies use cross-links. A current queue claim is
labelled leased, not proof of a running worker. Neither a populated map nor a
finished repair establishes global completion. No execution traces or ETAs are
inferred from sampled counters.

Accepted unavailable datums remain unresolved evidence gaps. Migration 023 exposes
`dormant` jobs separately from ready, leased, delayed, exhausted and retryable
work, with `acceptedUnavailable` output and `dormantJobs` counts in Datum repair.
The disposition matches an exact recorded output and datum hash; a new output
sharing that hash keeps its normal retries and operational gate/outage state.
Failure receipts remain visible as `datum_accepted_unavailable`, without counting
as retryable or permanent operational failures. Verified cached bytes remove the
pending disposition; no completeness or successful listing is inferred. Safe
owner-rights views preserve the console roles' read-only business-table boundary.

`GET /api/v1/pipeline/children` accepts a parent ID, optional cursor/state and
bounded limit. `GET /api/v1/pipeline/node` resolves an exact node for deep links.
Hierarchy reads keep the three-second statement deadline and use transaction-local
custom plans so repeated prepared requests retain parent-specific selectivity. This
setting does not change PostgreSQL defaults or other service transactions.
Stream reads select a bounded job page and, when capacity remains, a bounded
window page before resolving node details. Existing window/catalog parents take
precedence over a stream link, and an absent stream parent has no children.
State filters and keyset cursors apply before each kind's limit, including the
job-to-window page boundary; completed historical evidence remains visible.
The collector reads shared admission counters through SQL. Its independent
Ogmios tip probe is disabled; live tip and lag stay unavailable with an explicit
observation time/reason until an admitted worker observation supplies them. See
[shared provider admission](provider-admission.md) for the Free limits and recovery
contract.
Node fields expose safe identifiers, numeric evidence, relation links and
allowlisted details; arbitrary job payloads, claim tokens and raw errors are
excluded. The existing indexer observation gains an additive typed topology.

Policy rows show asset units beside the cursor; selecting a policy opens a dedicated
**Policy assets** section. Asset units count current catalog rows, catalog identities
group recognized CIP-labelled counterparts, and NFT units use the catalog's
quantity-one and label rules. These nullable stored aggregates are not global chain
supply. Catalog completeness is separate from the counts; the observation timestamp
records the read, not when each aggregate was last refreshed. Reads enrich only the
bounded policy page through an allowlisted view, without scanning assets per policy.

Stage cards lead directly to the selected branch. Normal flow and fixers remain
visually separate; each branch shows its hierarchy levels, and selected work links
back to its branch and immediate parent.

## Database diagnostics

Database has Overview, Activity, Storage, Maintenance and Durability tabs.
`GET /api/v1/database` reads the stored 60-second diagnostic sample;
`GET /api/v1/database/activity` reads the independent 15-second activity sample.
`GET /api/v1/database/storage` returns only stored PostgreSQL-namespace PVC
capacity, not the Kubernetes inventory. Session/lock details use the bounded
cached activity sample; table/index details support bounded paging through safe
catalog projections. Browser requests never invoke the privileged diagnostic
functions or initiate source collection.

Diagnostic functions use a fixed `pg_catalog` search path and schema-qualified
relations. They expose only the current database's safe activity fields: backend
identity (PID plus start time), role/state, ages, waits, lock modes and blocking
relationships. They omit query text, parameters, client addresses, application
names, archive commands, replication connection strings and job/provider secrets.
Cluster-wide WAL and replication counters are labelled as such. No extensions or
PostgreSQL timing settings are enabled by the console.

Disabled timing/activity/count collection remains explicit capability metadata;
unsupported timing values remain null. Dead tuples and live rows are estimates,
not measured bloat. Index scan counts depend on statistics reset time and do not
independently prove an index is unnecessary. Table total bytes include indexes and
TOAST; do not add them again to separately listed index bytes. Logical database,
WAL and PVC capacity remain distinct from filesystem usage. Backup completion
never establishes restore verification.

History stores one-minute fixed stage/database aggregates and up to ten largest
tables and ten largest indexes per sample for seven days. It excludes individual session/job histories.
Relation cohort changes and counter resets break continuity; absent samples are
not zero. History remains bounded to 720 response points and carries real sample
and reset timestamps. Collection overhead must be measured on the release being
considered; local fixtures and brief samples are not a sustained cost guarantee.
