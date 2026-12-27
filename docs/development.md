# Development guidance

The [README](../README.md) describes setup, supported tool versions and workspace
responsibilities. Use the pinned versions in manifests and CI, install with
`bun install --frozen-lockfile`, and consult the installed framework's
version-matched documentation before changing framework APIs. Next.js includes
its guides in `apps/web/node_modules/next/dist/docs/`.

## Architecture and operational boundaries

- The storefront uses the generated `@aggro/api` client. Its only user-managed
  environment variables are `NEXT_PUBLIC_NETWORK` and `NEXT_PUBLIC_API_URL`.
  Database, provider and signing credentials remain in their backend roles.
  The canonical storefront origin is versioned in `apps/web/src/lib/site.ts`.
- The Render runtime defines the public API, private broker/indexing runtime,
  private fee authorizer and backup cron from the shared image.
  PostgreSQL owns durable state; scoped AWS services provide KMS and S3.
  Follow [Render runtime operations](render-runtime.md), the
  [database baseline](render-database-baseline.md),
  [backup/recovery runbook](render-backups.md) and
  [storefront deployment](deploy.md) for changes to those boundaries.
- Browser transaction construction lazy-loads Evolution's public builder.
  Go validates the actual unsigned CBOR, current inputs, body hash and exact
  confirmation amounts before CIP-30 signing. Submission accepts key witnesses,
  rechecks availability and expiry, and preserves the reviewed body. Contract
  identity comes from the approved immutable release; see the
  [contract release workflow](../packages/contracts/README.md).
- Release installation, provider readiness, signing authority and trading
  activation are separate gates. `MARKET_IS_LIVE` defaults off independently
  in affected processes. Preserve the typed denial through retries and recovery;
  see [market activation](market-activation.md). Passive checks and local
  fixtures do not prove live settlement, production recovery or activation.

## Tracing a change

Before editing, identify the requested behavior, affected entry points, shared
contracts, meaningful states and the evidence needed to verify them. Inspect
callers and consumers of changed types, selectors, API fields and serialized
data, including sibling views and feature flags. Keep scope limited to the
request and its dependencies; preserve unrelated work.

For storefront changes, trace the route through data fetching, server/client
components, shared primitives, state transitions and action/API boundaries.
Check relevant home, collection, asset, wallet, search, header and dialog views,
including list/carousel modes, filters, chain, theme and wallet states. Preserve
loading, empty, error, disabled, pending, rejected and confirmed behavior.
Use the shared [storefront design and interaction reference](storefront-design.md).

For indexing changes, follow the producer, durable payload, claim token,
lease renewal/expiry, provider decoding, atomic writes, receipt, cursor handoff,
retry/failure state and API consumers. Verify duplicate delivery, crashes and
stale claims/epochs. Keep unsupported immutable outputs distinct from provider
outages; missing coverage must not advance progress. Prefer documented repair
and resync paths over resetting collected progress. Current stability, scheduling,
concurrency and recovery rules live in [indexing pipelines](indexer-pipelines.md),
[continuous workers](continuous-worker.md) and [indexer recovery](indexer-recovery.md).

## Wallet identity and transaction eligibility

Cardano is the only live chain. CIP-30 signs Cardano transactions; reserved
layers need their own connector, indexer and transaction ports before becoming
live. URL chain, entity chain and wallet network must agree. Never silently
route an unsupported chain through Cardano signing. See [chain boundaries and
the capability checklist](cross-chain.md).

The address helpers are implemented in `packages/tx/src/address.ts` and
re-exported by `apps/web/src/lib/cardano-address.ts`. Keep these predicates
distinct:

| Predicate | Meaning | Use |
| --- | --- | --- |
| `controlsPayment` | Controlled payment credential in the connected set | Payment-authorized spending actions |
| `identitySameAccount` | Controlled payment credential or shared stake identity | Account grouping and self-buy/self-offer prevention |
| `ownsWalletPage` | Controlled payment credential, or the connected account's stake page | Wallet-page owner presentation |

A same-stake sibling without a controlled payment credential may share account
presentation without granting payment spending authority. Enterprise addresses
have no stake credential. Do not invent unused HD children or treat a stake
address as a payment address. Use the bounded addresses returned by the wallet
connector. Tests using `MockWalletSession` must provide `addresses` and any
required `stakeAddress`; a change address alone does not model the full account.

Wallet pages are public reads. Group indexed listings using the seller identity,
not the venue script address. Current-holder lookup is an API read and is
distinct from indexed seller data; see the [catalogue API](catalogue-api.md).
Button eligibility must preserve the difference between a wallet-held NFT and
an escrowed listing. Test connected payments, same-stake siblings, enterprise
addresses, stake-page routes, disconnects and malformed/unavailable addresses.

New listings and asset/collection offers use Aggro Ask/Bid. Foreign spending
requires the exact admitted deployment profile and supported live order form;
a venue badge or indexing support grants no transaction capability. Use the
[current venue capability matrix](third-party-venues.md#current-capability-matrix)
and per-order gates rather than assuming venue-wide support. Preserve native
asset quantity, NFT eligibility, exact economic amounts and original serialized
bytes through builders, Go validation and contracts. Test quantities zero, one
and greater than one where relevant; quantity alone does not establish a
foreign order's NFT classification.

## Verification

Start with the closest behavior tests, then run the affected package's lint,
type checks and build. Use meaningful regression coverage for new behavior,
boundary conditions and failures. Run broader checks when a shared contract or
risk warrants them. The [CI reference](ci.md) describes required jobs and their
path selection; hosted checks and local checks are separate evidence.

The `.husky/pre-push` hook runs `bun run lint` on every push. It runs
`bun run --cwd apps/web build` only when the pushed commits touch `apps/web/`,
`packages/`, `patches/`, root `package.json`, `bun.lock`,
`bunfig.toml`, `.npmrc`, root `tsconfig*.json`, `turbo.json` or the Node
version files. `scripts/pre-push-needs-web-build.mjs` reads git's pre-push ref
list; a new branch is compared with its merge-base with `origin/main`. If the
range cannot be determined (unknown remote commit, no `origin/main`, deleted
ref, helper failure) the hook builds. Test it with
`node --test scripts/pre-push-needs-web-build.test.mjs`.

Common commands from the repository root:

| Surface | Checks |
| --- | --- |
| Storefront and shared TypeScript | `bun run lint`, `bun run typecheck`, `bun run test:unit`, `bun run build` |
| Generated public API | `bun run api:generate`, then inspect generated drift |
| Browser/Go and release integration | `bun run test:integration` (requires Go and Aiken) |
| Contracts and browser compatibility | `bun run contracts:check`, `bun run contracts:parity`; rebuild and inspect blueprint drift for contract changes |
| Backend | `go -C backend test -race ./...` |
| Browser fixtures | `bun run test:e2e`; `PLAYWRIGHT_PUBLIC_RUNTIME=production bun run test:e2e` uses the production runtime |
| Real Go API browser fixtures | `bun run test:e2e:go` with its guarded local database fixture |

`bun run typecheck` generates Next route types before checking the storefront.
`bun run test` includes both unit and integration suites. Database integration
checks require `TEST_DATABASE_URL` pointing at an isolated loopback database
named `aggro_go_ci`; tests reset fixture schemas and skip without the variable.
Skipped database tests are a verification gap. Fresh PostgreSQL 18 role,
backup/restore and baseline qualification follows its
[separate documented path](render-database-baseline.md), not a production database.

For visible changes, inspect rendered behavior at narrow, medium and wide
widths and around changed breakpoints. Check clipping, horizontal overflow,
keyboard access, focus, accessible names, console/runtime errors and relevant
themes. If browser QA is unavailable, report that gap and use the strongest
feasible automated checks. API/data changes need request, persistence and
response verification. Transaction QA uses synthetic fixtures or mocked wallets,
including rejection and eligibility paths; production signatures require
separate explicit authorization.

## Review and evidence

After implementation, compare the original request against behavior and test
results, then review the complete intended diff, including relevant committed,
staged, unstaged and untracked changes. Look for boundary errors, stale state,
races, duplicate implementations, obsolete copy and mismatched UI/server rules.
Use configured bug-detection checks where applicable. Review trust boundaries,
validation, permissions, secrets and data exposure when touching authentication,
wallets, payments, storage, SQL, networks or untrusted rendering; run relevant
security/dependency checks when warranted. Do not claim a broad audit from a
scoped review.

Keep technical references accurate when behavior changes. Record work history,
decisions, audit evidence, blockers and actual commit/PR links in GitHub Issues in this
repository, reusing existing issues and project issues. Mark work complete
only when its acceptance criteria are met. Report checks actually run, the
revision/environment they cover and any failed, skipped or unavailable gate.
Local implementation, testing, deployment and deployment verification remain
distinct claims.
