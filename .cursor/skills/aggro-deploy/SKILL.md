---
name: aggro-deploy
description: >-
  Mainnet and production deploy for Aggro: private GitHub benelferink/nft-market,
  Vercel Node, Blockfrost (no Cardano node by default), env vars, cron, Firebase
  CMS, MARKET_ADDRESSES extras, Evolution + CIP-30 sign for Aggro list/buy/offer.
  Use when changing deploy docs, .env.example, apps/web/vercel.json, CI, Blockfrost keys,
  CRON_SECRET, or production/mainnet instructions.
---

# Aggro production / mainnet

Canonical steps: [docs/deploy.md](../../../docs/deploy.md). Env names: [`.env.example`](../../../.env.example).

Repo will live at **`github.com/benelferink/nft-market`** (private), branch **`main`**. Only `apps/web` deploys to Vercel.

## Do not

- Do not run `cardano-node` on Vercel or as a required production service. Default index is **Vercel Cron → Vercel Queue (`indexer`) → Blockfrost**, writing per-item Firestore docs.
- Do not set `NEXT_PUBLIC_BLOCKFROST_PROJECT_ID` on Vercel. Use `BLOCKFROST_PROJECT_ID_MAINNET` when `NEXT_PUBLIC_NETWORK=mainnet`.
- Do not read `SERVICE_ADDRESS` / `DEFAULT_COLLECTION_OWNER` from env. They are compile-time (`packages/types/src/constants.ts`) and Aiken parameters.
- Do not point a mainnet deploy at preview Blockfrost. `blockfrostProjectId` selects by network; still scope Vercel env to Production vs Preview.

## Required production env

- `NEXT_PUBLIC_NETWORK=mainnet`
- `BLOCKFROST_PROJECT_ID_MAINNET`
- `CRON_SECRET` — mandatory on mainnet (`/api/cron/index` 503 without it)
- `FIREBASE_PROJECT_ID`, `FIREBASE_CLIENT_EMAIL`, `FIREBASE_PRIVATE_KEY`, `FIREBASE_STORAGE_BUCKET`

Optional: `ADA_USD_RATE`, `MARKET_ADDRESSES` (extra script bech32; Ask/Bid/registry are derived from the blueprint). Firebase Admin is required on Vercel so listings/offers/sales and `index/home` survive across serverless instances. Collection CMS (title, royalty, socials) is the same `collections/{policyId}` document; the indexer only patches floor/volume.

## Vercel

Root Directory is **`apps/web`** (Next.js auto-detect). Cron lives in `apps/web/vercel.json` (`0 0 * * 0` weekly) and only enqueues the `indexer` queue. The consumer is `src/app/api/queues/indexer/route.ts`. A repo-root `vercel.json` is ignored. Node 20. **Node runtime**, not Edge. GitHub app must see the private repo.

## Sign

`evaluateSubmit` → `POST /api/tx/build` (Evolution + Blockfrost, Node) → CIP-30 `signTx` → `POST /api/tx/submit`. Live on Aggro Ask/Bid: list, unlist, buy, offer, update-price, cancel/accept/reject. Third-party spend/migrate still errors.

## Indexer

`defaultWatchAddresses` = third-party **mainnet** scripts in `venues.ts` plus derived Aggro Ask/Bid/registry plus `MARKET_ADDRESSES`. Extra addresses with no venue map decode as **Aggro**. Production never serves the demo seed catalog. Storefront reads `index/home` and per-policy/unit queries — never a full snapshot hydrate.

Node+Kupo (Demeter/Fly) only if Blockfrost 429s — see deploy.md. Not required to ship.

## Why Blockfrost vs a node

Need: UTxOs at market scripts + stake holdings. Alternatives: self-hosted node+Kupo, Koios. We use Blockfrost so production is one HTTP key and no disk/replay. Switch if rate-limited.
