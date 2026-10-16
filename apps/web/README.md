# Aggro storefront

Next.js on Vercel renders catalog, listings, offers, activity, collections, search, favorites/cart and wallet desks from the generated Go REST client. Keep only `NEXT_PUBLIC_NETWORK=mainnet` and `NEXT_PUBLIC_API_URL=https://api.aggro.pro`. There are no local business API handlers or database/provider credentials in the storefront.

Evolution transaction construction is lazy-loaded in the browser. Go validates actual CBOR/current inputs before CIP-30 signing and verifies witnesses before provider submission. The connected-wallet-only `/discounts` page shows the fee ladder and stable/pending loyalty progress. Open it from the wallet menu beside Favorites or from transaction review; public wallet desks do not show this breakdown. Optional CIP-30 identity proofs stay in memory, bound to the wallet and network. Transaction reviews fetch a server fee quote before building; the reviewed quote travels through validation and submission. Unsupported proof wallets can use base fees. Expired proofs require reverification or an explicit choice to use base fees; this clears only the session proof and preserves earned history. See [service fees](../../docs/service-fees.md).

Registry operations are available at `/operator/registry`; collection settings use owner-signed CMS proofs. Aggro trading is unavailable until the immutable mainnet release is initialized. Foreign venue spending stays disabled.

From the repository root use `pnpm dev`, `pnpm lint`, `pnpm typecheck`, `pnpm test`, `pnpm build` and `pnpm test:e2e`. See [deployment](../../docs/deploy.md) and [GKE operations](../../docs/gke.md). Production builds do not require a reachable API; runtime errors render unavailable states.

NFT images use native browser loading and local stock artwork after an image
error. See [media delivery](../../docs/media-delivery.md) for behavior and
verification. No media-specific service configuration is required.
