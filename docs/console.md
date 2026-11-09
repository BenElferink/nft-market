# Operator console

The read-only owner console targets `https://console.aggro.pro` on Render.
This describes the implemented replacement, not deployment or live acceptance. The standalone
React/Vite application in `apps/console` is built into the shared `render-runtime` image
alongside the Go executable. Go serves those disk assets and the same-origin
`/api` routes. It does not load the storefront, wallet transaction packages,
Next.js or Vercel provider configuration. A missing or invalid asset directory
fails startup rather than serving a placeholder page.

## Render startup and evidence

`RUNTIME_PLATFORM=render` and the `admin` command serve the same static assets,
owner password login, opaque SQL sessions, CSRF checks and authenticated reads.
Use `aggro_render_console_login`, inheriting only `aggro_render_console`, with a
pool of two connections and a login cap of four for overlapping revisions.
The fresh PostgreSQL 18 baseline supplies the safe projections and authentication
tables. Startup verifies the baseline and restricted login; it never runs migrations.
See [Render database baseline](render-database-baseline.md) for restricted roles,
internal TLS settings and baseline verification.

The private broker runs `RunSQLCollector` with a separate one-connection pool
using the same `aggro_render_broker_login` identity as its four-connection main
pool. Its cap of ten covers two revisions. There is no sixth collector service
or identity. The console reads stored bounded observations and cannot choose SQL,
provider URLs or collector targets. The fixed sanitized diagnostics functions use the baseline database owner. They
require no extra runtime role or broad statistics grant. If native owner statistics
authority is limited, activity/progress/replication coverage is explicitly partial;
restricted activity counts and disabled timing remain unknown. PostgreSQL 18
vacuum memory uses bytes and dead item identifiers; WAL I/O comes from
`pg_stat_io` (cluster-wide counters), with separate source/reset metadata.

Render rejects `CONSOLE_DEV_LOOPBACK=true`; production cookies remain Secure and
HttpOnly. Until the native ingress identity and forwarding contract are qualified,
forwarded client identity is untrusted: login throttling uses the direct peer
address, which can group visitors behind an ingress. Do not copy Google proxy
ranges or trust a forwarded header without that qualification.

Render console reads never discover Google credentials or call a platform
management API. Startup rejects Google console/native management configuration
and Render management tokens. Do not provision provider keys, AWS credentials or
Google configuration to this service. Native Render service settings, PITR and
independent backup recovery remain unknown in the console until independently
verified; SQL archive rows do not prove object availability or recoverability.

`MARKET_IS_LIVE` defaults to `false` and accepts only exact `true` or `false`.
The UI identifies this as **console process configuration**. Deployed API, broker
and authorizer enforcement remains unknown from this setting; each service
independently enforces its own activation configuration. The console has no
activation control, signing, submission or registry publication route.

## Authentication and collection

`CONSOLE_ORIGIN` is the exact HTTPS origin and `CONSOLE_PASSWORD_HASH` is a bounded
Argon2id hash. Generate the hash with `backend console-password-hash`, passing a
single 24–256 byte password on stdin. Keep the password and resulting hash out of
source, command arguments and logs. `CONSOLE_ASSET_DIR` selects built Vite assets.

Sessions are opaque random tokens; only their digests and password-version digests
are stored in SQL. Cookies are host-only, Secure, HttpOnly and SameSite Strict.
Login, logout and authenticated requests enforce same-origin/host boundaries;
password attempts share bounded SQL throttling. Password replacement revokes old
sessions. No wallet, storefront session or browser-local credential is reused.

The broker's SQL observer coordinates revisions with a durable lease and fencing.
Pipeline and activity samples run every 15 seconds; database diagnostics run every
60 seconds. Visitor traffic does not initiate collection. Cancellation and source
failures preserve the last good payload and its original clock. History stores
bounded minute aggregates for up to seven days; its actual retained coverage is
reported separately. Cleanup is batched, deadline bounded and resumes after restart.

Runtime reads expose only sanitized worker, shared provider admission, automatic
Ogmios recovery and archive evidence. Original connection credentials, owner/fence
tokens, job payloads and raw errors stay private. Provider recovery keeps attempts,
backoff, readiness, escalation and native termination evidence distinct; missing
or stale evidence is not recovered health. See [provider recovery](provider-recovery.md).

The console does not collect native platform evidence or expose an HTTP refresh
command. Removed Kubernetes, CNPG, Cloud Run and capacity-controller routes and
models are not retained as historical placeholders. Native Render settings,
backup/PITR and recovery remain explicit unknowns pending independent qualification.

## Verification

Console checks cover generated API types, TypeScript, lint, unit tests and the
Vite production build. Go tests use fresh PostgreSQL 18 fixtures and restricted
console/broker roles for authentication, SQL observations, privacy and diagnostics.
Browser coverage exercises the real Go API and built assets, including keyboard,
responsive, loading, empty, stale and denied states. The shared Render image has
amd64/arm64 build coverage. These checks do not establish deployment or live readiness;
see [Render runtime](render-runtime.md) for release gates.

## Render interface

Overview (`/overview`) is the landing page; `/` redirects there while retaining
query state. Existing overview links with a `stage` or `node` selection still open
Pipeline. Overview summarizes stored history coverage, accepted and projected
slots, catalog policies, queue pressure and the latest broker process observation.
Absent or incomplete counters remain unknown; observed zero stays zero. Stale
samples keep their source clock and are labelled historical. No tip, progress
percentage, completion ETA, service health or cost estimate is inferred.

Pipeline, Database and Failures retain detailed investigation flows. Render
(`/infrastructure`, preserving old bookmarks) shows the configured service layout,
broker process samples, activation boundaries and native capability gaps. The
layout describes the repository deployment model, not a live inventory. Broker
process CPU/memory/pool values are not Render service totals. Detailed readiness,
lease and archive fields are disclosed separately. Sources retains freshness and
coverage evidence. Database recovery/archive panels appear only under Durability;
logical storage diagnostics remain separate from allocated native disk capacity.

The browser reuses the existing authenticated endpoints and shared query cache.
Visible-page reads refresh every 15 seconds, with the database sample every 60
seconds; background tabs do not poll. Visitors do not start collection. This UI
adds no collector, schema/grant, provider probe, cloud credential, native API,
exporter, Prometheus remote write, log drain or paid telemetry feature. The Render
dashboard link opens the existing native tooling for metrics, logs, deployments
and billing. Native evidence and spend remain unmeasured here; SQL reading and
existing collection still consume the provisioned database/runtime resources.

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

Accepted unavailable datums remain unresolved evidence gaps. The baseline exposes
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
Session/lock details use the bounded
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
WAL and native disk capacity remain distinct from filesystem usage. Backup completion
never establishes restore verification.

History stores one-minute fixed stage/database aggregates and up to ten largest
tables and ten largest indexes per sample for seven days. It excludes individual session/job histories.
Relation cohort changes and counter resets break continuity; absent samples are
not zero. History remains bounded to 720 response points and carries real sample
and reset timestamps. Collection overhead must be measured on the release being
considered; local fixtures and brief samples are not a sustained cost guarantee.

The browser fixture requires its own literal-loopback `aggro_console_ci` database
via `TEST_DATABASE_URL`; it holds its fixture lock for the server lifetime. Do
not share the ordinary `aggro_go_ci` database with browser runs.
