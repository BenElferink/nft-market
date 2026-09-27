---
name: aggro-deploy
description: >-
  Mainnet and production deploy for Aggro: private GitHub benelferink/nft-market,
  Vercel Node storefront, Demeter Kupo indexer via cron/queues, optional Ogmios
  (Kupmios) for txs, Firebase CMS, MARKET_ADDRESSES extras, Evolution + CIP-30.
  Use when changing deploy docs, .env.example, apps/web/vercel.json, CI, Blockfrost keys,
  KUPO_URL, OGMIOS_URL, CRON_SECRET, or production/mainnet instructions.
---

# Aggro production / mainnet

Canonical steps: [docs/deploy.md](../../../docs/deploy.md). Env names: [`.env.example`](../../../.env.example).

Repo will live at **`github.com/benelferink/nft-market`** (private), branch **`main`**. Only `apps/web` deploys to Vercel.

## Do not

- Do not run `cardano-node` on **Vercel**. Kupo/Ogmios are Demeter HTTP/WebSocket ports.
- Do not bulk-index with Blockfrost (429s). Indexer jobs call Demeter Kupo.
- Do not put asset id arrays on the collection document (Firestore 1MB). Assets are `assets/{unit}` with `policyId`.
- Do not let CMS writes overwrite chain fields (`floorLovelace`, `assetsComplete`, `catalogEtag`, …). `mergeCollectionCms` keeps them.
- Do not set `NEXT_PUBLIC_BLOCKFROST_PROJECT_ID` on Vercel.
- Do not read `SERVICE_ADDRESS` / `DEFAULT_COLLECTION_OWNER` from env.

## Required production env

- `NEXT_PUBLIC_NETWORK=mainnet`
- `KUPO_URL`, `KUPO_API_KEY` — Demeter Kupo Port (indexer + wallet holdings)
- `CRON_SECRET`
- `FIREBASE_PROJECT_ID`, `FIREBASE_CLIENT_EMAIL`, `FIREBASE_PRIVATE_KEY`, `FIREBASE_STORAGE_BUCKET`

Optional: `OGMIOS_URL` + `OGMIOS_API_KEY` (Demeter Ogmios → Evolution Kupmios for tx build/submit). If unset, Blockfrost is still used for txs. `BLOCKFROST_PROJECT_ID_MAINNET`, `ADA_USD_RATE`, `MARKET_ADDRESSES`, `MARKET_POLICIES`.

## Vercel

Root Directory is **`apps/web`**. Cron `GET /api/cron/index` stays hourly (`0 * * * *`). A delayed `start` fills the gaps. Queues are `indexer-discover`, `indexer-policy`, and `indexer-market` (one object per message; caps 2 / 3 / 1). The old `indexer` topic only acks. Node 20. **Node runtime**, not Edge.

## Sign

`evaluateSubmit` → `POST /api/tx/build` (Evolution + Kupmios or Blockfrost) → CIP-30 `signTx` → `POST /api/tx/submit`. Kupo alone cannot submit or evaluate scripts.

## Indexer

Address discovery, policy sync, and market scans run at the same time. Each message is one address or one policy and one slot window. Cursors are per address and per policy, so a later cron does not start again at slot 1. Listings start for an address when that address's discover walk reaches the tip, not when every address is done.

Storefront reads `index/home`, `collections/{policyId}`, `assets/{unit}`, and listing/offer/sale queries.
