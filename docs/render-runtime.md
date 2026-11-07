# Render runtime and release operations

The replacement backend uses one immutable private Docker Hub image for four
continuously running roles: public API, private provider broker and background
runtime, private fee authorizer, and authenticated operator console. A separate
daily cron uses the same image for independent SQL backups. The storefront
remains on Vercel. Source and local tests do not establish deployment readiness;
record deployment and native acceptance evidence in the mapped Linear project.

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
| Broker | Standard | 4 plus observer 1 / 10 | Broker mTLS identity; provider credentials/admission; S3 evidence prefix |
| Authorizer | Starter | 2 / 4 | Authorizer mTLS identity; exact AWS KMS key only |
| Console | Starter | 2 / 4 | Console authentication and filtered SQL observations |
| Backup cron | Starter | 1 plus pg_dump 1 / 2 | Separate S3 backup prefix; read-only media/evidence version verification |

Continuous login caps include two overlapping revisions. Never autoscale or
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
SQL connection, SQL observer and private mTLS listener, but does not construct
provider clients, open archive storage or run background jobs or ingestion.
Authenticated `GET /health/live` identifies standby mode; readiness and provider
operations return HTTP 503. Unauthenticated or wrong-role peers remain denied.
This permits foundation qualification without claiming application readiness.
It does not authorize routing production traffic to the incomplete backend.

`BROKER_MODE` is accepted only on the Render broker. Omitting it retains `active`
behavior and mandatory Adder qualification. Standby requires
`MARKET_IS_LIVE=false`; trading activation and broker mode are independent.
After native provider acceptance, explicitly set the broker to `active` with
the verified target configuration. Never mark qualification flags true merely
to start a service. Switching back to standby stops provider-dependent service
and ingestion after the prior revision drains; it does not prove remote session
retirement or undo previously committed projections.

For a bounded experiment that leaves the persistent broker in standby, see
[timed broker qualification](render-broker-qualification.md). Its GitHub-only
one-off job uses the normal broker under a fixed process timeout and is shipped
unarmed; it does not change trading activation or credential configuration.

1. Run the relevant backend, fresh-PG18, console, compatibility and deployment
   checks and review the final change. All SQL fixtures use the fresh PG18
   baseline. Do not bypass required hosted
   checks when Actions billing or access prevents them.
2. GitHub builds once from the reviewed merged revision. For local qualification
   only, the equivalent non-publishing build is:
   `docker buildx build --platform linux/amd64 --target render-runtime -f backend/Dockerfile --load -t NAMESPACE/nft-market:REVISION .`.
   The target contains the backend, isolated Adder bridge, console assets and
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
   exact TLS settings and the five `BASELINE_*_PASSWORD_FILE` secret files.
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
   own origin too. The console requires no private-service certificate.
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

## Verify before routing traffic

Verify native baseline identity/grants, mandatory private SQL TLS, exact mTLS
peer and role denials, rotating OIDC token refresh, immutable S3 version reads,
wallet authentication, and activation-off submission/signing denial. Public
web services use `/health/ready`; private service port checks do not establish
authenticated application readiness, so probe them with the authorized mTLS
client identity. Verify console authentication/secure cookies on its actual
configured HTTPS origin before switching DNS.

The legacy Google proxy suffix is not evidence of Render client-IP identity.
The API and console reject the retired `TRUSTED_PROXY_CIDRS` and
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

### One-use provider recovery owner upgrade

The GitHub delivery stage in `scripts/render_owner_upgrade.py` is narrowly scoped
to `provider-recovery-budget-v1`. With its SQL artifact absent, it records a
read-only dormant result and never reads an owner credential. The preparation
admission file is deliberately unarmed. The introducing runtime PR must pin the
reviewed SQL SHA, the exact verified preparation image/platform pair, and a fresh
budget in `scripts/render-owner-upgrade-admission.json`. Budget values are decimal
USD strings; the quote must be at most one hour old, include the cron's $1 minimum
plus twenty minutes of the quoted Starter rate, reserve at most $2, and keep total
qualification admission within $50. Unarmed or expired admission blocks delivery.

After trusted-main/CI/registry and all-five inactive-role checks, delivery creates
one temporary Ohio cron in the existing workspace/environment. It copies only the
validated internal owner URL into `/etc/secrets/database-owner.url`; it never sends
the Render API key into the workload or adds owner credentials to runtime services.
The exact command is `/app/entrypoint operator upgrade-provider-recovery-v1` with a
required `DATABASE_UPGRADE_DEADLINE_UNIX` twenty minutes ahead. The command accepts
no arbitrary SQL and the forthcoming runtime refuses a missing forward upgrade.
The existing base bootstrap/grants stay immutable; old inactive binaries must
remain compatible with the atomic same-signature SQL update.

The controller admits one create and one trigger, reconciles lost responses with
GETs, verifies exact deployment/run/SQL receipt attribution, and removes the owned
cron on success or failure before allowing the five-role rollout. A lost deletion
response requires actual absence; unknown creation or unresolved cleanup fails the
workflow. Sanitized stage receipts join the existing delivery artifact. No raw
credentials, response bodies or arbitrary log messages enter that artifact.
GitHub runner loss can still leave a temporary resource: the deadline prevents a
later scheduled SQL application, but is not a resource TTL. Preserve the run/name/
service IDs and reconcile cleanup before any subsequent attempt; do not blindly
retrigger a potentially committed upgrade. Production database deletion is never
part of this stage. Existing GitHub environment and delivery concurrency controls
remain in force; there is no local or arbitrary-dispatch execution mode.

This is intentionally one-use staging. A same-image already-live delivery remains
read-only. Other later releases refuse `one_use_upgrade_cleanup_required` once the
old-image allowlist no longer matches. After successful upgrade and rollout, merge
the focused cleanup PR removing this temporary stage; do not turn it into recurring
owner access. Cleanup does not undo the forward SQL upgrade. Trading and provider
activation flags remain off throughout.
