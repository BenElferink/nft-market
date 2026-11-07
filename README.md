# Aggro

Cardano NFT storefront at `aggro.pro`. Next.js renders on Vercel. The replacement backend uses one private immutable Docker Hub image on Render for four continuous roles: public API, private provider broker and indexing runtime, private fee authorizer, and authenticated operator console. A separate daily backup cron uses the same image. PostgreSQL 18 owns durable state; AWS supplies scoped KMS signing and versioned S3 storage. See [Render runtime and release operations](docs/render-runtime.md). Source and local qualification do not establish deployment or live readiness. Wallet transaction construction uses Evolution's public `makeTxBuilder` API in the browser, loaded when a transaction starts. CIP-30 signing stays in the wallet.

Vercel needs exactly two user-managed variables:

```dotenv
NEXT_PUBLIC_NETWORK=mainnet
NEXT_PUBLIC_API_URL=https://api.aggro.pro
```

The canonical storefront origin is versioned in `apps/web/src/lib/site.ts`. Request-time API outages render unavailable states; the production build can run without a reachable API. Public SSR feeds share a five-second hard cache; expiry propagates API failures instead of retaining stale success indefinitely. Collection reads retain their explicit cache, while wallet/transaction-sensitive reads stay live. Provider credentials belong only to the private broker; PostgreSQL/TLS and scoped AWS settings belong to their respective backend roles. REST wire contracts are generated from `backend/openapi.json` with `pnpm api:generate`.

The homepage combines a top-ten sold-asset carousel, a collection volume leaderboard, and a historical activity card grid. Rankings share a timeframe; activity loads older events as the page scrolls. See the [activity API reference](docs/activity-api.md) for pagination and deployment order, and [NFT catalogue rules](docs/catalogue-api.md) for naming, supply filtering, metadata and owner reads.

On catalog and collection pages, collection discovery, assets and offers use continuous virtual scrolling. The first bounded batch is server rendered; approaching its end fetches another batch, while only visible rows plus overscan mount in the DOM. Search, policy/venue/trait filters and sorting run in PostgreSQL before batching, so unloaded matches remain discoverable. Changing criteria resets that list and cancels obsolete requests. Failed reads show Retry and do not become empty results. Asset trait options describe the whole collection; offer depth labels incomplete totals as loaded offers until all matching offers arrive. Legacy `after`/`limit` and desk `limit`/`offset` API reads remain supported, but storefront routes no longer use page-navigation buttons. Deploy the matching Go API before promoting the storefront because infinite browsing uses the added query fields and continuation metadata in OpenAPI.

All collections, collection assets and wallet assets share a full dynamic-viewport card grid, capped at 80rem on very tall displays; its height stays independent of the section position and footer. Homepage activity uses normal page scrolling.

Aggro list, unlist, buy, offer, update-price, cancel, accept and reject use the frozen Ask/Bid/registry release. Go checks the actual unsigned transaction, current chain inputs and exact confirmation amounts before wallet signing, then verifies key witnesses and rechecks availability before submitting. Third-party actions follow the [current venue capability matrix, protocol limits and live settlement checks](docs/third-party-venues.md#current-capability-matrix). Tokhun and Crashr remain disabled; unknown deployments and unsupported order forms fail closed. All new listings and offers use Aggro. External listings and catalog indexing can run before an Aggro release exists; trading remains unavailable until the immutable release and separate operator activation gates pass. `MARKET_IS_LIVE` defaults off independently at the API, authorizer and broker.

Quantity 1 is eligible for NFT offers; larger quantities are tokens and zero is burned. NFT eligibility excludes CIP-68 labels 100, 333 and 444 in the catalog, builders, Go and contracts. Collection and asset offers remain supported. Indexed Aggro offers require the approved Bid script, an inline datum and exact ADA-only escrow; invalid outputs are rejected rather than counted as liquidity. Builders, Go and Aiken preserve exact payout tags, royalties, minimum UTxO, collateral and finite validity. [Wallet fee loyalty and holder benefits](docs/service-fees.md) use verified activity, bounded NFT evidence and private fee authorization, including exact zero-fee transactions.

The [operator console](docs/console.md) serves its React/Vite assets and authenticated Go API from the shared Render image. The broker collects bounded SQL observations through its separately capped pool; the console has a restricted login and no platform management or trading activation controls.

## Workspace

| Path | Responsibility |
| --- | --- |
| `apps/console` | Same-origin operator UI served by the isolated Go console |
| `apps/web` | Next.js SSR/SEO, catalog UI, wallet connection and signing |
| `backend` | Go REST API, indexing, persistence, queues, media and transaction validation |
| `packages/api` | Generated OpenAPI TypeScript contracts/client |
| `packages/types` | Shared presentation/domain helpers and generated wire aliases |
| `packages/tx` | Browser Evolution provider, builders and immutable release verification |
| `packages/contracts` | Aiken Ask, Bid and registry validators and release manifests |
| `deploy/render` | Shared image entrypoint for the Render roles and backup command |
| `backend/baseline` | Fresh PostgreSQL 18 schemas, restricted roles and admission checks |

## Development and verification

Use Node 24.21.0 or a later Node 24 release, pnpm 10.17.1, Go 1.27.3, Aiken 1.1.23 and Docker with Buildx. Copy `.env.example` to the storefront env file. Use the [Render runtime runbook](docs/render-runtime.md) for backend role configuration and [fresh database baseline](docs/render-database-baseline.md) for local PostgreSQL 18 qualification.

```bash
pnpm install --frozen-lockfile
pnpm api:generate
pnpm lint
pnpm typecheck
pnpm test             # test:unit + test:integration (the latter needs Go and Aiken)
pnpm contracts:check
pnpm contracts:parity
go -C backend test -race ./...
pnpm build
pnpm dev
```

Fresh PostgreSQL 18 regression tests require `TEST_DATABASE_URL` pointing at an isolated loopback database named `aggro_go_ci`; they reset that test schema and refuse non-test destinations. Without it, database integration tests skip and do not establish live SQL correctness. `pnpm test:e2e` builds and runs the complete design, theme, market and public-API Chromium suite against a production storefront and captured API fixtures, including narrow, medium and wide widths; it is separate from native Render deployment verification.

The fresh PostgreSQL 18 path is separate: `scripts/qualify-render-baseline.py`
uses supplied PG18 server/client binaries and Go to create disposable databases,
exercise restricted-login callers and real backup/restore with synthetic object storage,
and record cleanup. See the [local qualification commands](docs/render-database-baseline.md).
Its receipt deliberately keeps `targetReady=false`; local SQL, object fixtures and
restore results do not prove native Render/AWS recovery or complete chain coverage.

With the legacy `aggro_go_ci` fixture database and Go available, `pnpm test:e2e:go` runs the storefront against the real Go public handlers and PostgreSQL persistence/projections at those three widths. It covers catalog, collection, asset and wallet reads, disabled trading, keyboard interaction and controlled API outages. The opt-in Go test harness binds only loopback and mocks chain queries; its fixture/control routes are absent from the production executable. These tests do not sign transactions or establish mainnet settlement.

`pnpm typecheck` generates Next route types (`next typegen`) before checking the storefront, so it works on a fresh clone. `pnpm test:unit` runs every Vitest suite except `*.integration.test.ts`; `pnpm test:integration` runs only those, which shell out to `go test` and the Aiken CLI.

CI is split by concern under `.github/workflows`, each triggered only by the paths it covers. See [CI operation and caching](docs/ci.md) for job selection, build reuse, cache behavior and manual verification. Jobs use `ubuntu-24.04`; action releases are pinned by commit and use Node 24 internally, and workspace commands use the Node 24 engine declared in `package.json`. Review runner-image changes explicitly and resolve new action pins from their official release tags:

| Workflow | Runs |
| --- | --- |
| `contracts.yml` | `aiken check`, blueprint drift against a fresh `aiken build`, `pnpm contracts:parity` |
| `backend.yml` | Module/gofmt/build checks; fresh PG18 race regressions; separate baseline, restricted-role/object/backup flows; isolated Adder/Dingo compatibility |
| `docker.yml` | Compile-only amd64/arm64 build of the shared `render-runtime` image; no push |
| `console.yml` | Console API codegen, typecheck, unit/build checks and fresh Go/PG18 browser coverage; fresh-role checks run in `backend.yml` |
| `storefront.yml` | API codegen drift, no-Mesh check, lint, typecheck, `test:unit`, production build and CSP/outage smoke tests with the two variables, `test:e2e` |
| `integration.yml` | `test:integration` (browser builder → Go validator, release CLI → Aiken) and `test:e2e:go` |
| `deploy-tools.yml` | Render Blueprint/entrypoint and qualification-helper checks |
| `dependency-audit.yml` | Production and tooling audits on dependency changes and daily, with [no advisory exceptions](docs/dependency-advisories.md) |

Dependency caches are optional accelerators: frozen installs, compilation and all verification still run after a cache miss. Docker jobs restore the shared GitHub Actions cache, but export it only on default-branch pushes to avoid accumulating PR-scoped build layers. Cache-service quota warnings belong to GitHub, separately from hosting and registry billing; inspect the run logs and repository **Actions → Caches** before treating them as test failures or changing capacity. A successful cold-cache fallback establishes that check's result, not account quota recovery.

For disposable tests, `docker compose -f deploy/docker-compose.yml up -d` provides PostgreSQL 18 with the isolated `aggro_go_ci` database (`aggro_ci` / `ci-only`, loopback port 5432). Tests reset its named schemas. This fixture is not a supported local production runtime. Use the separate fresh-PG18 qualification path for restricted-login and backup acceptance. The storefront reads the API even locally and has no seed-catalog database fallback.

See [storefront deployment](docs/deploy.md), [Render operations](docs/render-runtime.md), [indexing](docs/indexer-pipelines.md) and [contract release workflow](packages/contracts/README.md).

Work knowledge, current tasks, audit evidence and progress records live in the **Aggro (NFT Market)** Linear team; use its [project directory](https://linear.app/yulegent/document/aggro-project-directory-and-organization-record-5530c931d106) to find focused feature projects. The [engineering handoff and evidence index](https://linear.app/yulegent/document/engineering-handoff-and-evidence-index-284651b93400) links current work and the archived audit/checklist records. Keep source, tests, architecture/API/contract reference and deployment runbooks in this repository; record work tracking and handoffs in Linear.
