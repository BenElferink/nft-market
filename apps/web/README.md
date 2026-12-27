# Aggro storefront

Next.js on Vercel renders catalog, listings, offers, activity, collections, search, favorites/cart and wallet desks from the generated Go REST client. Keep only `NEXT_PUBLIC_NETWORK=mainnet` and `NEXT_PUBLIC_API_URL=https://api.aggro.pro`. There are no local business API handlers or database/provider credentials in the storefront.

The homepage preserves the hero and presents three discovery areas: a manual
top-ten sold-asset carousel, a top-ten collection volume leaderboard, and a
historical activity card grid. One 24h/7d/30d/90d selector controls both rankings;
the shared chain filter also scopes activity. Rankings contain at most ten
entries after chain filtering. Activity remains all-time, supports venue
filtering, and includes listings, unlistings, price changes, sales, and every
offer state. Cards link to assets or collections and never imply that a past
listing can still be purchased. They show exact event amounts independently of
current asks.

Activity uses `GET /activity/page` in batches of 36 with timestamp/ID keyset
continuation. Scrolling loads the next batch; Load more remains available for
keyboard access. Filter changes cancel stale requests, failed appends preserve
loaded cards, and Retry repeats the failed request. See the
[activity API reference](../../docs/activity-api.md) for cursor semantics and
deployment order. `/collections` shares the same fixed top-ten volume
leaderboard, with its own chain/timeframe filter drawer and no view toggle.
The all-collections browser and activity drawer retain their existing presentation.

Evolution transaction construction is lazy-loaded in the browser. Go validates actual CBOR/current inputs before CIP-30 signing and verifies witnesses before provider submission. The `/discounts` page shows the loyalty fee ladder (before holder discounts) to guests and, once connected and verified, stable/pending loyalty progress. Open it from the menu or footer "Fee benefits" link or from transaction review; public wallet desks do not show this breakdown. Optional CIP-30 identity proofs stay in memory, bound to the wallet and network. Transaction reviews fetch a server fee quote before building; the reviewed quote travels through validation and submission. Unsupported proof wallets can use base fees. Holder pricing shows the original loyalty price, applied deduction, and final fee. Wallet discovery is bounded, coalesced and refreshed after exact-hash ledger confirmation; failures require retry or explicit holder opt-out and never silently discard a previously selected benefit. Discovery never opens a signing prompt; payment-control proofs require the explicit Verify action and remain bound to a valid wallet session. Expired proofs require reverification or an explicit choice to use base fees; this clears only the session proof and preserves earned history. See [service fees](../../docs/service-fees.md).

Holder savings require a verified stake identity, including when a linked enterprise address holds the NFT. Payment-only identities keep their loyalty fees and progress without holder discovery or proof prompts.

Registry operations are available at `/operator/registry`; collection settings use owner-signed CMS proofs. Aggro trading is unavailable until the immutable mainnet release is initialized. Third-party actions require an approved script profile and verified live terms; unverified versions and order forms stay disabled. New listings and offers always use Aggro. See [venue protocols](../../docs/third-party-venues.md).

From the repository root use `bun run dev`, `bun run lint`, `bun run typecheck`, `bun run test`, `bun run build` and `bun run test:e2e`. See [deployment](../../docs/deploy.md) and [Render operations](../../docs/render-runtime.md). Production builds do not require a reachable API; runtime errors render unavailable states.
`bun run test:e2e` starts the local Next.js development server by default;
`PLAYWRIGHT_PUBLIC_RUNTIME=production bun run test:e2e` builds with webpack and
runs the same fixture browser suite against `next start`, as CI does.

NFT images use native browser loading through the public API. The API uses
public Pinata only, without credentials; final failures show local stock artwork.
See [media delivery](../../docs/media-delivery.md) for behavior and verification.
The storefront needs only its API URL and network.

Collection asset discovery keeps search (`q`), sort, direction (`dir`), venue and
selected traits in that collection's URL. Browser Back/Forward and refresh
restore these controls. Edits update the controlled fields from the URL
synchronously, even while the router's search-parameter update is deferred.
Editing them replaces the current history entry so
typing does not create a trail of entries. Clear resets search and filters
together. Another collection's ordinary link starts with defaults. Unknown or
malformed URL values are ignored; unavailable restored traits remain selected
with a clearable notice instead of silently broadening the results. Attribute
selections that exceed API or shareable-URL limits retain the current filters
and show an explanation. Prices and pagination are fetched through the existing
API rather than restored from the URL. This uses no local storage, wallet
identity, saved-search library or browsing-history collection. Restoration needs
only the current URL and does not promise persistence after a private window
closes.

See [storefront design and interaction](../../docs/storefront-design.md) for shared
visual tokens, keyboard controls, reduced-motion behavior, and the isolated local
UI QA harness.

### Read-only wallet/fee browser fixture

`bunx playwright test --config playwright.readonly-wallet.config.ts` runs a
production-built disposable storefront against the real Go public API handlers
and a disposable PostgreSQL18 fixture. Set `TEST_DATABASE_URL` to an explicitly
local `aggro_go_ci` database as required by `backend/internal/testdb`; the harness
resets only that test database. It requires the repository's pinned Node and Go
versions. The separate test directory is never collected by the ordinary browser
suite and has no environment-dependent skips.

Only the copied app receives a synthetic wallet. The production trading status
provider, false activation flags and null release remain intact. A test-only
private fee responder returns bounded named summary scenarios; it does **not**
verify a cryptographic login, compute SQL loyalty, resolve holder evidence, or
call KMS/provider services. Its `syntheticSession` and
`cryptographicLoginVerified=false` receipt makes that boundary explicit. All
proof, quote, chain, transaction and registry requests fail closed and are
counted; browser cases require zero attempted signing/submission calls.

Coverage includes guest isolation, base/payment-only and synthetic holder prices,
loading/error/invalid-session recovery, late-response cancellation, wallet/network
changes, disabled acquisition, keyboard access, both themes and three widths.
Existing loyalty identity/holder, private transport and activation tests own the
real handler/cryptographic rules. These local browser results are not deployment,
real-wallet authentication, private KMS, settlement or stable-credit evidence.
