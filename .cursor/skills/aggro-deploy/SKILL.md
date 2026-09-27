---
name: aggro-deploy
description: >-
  Mainnet and production deploy for Aggro: private GitHub benelferink/nft-market,
  Vercel Node storefront, Demeter Kupo indexer worker, Blockfrost for tx/holdings,
  env vars, Firebase CMS, MARKET_ADDRESSES extras, Evolution + CIP-30 sign.
  Use when changing deploy docs, .env.example, apps/web/vercel.json, CI, Blockfrost keys,
  KUPO_URL, CRON_SECRET, or production/mainnet instructions.
---

# Aggro production / mainnet

Canonical steps: [docs/deploy.md](../../../docs/deploy.md). Env names: [`.env.example`](../../../.env.example).

Repo will live at **`github.com/benelferink/nft-market`** (private), branch **`main`**. Only `apps/web` deploys to Vercel.

## Do not

- Do not run `cardano-node` or the indexer on **Vercel**. Cron/Queues stay halted (`apps/web/vercel.json` is `{}`).
- Do not bulk-index marketplace UTxOs with Blockfrost (429s; empty `index/home`). Use Demeter Kupo + `pnpm indexer`.
- Do not set `KUPO_URL` / `KUPO_API_KEY` on Vercel. Those are worker-only.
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

Root Directory is **`apps/web`** (Next.js auto-detect). **No cron / no indexer queue** in `apps/web/vercel.json`. A repo-root `vercel.json` is ignored. Node 20. **Node runtime**, not Edge. GitHub app must see the private repo.

## Sign

`evaluateSubmit` → `POST /api/tx/build` (Evolution + Blockfrost, Node) → CIP-30 `signTx` → `POST /api/tx/submit`. Live on Aggro Ask/Bid: list, unlist, buy, offer, update-price, cancel/accept/reject. Third-party spend/migrate still errors.

## Indexer

`defaultWatchAddresses` = third-party **mainnet** scripts in `venues.ts` plus derived Aggro Ask/Bid/registry plus `MARKET_ADDRESSES`. Extra addresses with no venue map decode as **Aggro**. Production never serves the demo seed catalog. Storefront reads `index/home` and per-policy/unit queries — never a full snapshot hydrate.

Run **`pnpm indexer`** with `KUPO_URL` + `KUPO_API_KEY` (Demeter Kupo Port) and the same Firebase Admin env as Vercel. The worker writes listings/offers incrementally and refreshes `index/home` after each productive address. `INDEXER_ONCE=1` for a single pass. Do not re-enable Vercel queues.

Blockfrost stays on Vercel for `POST /api/tx/build`, submit, and wallet holdings — not for bulk `/addresses/.../utxos` indexing.
