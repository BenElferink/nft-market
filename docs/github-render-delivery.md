# GitHub delivery to Render

The `Render delivery` workflow is the release path for the five existing inactive
Render roles. Merge a reviewed PR into `main`; do not build, push or deploy a
replacement from an operator laptop. Local builds remain useful verification.
The storefront has its own Vercel delivery path.

## Required setup

This code does not configure accounts, access controls or production secrets.
Before enabling it, prepare the `render-production` GitHub environment with a
selected-branch rule allowing only `main`. Preserve any existing reviewer rules;
a new manual reviewer gate is not required for the authorized autopilot workflow.
Use these **environment secrets**, never repository files or Docker build arguments:

| Secret | Authority |
| --- | --- |
| `DOCKER_HUB_PUSH_TOKEN` | Dedicated CI personal token for `belferink1996` with Repo Read & Write; this applies to all repositories the account can access, not only `nft-market`. Do not grant Delete or Cloud Sandboxes access. |
| `RENDER_DEPLOY_API_KEY` | Read the five named services, deployments, environment variables, secret files, environment groups and job/events metadata; update only their image/display name and trigger deployments; read the fixed PostgreSQL instance and update only its display name |

Docker personal tokens cannot be restricted to one repository; their Read & Write
permission includes pushing to repositories the account manages. See the
[Docker access-token reference](https://docs.docker.com/security/access-tokens/reference/).
Render retains its separate pull-only registry credential. No wallet, AWS, CA
private key or owner-console password belongs in GitHub for this workflow.
The helper needs to compare environment and mounted-file values in memory; it
records only configuration hashes. It never updates those values. Render scoped
keys are currently early access; do not claim a normal account API key is
resource-scoped. If suitable scoping is unavailable, review that broader authority
before installing the secret. The helper's fixed target allowlist limits its own
requests; it does not reduce the credential's platform permissions.

Branch protection and review of workflow/deployment changes are recommended;
this implementation neither configures them nor treats them as verified setup.
The helper independently requires a merged PR and successful exact-revision CI.
It does not change environment policy, the visibility of an existing repository or API permissions.
Preserve existing required reviewers and the main-only environment restriction;
do not bypass configured controls to make a release run.

## Admission and delivery

A successful **main-push** `Docker images` run starts delivery. PR runs, forks,
manual Docker runs and non-main completions cannot admit it. The exact source SHA
must still be current `main` and belong to a PR merged into `main`.

Before publication, the helper waits for successful `Go backend`, `Docker images`,
`Deploy tooling` and `Dependency audit` runs for that SHA, plus every other
registered main-push workflow for that SHA. A failed, canceled, missing or pending
check cannot count as success. The four existing workflows' main-push filters
cover the same shared-image inputs; their ordinary PR checks remain separate.
The focused test protects this fixed filter contract. Docs-only edits do not
build or deploy an image. New main-push CI workflows should be considered when
reviewing this admission contract.

Before any image push, GitHub exchanges the existing CI PAT for a short-lived Hub
bearer token, then checks exactly `belferink1996/nft-market`. If absent (HTTP 404),
it issues one creation request with `is_private=true`, records an exclusive intent,
and independently reads the repository back. The repository must be private and
an image repository in that exact namespace, with read/write access. Public,
foreign, denied, ambiguous or mismatched responses stop before publication or
Render changes. Both preexisting and newly created repositories produce a sanitized
verification receipt bound to the source revision and UTC readback time. No plan
upgrade, purchase, visibility change or automatic creation
retry occurs. Credentials and response bodies remain in memory. A failed create
requires reconciliation against the intent before retrying the workflow.

GitHub builds one `linux/amd64` runtime image, publishes it by immutable digest,
and reads the exact manifest back from Docker Hub. It does not move a mutable tag.
The image carries the checked-out revision label and BuildKit provenance. A
network-disabled, read-only container check verifies nonroot execution, the
entrypoint/CMD, public CA bundle, console assets, inactive default and PostgreSQL
client versions; its application binary hashes are retained. Before
mutating Render, delivery rechecks CI and current `main`; an obsolete revision
stops. Once a rollout starts, later merges queue behind it and do not cancel it.
GitHub may replace an older pending concurrency-group run with a newer one; the
current-main guard prevents an obsolete queued revision from deploying.

The helper checks exact Ohio workspace/environment/service/registry identities,
existing live deployments, instance counts, commands, plans, no linked environment
groups, no running qualification jobs and no active backup. It requires
`MARKET_IS_LIVE=false`, broker standby with both native qualification flags false,
and no runtime release file or KMS signer configuration. API/broker pre-deploy
commands must be their exact authenticated identity checks; the other three
pre-deploy commands must be empty. It refuses static AWS
credentials. It snapshots configuration, environment and secret-file fingerprints.

The publisher writes only `docker.io/belferink1996/nft-market`. During the bounded
rename migration, existing images may come from that repository or the previous
`docker.io/belferink1996/aggro-backend`, and existing display names must be exactly
`aggro-render-ROLE` or `nft-market-ROLE` for each pinned service ID. No arbitrary
repository, namespace or name is admitted.

Only the new display name, image fields and deploy triggers are written, in this
order: broker, API, console, authorizer, backup. Commands, pre-deploy commands, IAM, environment,
certificates, secret mounts and cron schedule are preserved. No migration,
registry initialization, KMS test, signing, manual backup or trading activation is
introduced. Each deploy must become live with the exact image and amd64 manifest,
with the strict new name and unchanged configuration, including the existing slug
and public/private URLs. A changed address stops before that role's deploy; it is
not silently repaired by changing DNS, origin variables or certificates. The
complete set is read again after the last role.

After all five roles verify, the same workflow updates only the display name of
PostgreSQL `dpg-dbiv2bcs728c738d67f0-a` to `nft-market-pg18`, if needed. It checks
Ohio/workspace/environment, PostgreSQL 18, private-only access, the original
`aggro` database and `aggro_owner` user, and unchanged metadata before/after this
name-only PATCH. Each runtime's private database hostname must remain the exact
existing database ID; its environment and credentials remain fingerprinted and
unchanged. This step creates no deployment and executes no SQL. An uncertain
response stops with its intent retained; no automatic retry or rollback occurs.

Keep GoDaddy CNAMEs and the existing onrender/private hostnames unchanged. AWS
roles/OIDC IDs, SPIFFE role identities, S3/KMS resources and the persisted
`aggro-render-v1` baseline identity are not display names and are not renamed.
The old registry remains available for rollback. Remove the old-name/repository
admission in a focused follow-up only after native migration verification.
The cron exclusion is 02:30–03:30 UTC; delivery reserves its entire 90-minute
rollout plus a five-minute margin before that window, refusing to start from
00:55 through 03:30. Mutation guards also reserve a 30-second margin for each
bounded HTTP request before the exclusion starts.

The last checks require API and console SQL readiness, public API trading disabled,
and unauthenticated console access denied. Private services have only Render TCP
checks in this workflow: **private authenticated readiness remains unverified**.
Keep the separately authorized mTLS checks in the private-service runbook when
application-level private acceptance is needed. A live backup image does not prove
a new backup ran; scheduled backup and restore evidence remain separate.

## Failure and recovery

The concurrency group never automatically cancels an in-flight rollout. Polling,
requests, each deploy and the whole rollout are bounded. A platform timeout can
leave a deploy running: a failed workflow is not proof of cancellation or rollback.
`delivery-receipts` artifacts include exact source/image/platform, prestate hashes,
exclusive mutation intents, returned deploy IDs and completed roles. No raw
provider errors, response bodies, environment or file values are uploaded.

There is no automatic mutation retry or rollback. An unknown PATCH/POST outcome
stops immediately; inspect the saved intent and Render's current service/deploy
readback before authorizing recovery. Do not blindly re-run a failed workflow.
When the exact digest and new names are already live on all five roles and the
database already has its new display name, the helper performs read-only
verification. If only the database display name remains old, its guarded name-only
step can complete without redeploying services. A partially deployed requested digest is refused.
An explicit reviewed recovery must happen through GitHub, never a local deploy;
a new corrected merge can then run the same guarded pipeline. Retain all deployed
image digests in both repositories for rollback; deleting registry images can break Render restarts and
future cron runs.

Implementation and offline mocks do not prove GitHub secret setup, hosted workflow
execution, native deployment, private readiness, restore coverage or activation.
Record those distinct results in Linear, with the GitHub run and Render deploy IDs.

References: [Render deploy lifecycle](https://render.com/docs/deploys),
[image-backed services](https://render.com/docs/deploying-an-image),
[health-check limits](https://render.com/docs/health-checks),
[service update API](https://api-docs.render.com/reference/update-service),
[deploy API](https://api-docs.render.com/reference/create-deploy),
[API credential scope](https://render.com/docs/api).

Render cron deployment responses can return an empty `image.ref`. For the backup role only, delivery binds the configured image digest through the service response and still requires the exact resolved platform digest before accepting a live deployment. Other roles and nonempty conflicting references remain strict.

Repository preflight uses Docker's [short-lived token API](https://docs.docker.com/reference/api/hub/latest/operations/AuthCreateAccessToken/),
[repository read API](https://docs.docker.com/reference/api/hub/latest/operations/GetRepository/)
and [private repository creation API](https://docs.docker.com/reference/api/hub/latest/operations/CreateRepository/).
Docker Hub repositories [cannot be renamed](https://docs.docker.com/docker-hub/repos/create/).
PostgreSQL display names use Render's [update API](https://api-docs.render.com/reference/update-postgres).
