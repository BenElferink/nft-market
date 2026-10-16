# Aggro storefront

Next.js on Vercel renders catalog, listings, offers, activity, collections, search, favorites/cart and wallet desks from the generated Go REST client. Keep only `NEXT_PUBLIC_NETWORK=mainnet` and `NEXT_PUBLIC_API_URL=https://api.aggro.pro`. There are no local business API handlers or database/provider credentials in the storefront.

Evolution transaction construction is lazy-loaded in the browser. Go validates actual CBOR/current inputs before CIP-30 signing and verifies witnesses before provider submission. Registry operations are available at `/operator/registry`; collection settings use owner-signed CMS proofs. Aggro trading is unavailable until the immutable mainnet release is initialized. Foreign venue spending stays disabled.

From the repository root use `pnpm dev`, `pnpm lint`, `pnpm typecheck`, `pnpm test`, `pnpm build` and `pnpm test:e2e`. See [deployment](../../docs/deploy.md) and [GKE operations](../../docs/gke.md). Production builds do not require a reachable API; runtime errors render unavailable states.

NFT images support optional no-account CDN previews and bounded public IPFS fallback.
See [media delivery](../../docs/media-delivery.md) for configuration, provider limits,
gateway qualification and rollout verification.
