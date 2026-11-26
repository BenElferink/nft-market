# Storefront release and cutover

Next.js stays on Vercel. All catalog reads, owner writes, uploads, chain queries, validation, evaluation and submission use the Go API. Configure only:

```dotenv
NEXT_PUBLIC_NETWORK=mainnet
NEXT_PUBLIC_API_URL=https://api.aggro.pro
```

SSR/SEO use the canonical origin versioned in `apps/web/src/lib/site.ts`. Backend fetches execute at request time, with deadlines and the [single hard-expiry anonymous HTTP cache policy](public-read-cache.md). Builds succeed with the API unavailable; runtime outages display unavailable states rather than a fabricated catalog. Static stock artwork is served from `apps/web/public/art`.

[NFT media delivery](media-delivery.md) uses direct browser requests, native lazy
loading and eager detail artwork. Image errors show local stock artwork. No
optimizer, extra media variables, account or NFT image storage is required.

`/sitemap.xml` is a request-time sitemap index backed by Go's `/sitemap/ranges`
and `/sitemap/page`. It includes eligible catalog NFTs, uncataloged active NFTs
and nonempty collections, beyond the recent market feed. Pages use ordered key
ranges (5,000 entries when the index is generated), so deleting a boundary row
does not skip the next page. Each page permits growth up to 50,000 URLs, then
returns a retryable failure; a page whose backend read fails also returns 503
rather than a successful truncated sitemap. The API serves ranges from a
background-refreshed cache, and the index always lists the static page
(`/sitemap-page.xml?static=1`, no API read): when `/sitemap/ranges` has no ranges
to give, the index is the static page alone with status 200. URLs use the
versioned canonical origin. No API request is required during the production build.

## Vercel runtime

Use `apps/web` as the Vercel project Root Directory and `24.x` as its Node.js
Version. Keep `apps/web/package.json` and the workspace-root `package.json` on
the same bounded Node engine range (`>=24.21.0 <25`). Vercel reads the app
manifest and its engine overrides the project setting; the workspace-root
constraint alone does not select the storefront runtime. Vercel manages minor
and patch updates within the selected major; local and CI tools may receive
these updates before Vercel, so verify the executed version satisfies the range.

Keep the repository-root pnpm lockfile, pinned package manager and access to
workspace source outside `apps/web`. The source-only delivery policy wraps the
normal frozen pnpm install and storefront build with admission checks; preserve
those guards when changing project commands. After a runtime change, verify a
fresh preview's exact source commit, executed Node
version in build logs (the storefront build prints `node --version`), and deployed
function runtime metadata.
Changing the project setting affects new deployments; preview verification does
not rebuild or verify the currently serving production deployment.

## Git deployment gate

`apps/web/vercel.json` disables automatic deployments from `main`. Merging a PR
therefore does not authorize or publish a production storefront. Enable previews
only for explicitly approved PR branches, using a branch-specific
`git.deploymentEnabled` rule. Preview verification does not initialize a release
or activate the backend. Keep deployment protection in place. An operator must
explicitly review the production deployment gate and
release order before changing the `main` rule or deploying/promoting production.

For backend source delivery, the
[source-only Vercel policy](ci.md#source-only-vercel-delivery) can start a native
ignored-build evaluation on an explicitly declared branch. Independent guards
prevent that mode from installing or building an application. Keep the normal
preview workflow for changes to storefront inputs; an ignored-build status is not
a preview or production deployment verification.

For backend release, use [Render runtime and release operations](render-runtime.md): one private immutable image, three continuous roles and a separate backup cron against the fresh PostgreSQL 18 baseline. Source checks and local qualification are not a deployment claim.

## Release order

1. Follow [Render setup](render-runtime.md): fresh private PostgreSQL 18 baseline, restricted role admission, native PITR and independent S3 backup/restore qualification, and external/mainnet coverage rebuild. Confirm API health, response contracts, HTTPS and canonical/preview origin admission, including rejected-origin checks.
2. Freeze the operator-controlled mainnet [contract release](../packages/contracts/README.md), install that public manifest on the appropriate Render roles and version the same manifest before building the storefront. Keep `MARKET_IS_LIVE=false` independently at the API, broker and authorizer until the separate operator activation gate; a valid key, release or initialized registry does not activate trading. The seed outref is a public one-shot script parameter, not a repeating environment variable.
3. Run Go race and real PostgreSQL tests, decoder/query parity, browser construction→Go validation→mocked signing→submission, existing Aiken regressions, Render role/Blueprint/entrypoint tests and both image architectures. Verify signed-write tampering, stale ownership, invalid CBOR/witnesses, network mismatch, rate limits and private media permissions.
4. Run lint, typechecks, generated-contract drift checks and the storefront production build using only the two variables. Exercise all flows at 320/768/1440 widths, keyboard navigation, loading/empty/error states and API outages. Captured API browser fixtures are useful regression evidence but do not replace the deployed Go API pass.
5. Complete independent source review and the applicable authentication, authorization, transaction, persistence and deployment checks. Resolve in-scope findings and rerun affected checks. Preserve required reviews and hosted checks.
6. Have the operator review concrete unsigned mainnet transactions, sign any agreed lifecycle smoke checks in their wallet and inspect confirmed ledger outputs and indexed reconciliation. Evaluation alone does not prove ledger settlement. Third-party actions additionally require the reviewed per-script capability gates and exact supported order forms in the [venue reference](third-party-venues.md); unverified actions stay disabled. New listings and offers target Aggro.
7. After cutover validation, remove obsolete variables from the linked Vercel project and local storefront examples: database/TLS/pool settings, Kupo/Ogmios, Blockfrost, registry seeds, media origin, site-origin and quote overrides. Provider credentials remain confined to the broker; give other roles only their own database, mTLS and scoped AWS configuration. Deploy the storefront once after the gates pass.

Do not publish a storefront claiming active trading before the operator release and audit gates. No permanent testnet environment is required; private synthetic UTxOs are confined to test providers and are rejected by the public API.

## Browser signing boundary

The builder lazily loads Evolution through public Promise/Effect provider interfaces over the Go API. It verifies the versioned release and live protocol/network context, then constructs unsigned CBOR with exact tagged payouts, service fees, minimum UTxO, collateral and finite validity. The private Go fee authorizer resolves current ledger inputs, checks the actual transaction against intent and holder retention, evaluates it and returns the body hash plus confirmation amounts. The browser compares those before CIP-30 `signTx`.

Fee-paying market and registry operations require a five-minute server quote
before final review. On Render, the fresh baseline supplies the loyalty schema
and restricted grants; activate an explicit program at an authenticated stable history point before enabling trading. The
API database role needs the baseline's restricted read grant on `chain_history_cursor`.
See [service fees and loyalty](service-fees.md) for rates, ownership proofs,
immutable activation, rollback/replay and the separate operator trading gate.

Submission sends the original unsigned CBOR and wallet witnesses to Go. Go accepts key signatures only, verifies signatures and required keys, revalidates freshness/expiry and submits without changing the body. Neither Vercel nor the wallet's `submitTx` is the submission provider. Shared wallet latches prevent simultaneous signing attempts.

`/operator/registry` supports initialization, sorted publication, owner royalty/metadata updates, transfer and claim. It first displays the operation, unsigned CBOR, body hash and fees; the operator explicitly opens wallet review. Collection CMS remains a separate signed off-chain write with current on-chain ownership, revision checking and replay rejection. Uploaded bytes are immutable private versioned S3 objects, with approved version/checksum metadata in PostgreSQL and restrictive `/media/{id}` responses.

## Verification before enabling trading

Keep each canonical release null until the operator approves its immutable
manifest. Freezing that pin permits rebuilding its consumers; runtime manifest
installation, registry initialization, signing and trading activation remain
separate operator gates. Keep `MARKET_IS_LIVE=false` during pin preparation,
rebuilds and runtime installation. Require exact-source security
coverage, compatible schema/images, verified backup restoration and HTTPS, and
operator-reviewed wallet lifecycle and owner-authorized write checks. Local
fixtures and unsigned evaluation do not prove ledger settlement. Review and test
evidence applies to its recorded revision; retain subsequent remediation and verification evidence separately.

Current findings, verification results, audit archives and operator-deferred work
are tracked in GitHub Issues in this repository; the archived [project directory](https://github.com/BenElferink/linear-archive/blob/main/export/documents/5530c931d106.md)
and [engineering handoff index](https://github.com/BenElferink/linear-archive/blob/main/export/documents/284651b93400.md) locate older records.
Mainnet Launch Readiness (#199)
owns cross-feature release acceptance and the separate operator activation gate.
These runbook requirements do not authorize seed funding, initialization,
signing/submission or trading enablement.

Holder pricing requires the coordinated immutable `holder-v1` release and [private authorizer setup](fee-authorizer.md). The fresh baseline separates private fee records from public API permissions; do not deploy the API without its private authorizer dependency. Historical off-chain credits and pending transactions are not restored or resubmitted by the rebuild. Zero fees omit the service output; one ADA is exact at the enterprise treasury address. Production activation remains a separate operator action.
