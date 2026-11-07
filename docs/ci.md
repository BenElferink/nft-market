# CI operation and caching

Workflows run on affected pull requests and pushes to `main`. A newer automatic
run cancels an older run of the same workflow, event and PR/branch. These workflows
verify source and do not publish or deploy releases. Explicit `workflow_dispatch`
runs are separate from automatic runs and from each other, so an operator's manual
verification is never canceled by a later push. Verification of the latest merged
code remains enabled; a passing PR is not substituted for a `main` run.

## Integration job selection

`integration.yml` uses `scripts/select-integration-jobs.mjs` to select its existing
transaction and Go browser jobs. PR selection compares the merge base with the PR
head; pushes compare their before/after revisions. Deletions and both sides of
renames count. The selector's focused tests run before selection.

- Frontend-only changes run Go browser coverage, without starting transaction CLI
  integration. New frontend `*.integration.test.ts` / `*.integration.test.tsx`
  files select transaction integration as well.
- Backend changes select transaction integration. Go browser coverage also runs
  for backend changes except `backend/cmd/**`: every current internal backend
  package is in the API test's dependency closure.
- Shared packages, scripts, dependency manifests, TypeScript/Vitest configuration
  and the shared setup actions select both jobs. Keep these dependencies current
  when adding new integration entry points.
- Manual runs always run both jobs. Missing revisions/history, malformed events,
  detection errors or a failed selector job run both jobs. Superseded canceled
  workflows do not start more work. A deliberately irrelevant job retains its
  existing check name with GitHub's skipped result.

Required check names are preserved. Do not remove post-merge verification or
rename a required check without verifying the repository's branch policy.

## Source-only Vercel delivery

The native `Vercel` status remains required. A backend or standalone console
change may use the declared source-only branch policy in
`scripts/vercel-source-only.mjs`. Its ignored-build command first runs the
focused Node policy tests, then verifies a frozen fingerprint of the complete
storefront inputs before requesting cancellation. The install fallback repeats
those tests before admission and dependency installation, so failed policy tests
cannot fall through into an application build.
The fingerprint covers cumulative changes, shared packages, root configuration,
registry/cache contracts and unknown paths; it does not rely on the previous
commit or shallow checkout history. Exclusions are `apps/console/**`, its
`backend/console.openapi.json` contract, `docs/**`, `deploy/**`, backend Go files,
historical flat `backend/migrations/*.sql` paths and the policy helper/test
themselves. That historical exclusion preserves the frozen tree fingerprint;
the removed migration runtime is not supported. New `backend/baseline` SQL stays
protected. `codex/render-backend-rebuild` has an explicit disabled deployment rule.
Normalization removes only the exact reviewed command overrides and declared
source-only branch entries; other Vercel configuration remains protected.

Each declared branch must have an explicit enabled Git deployment rule. That
permits Vercel to evaluate the ignored-build command and report its genuine
result. It is not preview approval: separate install and build guards reject
source-only branches even if cancellation fails or relevant inputs changed.
Missing Git context, a dirty checkout, a foreign repository, a changed `main`
gate or altered guard commands fail closed. Other valid branches retain the
normal frozen pnpm install and storefront build. Automatic `main` deployment
remains disabled.

Manual Vercel builds must also carry valid Git metadata for the exact clean
checkout and an enabled branch. Missing metadata or a configured false branch
is refused by the install/build guard. Keep local `pnpm` verification separate;
changing a production gate or adding a different trusted build context requires
its own reviewed operator change.

Before publishing a source-only branch, review its full diff, add its exact name
to the helper and Git deployment rules, and run:

```sh
node --test scripts/vercel-source-only.test.mjs
node scripts/vercel-source-only.mjs --fingerprint
```

Changing the frozen fingerprint requires review of the newly included storefront
inputs and genuine preview verification through the approved preview workflow.
Do not update it merely to clear a failed source-only check. A branch with
storefront changes must use that preview workflow instead.

Read back the current-head native Vercel status and required-check source before
merging. An ignored-build success means the declared storefront inputs are
unchanged; it does not prove backend/console tests or application deployment.
Those checks and review remain required for their affected scope. A canceled
Vercel record can retain a generated URL and terminal timestamps without a READY
application; verify its actual state and publication metadata separately.

## Fresh PostgreSQL 18 and Render image checks

`backend.yml` runs the backend race suite against the fresh PostgreSQL 18.4
baseline and a separate PostgreSQL 18.4 job for restricted Render identities.
The race job runs `go test -race -count=1 -p 1 -timeout=20m ./...` within a
45-minute job limit. All package tests remain enabled. Packages run serially
because their shared fresh-schema fixture lock otherwise consumes package
timeouts while other packages own the database; individual fixture and setup
bounds remain unchanged.
The new job installs matching PG18 dump/restore clients and creates separate
loopback `aggro_baseline_ci`, `aggro_backup_ci` and `aggro_object_ci` databases.
It runs the baseline's actual restricted-login callers, non-superuser owner
checks, console/broker observations, real snapshot dump/restore, immutable object,
archive/media and guarded API flows. The job sets each required test database
variable explicitly so these checks cannot silently skip. Role-changing suites
run sequentially. The isolated Adder and Dingo compatibility graphs remain
separate from the backend module.

For local fresh-schema and recovery qualification, use
`scripts/qualify-render-baseline.py` with verified PG18 server/client directories,
the pinned Go binary and a new output directory. The harness creates disposable
loopback databases and records checks and cleanup; it does not contact Render,
AWS or chain providers. See [database qualification](render-database-baseline.md)
and [backup qualification](render-backups.md). Ordinary package fixtures use `TEST_DATABASE_URL` with the isolated
`aggro_go_ci` database and install that same fresh baseline.

`docker.yml` builds the single `render-runtime` target for `linux/amd64` and
`linux/arm64`, including Go commands, the isolated Adder bridge, console assets
and PG18 backup clients. It does not push an image. Explicit publication uses a
private Docker Hub repository; all four continuous Render roles and the backup
cron consume the same reviewed immutable digest. `deploy-tools.yml` runs Render Blueprint boundary tests, entrypoint shell syntax
and qualification-helper compilation.

These are workflow definitions and local qualification procedures, not evidence
that hosted checks ran or a deployment succeeded. Preserve required checks and
GitHub billing controls. For native identity, TLS, provider, recovery and traffic
acceptance, follow [Render release operations](render-runtime.md).

## Database-backed transaction integration

The browser transaction job has its own PostgreSQL 18 service and supplies
`TEST_DATABASE_URL` for all seven loyalty/persistence cases: quoted list and offer,
quoted registry update, and the four holder publication combinations. The
storefront job has a separate service; the jobs never share a database. Both use
an isolated loopback database named `aggro_go_ci`, whose schemas fixtures reset.
The Go quoted-fixture advisory lock serializes schema resets across concurrent
Vitest files. Do not point these tests at a development or production database.

Run `TEST_DATABASE_URL=postgresql://USER:PASSWORD@127.0.0.1:PORT/aggro_go_ci pnpm test:integration`
locally with Go and Aiken available. Without a database, these seven cases may
skip only in an optional local run. `CI`, `GITHUB_ACTIONS=true`, or
`REQUIRE_TX_DATABASE=1` makes missing database configuration fail at test
collection; malformed or nonlocal targets always fail. An unavailable database
fails the actual fixture execution rather than skipping it. Keep the job's
required flag when changing runner environment configuration.

## Go caches

`.github/actions/setup-go` installs the toolchain declared in `backend/go.mod`.
Module downloads have a dependency-based cache. Compiler output has a separate
cache for each workload (including `backend-race`, `render-postgres18-race`,
`transactions`, `api-race` and isolated compatibility profiles), runner OS,
architecture and Go version. These caches are optional: restores may miss or fail
without changing verification requirements. Race tests still execute with
`-count=1`; compiler caching never substitutes a previously passed test result.

GitHub caches are immutable. Compiler keys therefore rotate once per UTC day,
with the latest compatible workload cache restored on a miss. This lets successful
runs refresh compiler output without publishing a new cache for every source
commit. Within one day, changed source still recompiles through Go's own content
validation. A successful cache hit is not proof that all required compiler output
was present. Check cache logs and actual compile times before claiming savings.

## Operator console

`console.yml` independently checks console API generation, TypeScript, unit tests
and the production Vite assets. Its separate browser job runs the console
against the real Go handlers and an isolated PostgreSQL 18 `aggro_console_ci` database. Console source and workspace dependency changes
also select the shared `render-runtime` Docker build. The backend race
job covers console Go packages on the fresh baseline; the restricted PG18 job
separately exercises restricted console sessions and broker SQL observations.
Publication and native Render console verification remain explicit release stages.

## Browser verification

The standalone `Production build (API unavailable)` job builds once and tests that
same output with the production CSP, hydration and unavailable-API scenarios. Its
`PLAYWRIGHT_PRODUCTION_SKIP_BUILD=1` tells production Playwright to start the output
already built in that job. Local `pnpm test:e2e:production` builds fresh by default;
set this variable only immediately after a matching `pnpm build` with the same
public configuration. A missing build fails `next start`.

The fixture suite builds and starts the production storefront instead of compiling
routes on demand through the dev server. It stays on one worker because media,
outage and pagination tests mutate a shared fixture. Large-catalog test setup
waits for the observable 100-row fixture after Next's collection cache revalidates;
it does not disable that cache or relax the expected row count.

Default discovery excludes only the named private-harness suites below. The
collection regression checks both the default CLI alias and each dedicated
configuration without starting servers. These suites are not covered by the
default fixture job; run their explicit configurations when their flows change:

| Suites | Explicit Playwright configuration / prerequisite |
| --- | --- |
| Foreign venues | `playwright.venues.config.ts`; Go and disposable PostgreSQL |
| Native venues and complete Value | `playwright.native-venues.config.ts`; isolated mock-wallet app |
| Composed venues | `playwright.composed-venues.config.ts`; isolated composition app |
| Staged venues | `playwright.staged-venues.config.ts`; isolated staged-operation app |
| Storefront experience | `playwright.storefront-qa.config.ts`; isolated storefront snapshot |
| Market reference | `scripts/storefront-qa/market-reference.config.mjs`; separately started snapshot from `scripts/storefront-qa/run.mjs` |

Run `pnpm exec playwright test --config <configuration>` for the named harness.
The holder-benefits spec still explicitly skips without `AGGRO_HOLDER_QA_URL`;
its connected app and `/__holder-qa` fixture are not provisioned by the default
job. Its presence in discovery is not connected-holder acceptance evidence.

The fixture CI job uses line output and an HTML report, stops after five failed
tests, and attempts artifact upload on failure or cancellation. This preserves
actionable failures instead of spending the whole job retrying incompatible
suites. A stopped run does not qualify its unrun cases.

Chromium jobs install only Playwright's headless shell and its system dependencies.
Browser and Go/API reports are retained on failure. Fixture and unavailable-API
production builds use different public API origins and must not share build output.

`pnpm test:e2e:go` retains the real Go/PostgreSQL harness and its race instrumentation.
The fixture suite and Go harness remain separate acceptance surfaces; local
fixtures do not establish live deployment or mainnet transaction correctness.
