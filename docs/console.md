# Owner console

The owner console is a read-only view of cluster resources and indexer queue state. The project is [Owner Admin Console](https://linear.app/yulegent/project/owner-admin-console-86d222fb6fef). Cluster rollout, image publication, and hostname verification stay on that project's live-rollout issue. This page is the operator reference. `console.aggro.pro` is not a live service until DNS, the managed certificate, and `deploy-console` are explicitly applied.

The static UI lives in `apps/console`. The Go command `admin` serves that UI and the `/api` JSON API from one process. It does not run on the storefront and it does not add routes to `api.aggro.pro`.

## Hostname and Gateway

`console.aggro.pro` is a second listener on the existing `aggro-api` Gateway address, beside `api.aggro.pro`. The HTTPRoute lives in the `console` namespace. A ReferenceGrant in `public` allows that route to attach to the Gateway. Certificate Manager holds a DNS authorization, certificate, and cert-map entry named `aggro-console` on the shared `aggro-api` map.

`infra-bootstrap` prints both A records and both certificate CNAMEs. Point `console.aggro.pro` at the same address as `api.aggro.pro`, and publish the console certificate CNAME, only when applying that rollout. The console Deployment is a separate step (`deploy-console`). Gateway probes use unauthenticated `/health/live` and `/health/ready`. Those responses are `{"ok":true}` or `{"ok":false}` and contain no cluster or indexer data.

## Secrets

`deploy/gke/.env.local` is still parsed as literal data. It now needs five distinct database passwords of at least 24 characters, plus the two console secrets:

| Key | Where it goes |
| --- | --- |
| `DB_CONSOLE_PASSWORD` | CloudNativePG basic-auth Secret `postgres/aggro-db-console`, username `aggro_console`. The console workload's `DATABASE_URL` uses this password against the internal pooler. |
| `CONSOLE_PASSWORD` | Only `console/backend-admin`. Compared in constant time by `POST /api/session`. |
| `CONSOLE_JWT_SECRET` | Only `console/backend-admin`. HMAC key for the session JWT. At least 24 characters in the env file, and distinct from `CONSOLE_PASSWORD`. |

`make secrets` and `make deploy` require these three keys in the env file because they render the console Secret with the other backend Secrets. Rendering that Secret does not start the console.

Provider URLs and keys are copied to the API, authorizer, indexers, and console so the console can read the Ogmios tip. `PINATA_GATEWAY_TOKEN` stays on the API. The migrator Secret remains database-only. `CONSOLE_PASSWORD` and `CONSOLE_JWT_SECRET` are never copied into the other Secrets, the image, or an API response.

## Session boundary

`POST /api/session` sets an `HttpOnly`, `Secure`, `SameSite=Strict` cookie. The JWT audience is `https://console.aggro.pro` and the cookie expires in 12 hours. `DELETE /api/session` clears it. After eight failed passwords in 15 minutes, further attempts from that client are rejected.

Every other `/api` route requires that cookie. A request whose `Origin` is present and is not `https://console.aggro.pro` is rejected. CORS is disabled. The UI shell is static. Figures load only after login. A stolen cookie can read the dashboard until expiry. It cannot pause work, kick a queue, scale a workload, resync a job, or change indexer rows.

## Database role

CloudNativePG manages login role `aggro_console` beside `aggro_api`, `aggro_indexer`, and `aggro_authorizer`. The role is not a superuser and cannot create databases or roles.

Additive migration `backend/migrations/011_console.sql` creates `console_samples` and grants privileges only when `aggro_console` already exists:

- `SELECT` on `block_cursors`, `chain_history_cursor`, `chain_metadata_repair`, `policy_shards`, `collections`, `discover_addresses`, `indexer_jobs`, `queue_failures`, `index_sync_failures`, `work_windows`, and `window_completions`.
- `SELECT`, `INSERT`, and `DELETE` on `console_samples` only.

There is no `UPDATE` grant, and no grant on credentials, media objects, loyalty tables, fee authorizations, or rate-limit state. Queue and catalog rows stay read-only. The process deletes `console_samples` rows older than seven days and inserts its own sample. Apply the migration with the normal migration Job before relying on those grants. `deploy-console` checks that the installed checksums match the release record and does not run SQL.

## What the screens read

The UI polls about every 10 seconds. Empty, loading, stale, and partial states stay visible. Below 960px the summary panels stack. Below 520px definition lists stack instead of clipping a wide table.

| Screen | Source |
| --- | --- |
| Cluster totals and the namespace, deployment, and pod tree | metrics-server pod metrics against pod requests. The `console` ServiceAccount may get and list pods, deployments, replicasets, nodes, persistent volume claims, namespaces, and `metrics.k8s.io` pods and nodes. It cannot read Secrets, logs, or exec, and it cannot write. |
| CPU, memory, and disk charts (`1h`, `24h`, `7d`) | Cloud Monitoring time series through Workload Identity on `aggro-console` (`roles/monitoring.viewer`): container CPU, container memory, pod volume used bytes, and node ephemeral storage when Autopilot exports it. If Monitoring returns nothing, charts fall back to `console_samples`. |
| Postgres disk | `pg_database_size` for the logical size, the postgres PVC capacity when the API list includes it, and Monitoring volume used bytes. If volume bytes are missing, the card shows that gap and does not invent a usage percent. |
| Own-process samples | Every 30 seconds, when in-cluster metrics are available, the process writes summed CPU and memory to `console_samples` and keeps seven days. Outside the cluster this loop does not run. |
| Chain summary | `block_cursors`, `chain_history_cursor`, `chain_metadata_repair`, and a live Ogmios tip. Lag is against the 2160-slot stability window. Queue counts use the existing ready, leased, delayed, and unfinished predicates on open jobs. |
| Policy and venue drill-down | Policy shard, then policy, then open `work_windows` (`pending` versus `window_completions`). Market rows are venue address, created and spent cursors versus tip, then open windows. |
| Catalog progress | `collections` (`assets_complete`, `catalog_cursor_slot`, `catalog_gap_parked`, `sync_status`). |
| Errors | Unresolved and parked `queue_failures` and `index_sync_failures`, filtered by pipeline and state. Queries use open windows, active jobs, and unresolved failures rather than full job history, and stay inside the pooler's 20s statement timeout. |

`GOOGLE_CLOUD_PROJECT` comes from the console ConfigMap. `CONSOLE_CLUSTER_NAME`, when set in the process environment, limits Monitoring queries to that cluster. The rendered ConfigMap does not set it.

The admin pod requests `500m` CPU and `1Gi` memory, matching the other Go workloads. It is the only Go workload that mounts a Kubernetes API token (`automountServiceAccountToken: true`). The other pods keep that mount off. The `console` namespace uses the same default-deny policy as the others, plus DNS, public TCP 443 egress, egress to the pooler on 5432, egress to the control-plane CIDR on 443, and Gateway health-check ingress on 8080.

## Image and deploy-console

`backend/Dockerfile` target `admin-console` is separate from `public-api`, `cardano-chain-indexer`, and `cardano-market-indexer`. Its build copies `apps/console/out` over `backend/internal/admin/webdist` and then compiles the `admin` command. The committed `webdist` file is only a placeholder so the Go package builds before that copy. The three required service targets do not run that stage.

`make image-build`, `make image-push`, and `make release` still publish only those three images and write their digests into `deploy/releases/<version>.json`. A record may also include:

```json
"admin-console": "<registry>/admin-console@sha256:<64 hex>"
```

That key is optional for API and indexer rollout. `make deploy-console VERSION=<version>` refuses a record that lacks it. When the digest is present, the command applies the console ConfigMap and database CA, then the admin Deployment, Service, health policy, and PodDisruptionBudget, and waits for the admin rollout. It does not roll the API or the indexers.

`make status` prints `public`, `cardano`, and `postgres`. Inspect namespace `console` on its own. Build the `admin-console` target from the repository root context, the same context the three service targets use, and record the immutable digest before `deploy-console`. This runbook does not apply that image.

## Local process

The `admin` command uses the normal backend config for `DATABASE_URL` and provider URLs, plus `CONSOLE_PASSWORD` and `CONSOLE_JWT_SECRET`. `/health/ready` pings PostgreSQL and still returns no dashboard data. In-cluster pod and metrics reads require the mounted ServiceAccount token; without it the namespace list is empty and metrics coverage is unavailable. Tip coverage is unavailable when Ogmios is unset. Charts then depend on `console_samples`.

Serve the real UI by building the `admin-console` image, or by compiling `admin` after the static export has replaced the `webdist` placeholder. The placeholder shell is not the console UI.
