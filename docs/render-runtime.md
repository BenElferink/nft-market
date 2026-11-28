# Render runtime and release operations

The replacement backend uses one immutable private Docker Hub image for three
continuously running roles: public API, private provider broker and background
runtime, and private fee authorizer. A separate
daily cron uses the same image for independent SQL backups. The storefront
remains on Vercel. Source and local tests do not establish deployment readiness;
record deployment and native acceptance evidence in the mapped GitHub project issue.

## Resource and credential boundaries

Use one Pro workspace in Ohio, PostgreSQL 18 with direct private connections,
and no Redis or connection pooler. Start with the reviewed `1c-4g` database and
20 GB storage, storage autoscaling and HA disabled. Growth is an explicit
capacity/budget decision, capped at 100 GB under the initial authorization.
The deployment generator intentionally does not manage the existing database
or workspace billing, so syncing application services cannot replace the DB.

| Role | Compute | SQL pool / login cap | Other authority |
| --- | --- | --- | --- |
| API | Starter | 2 / 4 | API mTLS identity; S3 media prefix read/write |
| Broker | Standard | 4 + 1 reserved lease connection / 10 | Broker mTLS identity; provider credentials/admission; S3 evidence prefix |
| Authorizer | Starter | 2 / 4 | Authorizer mTLS identity; exact AWS KMS key only |
| Backup cron | Starter | 1 plus pg_dump 1 / 2 | Separate S3 backup prefix; read-only media/evidence version verification |

Continuous login caps include two overlapping revisions; the broker uses 4 + 1
reserved = 5 per revision, 10 over two, with zero headroom. Any extra broker-login
session during an overlap is refused with 53300; raising that cap to 12 is a
later operator option. Never autoscale or
increase replicas without reviewing the shared connection budget. Use a 45-second
Render shutdown allowance: the broker drains components within 35 seconds and
request roles have bounded HTTP/SQL cleanup. Worker claims, leases, checkpoint
commits and provider admission remain SQL coordinated during revision overlap.

At the approved rates, Pro is $25/month, the initial database is $61/month,
three Starter services total $21/month and the Standard broker is $25/month.
The cron and AWS are additional usage. Keep approximately $30 reserved for
metered costs, with a $150 target, $250 operating ceiling and separate $50 native
qualification allowance. Existing Google invoices, tax and the existing Vercel
subscription are outside that estimate. Verify current invoice/pricing before
changing the resource plan; storage capacity alone is not a cost qualification.

API and authorizer call only named broker operations. No provider endpoints,
credentials, arbitrary URLs or generic JSON-RPC are accepted over that transport.
Private listeners require TLS 1.3, a dedicated CA and exact service URI SANs;
operations authorize the verified role independently of TLS. See
[certificate provisioning](private-service-certificates.md) and
[the broker contract](private-chain-broker.md).

Database connections deliberately use a different boundary: Render's private
network, mandatory TLS, exact internal `dpg-…` hostname/port and private DNS
addresses. Render's private certificate is not verified. There is no plaintext
fallback and no external IP allowlist. Each connection verifies the PostgreSQL18
baseline receipt and its exact restricted login/group. See
[the schema and grants](render-database-baseline.md) and Render's
[connection documentation](https://render.com/docs/postgresql-creating-connecting).

## Build and provision

Routine releases use [GitHub delivery to Render](github-render-delivery.md): merge
a reviewed PR, pass exact-revision CI, then publish and deploy through GitHub.
Do not publish or deploy locally. The initial provisioning steps below are
reference material, not authorization to create or replace resources. The
[ingestion architecture](indexer-architecture.md)
requires Adder and target-specific native-byte/metering qualification. Blueprint
qualification flags remain false until that evidence exists.

The initial Blueprint sets `BROKER_MODE=standby`. This mode starts the restricted
SQL connection and private mTLS listener, but does not construct
provider clients, open archive storage or run background jobs or ingestion.
Authenticated `GET /health/live` identifies standby mode; readiness and provider
operations return HTTP 503. Named operations use the normal broker
`admission-unavailable` wire error; health retains its mode/ready response.
Unauthenticated or wrong-role peers remain denied.
This permits foundation qualification without claiming application readiness.
It does not authorize routing production traffic to the incomplete backend.

`BROKER_MODE` is accepted only on the Render broker. Omitting it retains `active`
behavior and mandatory Adder qualification. Standby requires
`MARKET_IS_LIVE=false`; trading activation and broker mode are independent.
After native provider acceptance, explicitly set the broker to `active` with
the verified target configuration. Active startup also verifies the additive
metadata datum paging index before constructing any ingestion source. Install it
with the temporary-owner `operator install-metadata-datum-index-v1` command as
described in [history metadata operations](ogmios-history.md); standby and
request-only serving do not require it. The API and active broker also verify the
[trait facet tables](render-database-baseline.md#collection-trait-facets-upgrade)
at startup; install those before deploying either. The API also checks the
[assets desk name index](render-database-baseline.md#assets-desk-name-index),
but only logs a warning without it. Never mark qualification flags true merely
to start a service. Switching back to standby stops provider-dependent service
and ingestion after the prior revision drains; it does not prove remote session
retirement or undo previously committed projections.

Continuous workers retain their existing startup network proof. Its outer bound
allows one configured SQL queue wait plus one session hold (20 seconds by default,
at most 23); actual dialing/proof remains subject to the at-most-eight-second
granted lease and any shorter caller deadline. A typed shared-admission deferral keeps the
process and metrics publisher alive while that pipeline waits at
least thirty seconds, or its longer bounded admission delay, before retrying.
Queues and readiness remain gated on successful proof. Wrong-network,
authorization and configuration failures remain fatal; standalone worker runs
retain one-shot startup. This adds no health probe, provider session limit or
platform telemetry feature.

### Owner reads before ingestion

`BROKER_MODE=requests` is an explicit non-ingesting broker composition. It starts
only the existing restricted SQL pool and authenticated named
provider operations. It does not construct chain engines, Adder, evidence
archive clients, AWS clients or workers. It requires `HISTORY_SOURCE=adder`,
`MARKET_IS_LIVE=false`, configured Ogmios/Kupo endpoints and the normal durable
provider admission. It does not waive the native qualification flags for any
future `active` mode or direct chain-source construction.

Asset-owner reads use Kupo only for bounded exact-unit candidate references and
verify their current unit, address and datum at one fresh, network-authenticated
acquired Ogmios ledger point. They do not scan unrelated venue history. Empty
hints leave ownership unknown; spent/missing or invalid ledger candidates fail
as unavailable. A payment-only wallet can have an address without a stake key;
an unrecognized script never becomes a wallet owner. The UI labels its catalogue
fallback as **Indexed seller**, never as a verified current owner. Trading and
submission remain disabled; no owner read is permission to sign or trade.

Request-mode health liveness identifies `mode=requests`. Readiness remains HTTP
503 with `ready=false`: it does not pretend that an idle SQL listener proves
provider readiness, and health polling does not consume provider quota. Qualify
the actual public owner operation separately with the approved provider budget.
The existing delivery guard still requires persistent `standby`; installing this
code alone neither changes that guard nor configures or enables the mode. A
separately reviewed GitHub-delivered configuration transition must bind the exact
image, unchanged private identities, provider endpoints/credential destinations,
Free-plan budget and mode-specific verification. Keep the ingestion qualification
flags false and do not switch to `active` merely to repair owner display. After
native read verification, record that evidence separately from ingestion or
trading readiness.

1. Run the relevant backend, fresh-PG18, compatibility and deployment
   checks and review the final change. All SQL fixtures use the fresh PG18
   baseline. Do not bypass required hosted
   checks when Actions billing or access prevents them.
2. GitHub builds once from the reviewed merged revision. For local qualification
   only, the equivalent non-publishing build is:
   `docker buildx build --platform linux/amd64 --target render-runtime -f backend/Dockerfile --load -t NAMESPACE/nft-market:REVISION .`.
   The target contains the backend, isolated Adder bridge and
   PostgreSQL18 dump/restore clients. It runs as UID 65532 with GID 1000 so Render-mounted secret files are
   readable without root privileges. The named `aggro` user has `/bin/sh` and a
   private home/`.ssh` directory for Render-managed operator shells; no SSH daemon
   or authorized keys are included. It contains no
   provider credentials, signing material, service certificates or release file.
   The runtime explicitly installs `ca-certificates` for AWS and provider HTTPS;
   verify `/etc/ssl/certs/ca-certificates.crt` exists and public TLS verification
   succeeds. The PostgreSQL base alone does not provide those public trust roots.
3. The publisher requires a **private** `nft-market` Docker Hub repository.
   GitHub publishes the immutable image, reads back its registry digest, and verifies
   the platform/entrypoint and installed binary versions. Every service and
   cron must reference that exact digest, never a mutable tag. Give Render a
   separate read-only pull credential; it does not belong in service env vars.
4. Generate a secret-free Blueprint with `scripts/render-blueprint.py --image
   docker.io/NAMESPACE/nft-market@sha256:DIGEST --registry-credential NAME
   --database-host INTERNAL_HOST --output /private/tmp/render.yaml`.
   Validate it against [Render's schema](https://render.com/schema/render.yaml.json)
   or its Blueprint validator. JSON output is valid YAML. It defines two public
   web services, two private services and one daily cron; previews are off.
   Set the Render Docker Command to `/app/entrypoint ROLE`, including for cron
   jobs. The explicit executable works when Render overrides the image entrypoint;
   a bare role name is not an executable.
5. Bootstrap once from a dedicated temporary operator workload inside the
   private network. Set the Render Docker Command to `/app/entrypoint baseline`
   with the actual DB owner URL,
   exact TLS settings and the four `BASELINE_*_PASSWORD_FILE` secret files.
   It accepts no arguments, refuses populated/legacy databases and prints no
   credentials. Remove owner access and bootstrap password files from that
   workload afterward. Never put owner credentials on a runtime service or
   use runtime startup to apply schemas. Native owner role/extension privileges
   must be verified on Render; local superuser success is insufficient.
6. Set each runtime's own restricted `DATABASE_URL`. Add only that role's CA,
   leaf certificate and key at `/etc/secrets/ca.pem`, `service.pem`, `service.key`.
   The offline CA private key must never enter Render. Resolve actual private
   hostnames first; bind DNS SANs and exact HTTPS `BROKER_ORIGIN` and
   `FEE_AUTHORIZER_URL` to those hosts and ports. The authorizer validates its
   own origin too.
7. Bind the AWS OIDC trust to each exact Render workload subject, and restrict
   resource permissions to its own prefix/key. No static AWS keys, Google
   credentials or Render management tokens belong in these services. See
   [AWS identity and S3 configuration](aws-runtime.md). Enable S3 versioning,
   block public access, require encrypted transport, and disable object expiry
   or noncurrent-version deletion until reachability across all restore points
   is proven. Leave archive eviction off during initial qualification.

Render supports [private Docker Hub images](https://render.com/docs/deploying-an-image).
Its current connector does not create image-backed private services, so use the
CLI or dashboard/Blueprint for those resources. Secrets marked `sync: false` are entered
at initial creation; later changes require explicit service configuration. Add
the service secret files before expecting startup to succeed.

### Image CDN key (`NFTCDN_KEY`)

`NFTCDN_KEY` is the mainnet nftcdn HMAC key (base64, 32 bytes) for the API's
`/ipfs/asset` image route; see [media delivery](media-delivery.md). It is an
API-only secret (`sync: false` in the Blueprint): the broker, authorizer, backup
and operator workloads refuse to start if it is set, and the API refuses a
malformed key or one set with `NETWORK` other than `mainnet`. Leaving it unset
turns the route off (503); a value that is set but blank is refused at startup. Preprod and preview need no key.

Rotate it without exposing the value in chat, logs or commits:

1. Create a new key in the nftcdn dashboard.
2. Set `NFTCDN_KEY` on the API service in Render to the new value.
3. Redeploy the API; confirm a mainnet `/ipfs/asset/{unit}/thumb256` request returns
   200 `image/*` and that no response carries a nftcdn URL or `tk=`.
4. Revoke the old key in the nftcdn dashboard.

## Verify before routing traffic

Verify native baseline identity/grants, mandatory private SQL TLS, exact mTLS
peer and role denials, rotating OIDC token refresh, immutable S3 version reads,
wallet authentication, and activation-off submission/signing denial. Public
web services use `/health/ready`. The API's readiness never waits for a pool
connection: a pool whose every connection is busy reports ready, and a failing
database probe fails readiness only after 30 seconds of consecutive failures
(at once before the first healthy probe, so a new deploy that cannot reach the
database takes no traffic). Render routes nothing to an instance that fails
readiness, so with one instance a failed probe is itself an outage (#373).
Private service port checks do not establish
authenticated application readiness, so probe them with the authorized mTLS
client identity.

The legacy Google proxy suffix is not evidence of Render client-IP identity.
The API rejects the retired `TRUSTED_PROXY_CIDRS` and
`TRUSTED_FRONTEND_IP` settings. Until native ingress identity is qualified, rate
limits use the actual socket peer and may be shared by users behind a Render
proxy. Forwarded headers cannot select a different rate-limit bucket.

Qualify broad catalogue/history rebuild, provider admission/backpressure,
restart and overlapping-deploy recovery, pending-job restoration, API/database
behavior under representative traffic, CPU/memory/connection limits, storage
growth and attributable cost. Empty bounded queries do not establish absence
of chain data. A stale cache is not proof of current readiness.

Native PITR must cover seven days and meet the 15-minute RPO/four-hour RTO,
including new database provision, restore, job recovery, replay tail and service
readiness. Render excludes the most recent ten minutes from its recoverable
window; measure the actual window and recovery. Qualify the separate seven daily
S3 backup points and their pinned media/archive versions using
[the backup runbook](render-backups.md). Daily dumps do not provide the native
15-minute RPO. Local restore evidence does not establish native restore timing.

All service environments default to `MARKET_IS_LIVE=false`. A verified release,
key, healthy database, deployed revision, DNS change or merge never turns trading
on. A new immutable holder release must pin the new AWS key before the authorizer
loads a signer. Wallet authentication and passive validation remain available
without a signer while inactive. Follow the separate
[activation boundary](market-activation.md); do not sign or submit as a deploy test.

### Forward upgrade verification after delivery

GitHub delivery updates only the four existing role images; it does not read a
database owner credential or create a temporary owner workload. The one-use
provider recovery installation stage is not repeated on later releases.

The installed `operations.forward_upgrades` receipt and exact function verification
remain permanent runtime requirements. The fixed owner command is retained for
explicitly admitted restoration of older backups; see the
[forward upgrade and restore procedure](render-database-baseline.md#explicit-provider-recovery-forward-upgrade).
Removing delivery staging neither removes the SQL upgrade nor weakens runtime
verification, and it does not enable trading or provider ingestion.

## Decommission the console service

The operator console is removed from source, the image and delivery. Once this
change is merged and the four-role delivery is live, suspend and then delete the
Render service `nft-market-console`, remove the `console.aggro.pro` DNS record and
delete the `CONSOLE_ORIGIN` and `CONSOLE_PASSWORD_HASH` secrets. The
console database role and schemas are dropped by the operator-applied console
retirement upgrade (see the baseline contract); until it runs, no password file
is used for them. Bootstrap refuses `BASELINE_CONSOLE_PASSWORD_FILE`. Deleting the service is an operator action; it does not change
the market activation boundary.
