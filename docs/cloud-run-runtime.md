# Cloud Run runtime and database connections

`config.LoadForWorkload(command)` loads the existing application configuration and
then its runtime contract. `Config.ConfigureRuntime(command)` supports entry points
such as the console that intentionally load no storefront/provider credentials.
Runtime settings are backend-only and never enter the public configuration DTO.

## Binding and lifecycle

`PORT` is a decimal TCP port between 1 and 65535. It selects `0.0.0.0:PORT`.
Without `PORT`, `LISTEN` retains supported TCP host/port bindings and defaults to
`:8080`. Both variables may be supplied only when LISTEN selects the same port
and an empty/`0.0.0.0` host. Conflicting ports, loopback-only ingress with PORT,
invalid numbers and malformed bindings fail before database/provider startup.
The legacy private authorizer also validates `FEE_AUTHORIZER_LISTEN`, default 8443;
its application TLS certificate/key remain mandatory in the default application-TLS
mode. The separate explicit [Cloud Run authorizer transport](fee-authorizer.md)
uses platform TLS termination and container HTTP; it is never inferred from PORT.

`RUNTIME_PLATFORM=cloud-run` is explicit. A process with Cloud Run's `K_SERVICE`
environment refuses the legacy fallback. HTTP services on this platform require
PORT and the authenticated Cloud SQL connector mode below. Legacy/GKE keeps the
existing TLS and API/authorizer/worker 35-second drain allowance; the legacy console
retains 10 seconds.

Cold-start database/client initialization is bounded by
`RUNTIME_STARTUP_TIMEOUT_SECONDS` (default 20, range 1–120). Credential sources retain
a separate service lifetime: completing the startup deadline does not invalidate
later token refresh. The common HTTP lifecycle preserves accepted request contexts
through its drain, then cancels and closes unfinished connections without replay.
Cloud Run defaults to 7 seconds, configurable with `HTTP_DRAIN_TIMEOUT_SECONDS` up
to 8, followed by a bounded 1-second resource cleanup. Listener/initialization
failures also release owned resources. A cleanup timeout is an error, not evidence
that outstanding work completed. The platform provides a 10-second SIGTERM window;
local tests do not establish target execution behavior. [Cloud Run container
contract](https://docs.cloud.google.com/run/docs/container-contract).

Liveness performs no SQL/provider work. Incoming readiness gets a 2-second SQL
bound. There is no provider health probe, warm-up RPC or readiness timer. Existing
application origin/CORS, proxy validation, authentication, body bounds, cookies
and transaction pending behavior remain in their application handlers. The
lifecycle does not retry a signed operation or persist business state on disk.

The Cloud Run combined worker keeps a 7-second engine drain inside one 8-second
worker/SQL-observer deadline. That deadline starts when cancellation or a component
exit is observed, even when neither component returns. A deadline produces the
existing fatal drain sentinel; resource cleanup is skipped while goroutines still
own SQL/provider resources. Process termination closes local peers. Ogmios
logical ownership subsequently recovers through the database-tracked admission
path; that does not prove remote peer/accounting termination. Generic/UTxORPC
ownership stays conservative under the [admission recovery
contract](provider-admission.md). Existing `RunContinuous` callers retain 35 seconds.

## Separate database transport modes

`DATABASE_CONNECTION_MODE=verified-tls` is the legacy default. Remote connections
require `DATABASE_SSL_CA_FILE` and exact `DATABASE_SSL_SERVERNAME`, minimum TLS1.2,
normal certificate/hostname verification and no plaintext fallback. Loopback-only
disposable development PostgreSQL retains its supported local connection path.

`DATABASE_CONNECTION_MODE=cloud-sql-connector` requires:

- `CLOUD_SQL_INSTANCE_CONNECTION_NAME` as the exact `project:region:instance`.
- `DATABASE_URL=postgresql://ROLE:URL_ENCODED_PASSWORD@cloudsql/DATABASE` with the
  literal host `cloudsql`, no explicit port and no transport/session overrides.
- The reviewed `DATABASE_ROLE_BUDGET_JSON` below, bound to that same instance.
- Application Default Credentials authorized for that instance's connector access,
  and a private VPC route supplied by the platform infrastructure.

The pinned official Go connector v1.25.4 owns authenticated encryption, always uses
private IP and lazy refresh, and has no raw-network fallback. PostgreSQL's inner
TLS setting is absent only in this mode because the mandatory connector supplies
the authenticated encrypted transport. Database username/password authentication
and SQL-role privileges remain separate from connector IAM authorization.
Legacy CA/server-name settings cannot be combined with connector mode. URL fields,
query parameters or pgservice/session environment cannot redirect its target.
[Official connector implementation and pgx guidance](https://github.com/GoogleCloudPlatform/cloud-sql-go-connector/tree/v1.25.4)
and [serverless lazy refresh](https://docs.cloud.google.com/sql/docs/postgres/connect-connectors).

Local transport seams and test certificates verify failure/identity behavior;
they do not prove Cloud SQL IAM, private routing or a named instance's certificate
identity. Those require separately authorized target qualification.

## Workload pools and the reviewed role budget

Pools have zero minimum/idle allocations. Defaults are API/authorizer 2, combined
worker 4, and migration/operator 1. Cloud Run console, collector and controller
require explicit `DATABASE_MAX_CONNECTIONS`; their declared pool must match the
budget. Generic limits range 1–8, with worker 2–4. The existing
`WORKER_DATABASE_MAX_CONNECTIONS` remains supported; conflicting generic/worker
values fail. Both worker engines share the worker pool.

A Cloud Run worker additionally requires `CONSOLE_COLLECTOR_DATABASE_URL` for
`aggro_console_collector`, with a separate fixed pool 1. Its SQL-only collector
continues while no HTTP service is warm. Two workers and two overlapping revisions
reserve four collector connections. The indexer login receives no collector
business-table or privileged diagnostic grants.

This example illustrates the shape; 200 is not a claim about an unobserved target.
The renderer/operator must supply the reviewed minimum and actual role caps for
the qualified SQL profile. Passwords are absent from this manifest.

```json
{
  "schemaVersion": 1,
  "instanceConnectionName": "example-project:us-central1:example-sql",
  "maxConnections": 200,
  "reservedConnections": 4,
  "roles": [
    {"role":"aggro_api","connectionLimit":32,"workloads":[{"name":"api","poolSize":2,"maxInstances":8,"revisionOverlap":2}]},
    {"role":"aggro_authorizer","connectionLimit":8,"workloads":[{"name":"authorizer","poolSize":2,"maxInstances":2,"revisionOverlap":2}]},
    {"role":"aggro_indexer","connectionLimit":16,"workloads":[{"name":"worker","poolSize":4,"maxInstances":2,"revisionOverlap":2}]},
    {"role":"aggro_console_web","connectionLimit":8,"workloads":[{"name":"console","poolSize":2,"maxInstances":2,"revisionOverlap":2}]},
    {"role":"aggro_console_collector","connectionLimit":4,"workloads":[{"name":"collector","poolSize":1,"maxInstances":2,"revisionOverlap":2}]},
    {"role":"aggro_capacity_controller","connectionLimit":4,"workloads":[{"name":"controller","poolSize":2,"maxInstances":1,"revisionOverlap":2}]},
    {"role":"aggro_migrator","connectionLimit":2,"workloads":[{"name":"migration","poolSize":1,"maxInstances":1,"revisionOverlap":1}]},
    {"role":"aggro_operator","connectionLimit":2,"workloads":[{"name":"operator","poolSize":1,"maxInstances":1,"revisionOverlap":1}]}
  ]
}
```

This allocates 76 enforced role slots plus 4 internal/recovery slots. Each role cap
must cover the sum of its `poolSize*maxInstances*revisionOverlap`. All role caps,
including unused capacity, and the internal reserve must fit within 70% of the
reviewed minimum and the observed SQL `max_connections`. All eight fixed workload
bindings are required, including disarmed services and migration/operator needs;
request/worker allocations include at least two revisions. Duplicate/unknown JSON
keys, omitted roles and unbounded caps fail closed.

At startup and each newly opened connection, the process reads actual
`max_connections`, database/session identity and `pg_roles`. Actual SQL capacity
must be at least the reviewed manifest minimum; a qualified upward resize can
retain the conservative manifest and unchanged caps. A lower profile requires a
reviewed manifest and qualification before restart. Every declared role must be
LOGIN, non-superuser and have exactly its reviewed positive `rolconnlimit`.
Application roles also refuse role/database creation, replication and RLS bypass
attributes and direct/transitive memberships in privileged groups, PostgreSQL
predefined groups, `cloudsqlsuperuser`, or another allocated workload/operator role.
Narrow custom NOLOGIN groups remain supported; the operator must review their
object grants. Built-in-auth Cloud SQL users receive `cloudsqlsuperuser` by default
unless assigned custom database roles. Provision the restricted custom role and
remove elevated memberships before starting services; direct NO* attributes alone
do not prevent SET ROLE. [Cloud SQL database users and default
roles](https://docs.cloud.google.com/sql/docs/postgres/users).
No runtime process creates roles, changes caps or repairs grants.
The database operator provisions/reconciles these limits before services start.
PostgreSQL enforces login caps across processes/databases; saturated connections
are refused, not borrowed from another role. [PostgreSQL role connection
limits](https://www.postgresql.org/docs/16/sql-createrole.html).

`DB.CapacityEvidence()` reports the most recent observed actual capacity and
allocation timestamp. A capacity operation must use `DB.VerifyCapacity(ctx)` for
a fresh, bounded existing-pool read immediately before dispatch. It must also
validate a proposed lower profile against the reviewed budget; startup evidence
alone cannot authorize a later change. Role caps do not expand automatically.
Enforcement covers the allocated application/operator logins; the internal
reserve and remaining 30% protect separately controlled platform/recovery needs,
not an authorization to create additional unbounded application logins.

An unavailable target, role-cap mismatch or missing identity fails startup.
Investigate the fixed instance, actual `max_connections` and the eight role caps
using the authorized operator workflow. Correct the reviewed configuration or
privilege provisioning; do not disable encryption, use a superuser app login,
raise pool caps, or route through a different target to make a service start.

Operator migration/repair commands retain an exact nonexpiring SQL owner while
using their reviewed pool of one. See [SQL maintenance ownership](operator-maintenance.md)
for command classification, additive038/039 permissions, fresh bootstrap and
manual abandoned-owner recovery; the shared fence does not quiesce writers.
