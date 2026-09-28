# Aggro web

Next.js App Router storefront. One feed. Buy • Sell • Offer • only on Aggro From every venue on Cardano - and Midnight coming soon.

Market, collections, wallets, and activity. Cardano wallets via Weld CIP-30. Midnight and other Cardano layers will use native connectors when live.

Listing and offer buttons follow `VENUE_CAPABILITIES` in `@aggro/types`. **New offers always place on Aggro Bid** (asset and collection). Third-party listed assets buy/unlist/migrate on that venue; existing foreign bids still settle on `offer.venue` when that venue has a bid script. Wallet pages owned by the connected CIP-30 set show **Migrate to Aggro**. Favicon is `public/brands/aggro.svg` via `app/icon.svg`.

Asset badges: NFT (qty 1), Token (qty > 1), Burned (qty 0).

Sign uses Evolution on the server (`/api/tx/build`) and CIP-30 in the wallet. Third-party venue spends are still not wired. Mainnet production (Vercel + Blockfrost, no Cardano node) is documented in `docs/deploy.md`.

From the repo root:

```bash
pnpm dev
```

See the root README, `docs/deploy.md`, and `docs/cross-chain.md`.
