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

## Database-backed transaction integration

The browser transaction job has its own PostgreSQL 16 service and supplies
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
cache for each workload (`backend-race`, `transactions`, `api-race`), runner OS,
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
against the real Go handlers and an isolated PostgreSQL 16 database. Console source and workspace dependency changes
also select the `admin-console` Docker build. The existing backend race and
PostgreSQL workflow covers the console Go packages and embedded migrations.
Publication and live console rollout remain explicit operator commands.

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

Chromium jobs install only Playwright's headless shell and its system dependencies.
Browser and Go/API reports are retained on failure. Fixture and unavailable-API
production builds use different public API origins and must not share build output.

`pnpm test:e2e:go` retains the real Go/PostgreSQL harness and its race instrumentation.
The fixture suite and Go harness remain separate acceptance surfaces; local
fixtures do not establish live deployment or mainnet transaction correctness.
