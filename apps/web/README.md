# Aggro storefront

Next.js on Vercel renders catalog, listings, offers, activity, collections, search, favorites/cart and wallet desks from the generated Go REST client. Keep only `NEXT_PUBLIC_NETWORK=mainnet` and `NEXT_PUBLIC_API_URL=https://api.aggro.pro`. There are no local business API handlers or database/provider credentials in the storefront.

Evolution transaction construction is lazy-loaded in the browser. Go validates actual CBOR/current inputs before CIP-30 signing and verifies witnesses before provider submission. The connected-wallet-only `/discounts` page shows the fee ladder and stable/pending loyalty progress. Open it from the wallet menu beside Favorites or from transaction review; public wallet desks do not show this breakdown. Optional CIP-30 identity proofs stay in memory, bound to the wallet and network. Transaction reviews fetch a server fee quote before building; the reviewed quote travels through validation and submission. Unsupported proof wallets can use base fees. Holder pricing shows the original loyalty price, applied deduction, and final fee. Wallet discovery is bounded, coalesced and refreshed after exact-hash ledger confirmation; failures require retry or explicit holder opt-out and never silently discard a previously selected benefit. Discovery never opens a signing prompt; payment-control proofs require the explicit Verify action and remain bound to a valid wallet session. Expired proofs require reverification or an explicit choice to use base fees; this clears only the session proof and preserves earned history. See [service fees](../../docs/service-fees.md).

Holder savings require a verified stake identity, including when a linked enterprise address holds the NFT. Payment-only identities keep their loyalty fees and progress without holder discovery or proof prompts.

Registry operations are available at `/operator/registry`; collection settings use owner-signed CMS proofs. Aggro trading is unavailable until the immutable mainnet release is initialized. Foreign venue spending stays disabled.

From the repository root use `pnpm dev`, `pnpm lint`, `pnpm typecheck`, `pnpm test`, `pnpm build` and `pnpm test:e2e`. See [deployment](../../docs/deploy.md) and [GKE operations](../../docs/gke.md). Production builds do not require a reachable API; runtime errors render unavailable states.
`pnpm test:e2e` starts the local Next.js development server by default;
`PLAYWRIGHT_PUBLIC_RUNTIME=production pnpm test:e2e` builds with webpack and
runs the same fixture browser suite against `next start`, as CI does.

NFT images use native browser loading through the public API. The API tries
private Pinata first, then public Pinata; final failures show local stock artwork.
See [media delivery](../../docs/media-delivery.md) for behavior and verification.
The Gateway Key is configured only in the backend; the storefront still needs
only its API URL and network.

See [storefront design and interaction](../../docs/storefront-design.md) for shared
visual tokens, keyboard controls, reduced-motion behavior, and the isolated local
UI QA harness.
