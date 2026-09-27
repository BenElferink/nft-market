# Aggro

Cardano NFT market. Repo folder is `nft-market`. Brand is **Aggro** (`aggro.pro`). Source of truth is the private GitHub repo **[benelferink/nft-market](https://github.com/benelferink/nft-market)** (`main`).

One feed. Buy • Sell • Offer From every venue, cross-chain, only on Aggro. Collection and per-asset offers stay. Canonical URLs use the request origin (`window.location.origin` in the browser).

List, unlist, buy, offer, accept/reject/cancel, and price-update on **Aggro** always target Aggro Ask/Bid. New asset and collection **offers always lock on Aggro Bid**. If the asset is listed on a third-party venue, buy/unlist/migrate (and **settle** of existing bids, when that venue has an offer script) go to **that** contract. Connected wallets migrate third-party asks onto Aggro.

Cardano quantity: **1** NFT, **>1** token, **0** burned. Burned assets cannot buy/list/offer. Offers are NFT-only. Tokens still list/buy as a whole UTxO bag.

Signing is wired for **Aggro** list / unlist / buy / offer / update-price / cancel / accept / reject: `evaluateSubmit` builds an unsigned tx with Evolution + Blockfrost (`POST /api/tx/build`), CIP-30 `signTx`, then `POST /api/tx/submit`. Third-party venue spends and migrate still error until those redeemers are written. See [docs/deploy.md](docs/deploy.md).

## Stack

- **On-chain:** Aiken Plutus V3 (`packages/contracts`) - Ask, Bid, registry. A CIP-68 validator is compiled but **out of product scope**. Lending and floor pools are abandoned.
- **Off-chain txs:** [Evolution SDK](https://github.com/IntersectMBO/evolution-sdk) (`@evolution-sdk/evolution`) - TypeScript, no WASM, no Mesh. Server builds; the wallet signs.
- **Wallets:** Weld CIP-30 for Cardano (`@ada-anvil/weld`). Future desks are UTXO-only (Bitcoin, Dogecoin) with **chain-native** connectors. A Cardano wallet cannot sign those chains via CIP-30. See [docs/cross-chain.md](docs/cross-chain.md).
- **App:** Next.js App Router on Vercel (Node runtime, not Edge)
- **Index:** Blockfrost (listings, offers, wallet holdings). No self-hosted Cardano node on the default path. Firebase is optional collection CMS + Storage.

Do not add Mesh. CI fails if `@meshsdk` appears in the lockfile.

## Fees (validators, not just UI)

- Every spend of **our** validators: at least **2 ADA** to the service address (on top of the listing or offer). `paid_to_key` is `>=`, so a bulk tx that pays **10 ADA** still satisfies each spent script.
- Single-asset list, buy, offer, unlist, migrate, update, accept/reject/cancel: **2 ADA** Aggro service fee.
- Cart and bulk (2–10 assets): **10 ADA** Aggro service fee. Cap is **10** assets per signed transaction.
- Royalties: **Collection royalties** to the collection registry owner. `0` or missing is none.
- Third-party buys: honor **their** payouts. Attach the Aggro service fee only if their validator allows extra outputs.

## Develop

```bash
pnpm install
pnpm contracts:check   # requires aiken on PATH
pnpm lint
pnpm typecheck
pnpm test
pnpm dev               # http://localhost:3000
```

`pnpm install` installs Git hooks. Commits lint staged storefront files; pushes run `pnpm lint`. ESLint warnings fail the hook (`--max-warnings=0`), same as CI.

Copy `.env.example` to `.env.local`. Preview Blockfrost is enough for local chain reads. Production/mainnet: [docs/deploy.md](docs/deploy.md).

### Env (live indexing)

- `NEXT_PUBLIC_NETWORK` — `preview` locally, `mainnet` in Vercel Production
- `BLOCKFROST_PROJECT_ID_PREVIEW` / `_MAINNET` / `_PREPROD` — picked by network
- Firebase Admin — optional; seed catalog runs without it. Chain is the source for listings and offers
- `CRON_SECRET` — required on mainnet
- `MARKET_ADDRESSES` — optional extra script bech32; Ask/Bid/registry are derived from `plutus.json` (third-party desks are already in code)

`SERVICE_ADDRESS` and `DEFAULT_COLLECTION_OWNER` are compile-time constants, not env.

## Theme

Class-based (`next-themes` + Tailwind `dark:`). Blocking script in the root layout. Default is **system**; if `matchMedia` is missing, **dark**. Manual choice stored in `localStorage` key `aggro-theme`.

## Workspace

```
apps/web          Vercel storefront
apps/indexer      optional long-running worker entry (same package as packages/indexer)
packages/contracts
packages/tx
packages/adapters
packages/types
packages/indexer
```

Production, Vercel, Blockfrost vs a node, and every other external component: [docs/deploy.md](docs/deploy.md).

Cross-chain scale-out (UTXO only): [docs/cross-chain.md](docs/cross-chain.md).
