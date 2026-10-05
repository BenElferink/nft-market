# Deploy Aggro (mainnet / production)

GitHub: private repo **`benelferink/nft-market`**, default branch **`main`**.
Only **`apps/web`** ships to Vercel. Contracts compile in CI; `packages/contracts/plutus.json` is the committed blueprint.

**What this deploy does today:** browse, catalog Cardano collections/assets then listings/sales via **Demeter Kupo on Vercel cron + queues**, CIP-30 connect, collection CMS, cart, UI, and **live Aggro list/buy/offer** (Evolution → CIP-30 sign → Kupmios or Blockfrost submit). Production does **not** show the demo seed catalog. Third-party buy/unlist/migrate is still read-only.

**Scripts:** Ask/Bid addresses are derived from `plutus.json` + `SERVICE_ADDRESS`. The indexer watches those automatically when the indexer is enabled.

Set `KUPO_URL` on **Vercel Production**. Optional `OGMIOS_URL` replaces Blockfrost for tx build/submit.

---

## 0. Push the private repo (once)

From the machine that already has this tree:

```bash
gh auth login
git remote add origin git@github.com:benelferink/nft-market.git
gh repo create benelferink/nft-market --private --source=. --remote=origin --push
```

If the empty GitHub repo already exists, skip `gh repo create` and `git push -u origin main`.

GitHub Actions (`.github/workflows/ci.yml`) runs on `main` and pull requests: no Mesh, `aiken check`, ESLint, package `tsc`, Vitest, Next build, Playwright.

---

## 1. External components

Every dependency that is not this repo. Default production uses the **bold** row in each group.

### Hosting and git

| Component                                               | Needed?                                   | Alternatives                         | Why this                                                                                         |
| ------------------------------------------------------- | ----------------------------------------- | ------------------------------------ | ------------------------------------------------------------------------------------------------ |
| **GitHub** (`benelferink/nft-market`, private)          | Yes, for CI and Vercel git deploys        | SourceHut, GitLab, local zip uploads | Vercel + Actions expect GitHub; private keeps scripts and env discussion off the public internet |
| **Vercel** (Next.js, **Node** runtime, Pro recommended) | Yes for the storefront and indexer queues | Fly, Railway, a VPS with Node 20     | App Router + cron/queues live here; Edge is **not** used                                         |
| **Node 20** + **pnpm 10.17.1**                          | Yes                                       | npm/yarn                             | Lockfile and `packageManager` field are pnpm                                                     |

Both indexer crons run **once daily** at 00:00 UTC (`0 0 * * *`). Between cron fires, **`chain-start`** and **`market-start`** fillers (15 min and 60 s) keep the pipelines moving via Vercel Queues.

### Cardano chain reads

| Component                                                 | Needed?                                                         | Alternatives          | Why this                                                                             |
| --------------------------------------------------------- | --------------------------------------------------------------- | --------------------- | ------------------------------------------------------------------------------------ |
| **Demeter Kupo Port** (`KUPO_URL` + `KUPO_API_KEY`)       | **Yes on Vercel** for catalog, listings, sales, wallet holdings | Self-hosted node+Kupo | Unspent/spent matches at scripts and `policy.*` without Blockfrost 429s              |
| **Demeter Ogmios Port** (`OGMIOS_URL` + `OGMIOS_API_KEY`) | Optional; **required to drop Blockfrost for txs**               | Stay on Blockfrost    | Evolution `withKupmios`. Kupo cannot submit or evaluate scripts alone                |
| **Blockfrost**                                            | Fallback for tx build/submit when Ogmios is unset               | Kupmios               | Not used for bulk indexing                                                           |
| `cardano-node`                                            | No, Demeter operates the node                                   | Run your own          | Do not run a node on Vercel                                                          |
| Aggro **Ask/Bid** script addresses                        | Derived from `plutus.json`                                      | Seed catalog          | — |

### Optional CMS

| Component                                | Needed?                                                                                                                                                                         | Alternatives | Why this                                                                                                   |
| ---------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------ | ---------------------------------------------------------------------------------------------------------- |
| **Firebase Admin** (Firestore + Storage) | **Yes on Vercel production.** Collections/assets/listings are `{chain}:{id}` with a `chain` field; Cardano index state is `index/cardano-run` (legacy `index/run` still reads). | Postgres     | Owner CMS and indexer share the collection doc; `mergeCollectionCms` keeps them from clobbering each other |

### Wallets, txs, compilers (in the repo, not hosted)

| Component                           | Needed?                                           | Alternatives                     | Why this                                                                       |
| ----------------------------------- | ------------------------------------------------- | -------------------------------- | ------------------------------------------------------------------------------ |
| **Weld** (`@ada-anvil/weld`) CIP-30 | Yes for Cardano connect                           | Raw `window.cardano`, Mesh       | CIP-30 discovery/connect without Mesh WASM. Bitcoin/Dogecoin will not use this |
| **Evolution SDK**                   | Yes for unsigned Aggro txs (`POST /api/tx/build`) | Lucid, Mesh                      | TypeScript, no WASM. CIP-30 `signTx` then `POST /api/tx/submit`                |
| **Aiken 1.1.23** Plutus V3          | Yes to compile validators                         | Plutus Tx, Helios                | `packages/contracts`; CI uses `aiken-lang/setup-aiken@v1`                      |
| **TanStack Virtual**                | Activity feed only                                | Windowing by hand, no virtualize | Long activity lists                                                            |
| **next-themes**                     | Theme toggle                                      | Manual `class` on `<html>`       | Matches Tailwind `dark:` + `aggro-theme` in `localStorage`                     |
| **CoinGecko**, then **Coinbase**    | ADA/USD hints                                     | Set `ADA_USD_RATE`; hide USD     | Server fetch, 120s revalidate. Not required to boot                            |

### Compile-time addresses (not env)

`SERVICE_ADDRESS` lives in `packages/types/src/constants.ts`. It is **not** read from `.env`. Changing it means a new Aiken parameter set, `aiken build`, committed `plutus.json`, and redeployed scripts. The `.env.example` copy was removed so Vercel cannot look like it overrides the chain.

---

## 2. Vercel project

1. [Vercel](https://vercel.com) → **Add New** → **Project** → Import **`benelferink/nft-market`**. Install the Vercel GitHub app on that **private** repo if prompted.
2. **Framework Preset:** Next.js.
3. **Root Directory:** `apps/web` (Next.js auto-detect). Cron config must live in `apps/web/vercel.json` - a repo-root `vercel.json` is ignored.
4. **Build Command:** leave default (Next in `apps/web`). Workspace packages are transpiled (`transpilePackages`).
5. **Install Command:** leave default (`pnpm install` from the detected workspace).
6. **Output:** Next default.
7. **Node.js Version:** 20.
8. Confirm **Node** runtime (not Edge). API routes set `export const runtime = "nodejs"`.
9. Attach `aggro.pro` in the domain UI when DNS is ready. This repo does not buy or configure DNS. Canonical URLs use the request host (or `VERCEL_URL` when there is no request).

Preview deployments (PRs) should stay on **preview** network. Production is mainnet. Use Vercel **environment** scopes (Production vs Preview) on every secret below.

---

## 3. Environment (production)

Set these on the Vercel project, **Production** environment. Copy the names from `.env.example`.

| `NEXT_PUBLIC_NETWORK` | `mainnet` |
| `KUPO_URL` | Demeter Kupo HTTP endpoint, e.g. `https://mainnet.kupo-v1.demeter.run` |
| `KUPO_API_KEY` | Demeter `dmtr-api-key` |
| `CRON_SECRET` | Long random string. **Required on mainnet** |
| `FIREBASE_*` | Required so the queue can write catalog + `index/home` |
| `OGMIOS_URL` / `OGMIOS_API_KEY` | Optional Demeter Ogmios. With Kupo, txs use Kupmios |
| `BLOCKFROST_PROJECT_ID_MAINNET` | Fallback for txs if Ogmios is unset |
Do **not** set `NEXT_PUBLIC_BLOCKFROST_PROJECT_ID` on Vercel.

Do **not** put a preview Blockfrost key in Production.

Firebase private key: paste the PEM with `\n` between lines.

Indexer: two independent pipelines (see §5): **chain-indexer** and **market-indexer** each have a **daily** Vercel cron; queue fillers drive ongoing work. Deploy Firestore indexes: `firebase deploy --only firestore:indexes`.

Local:

```bash
cp .env.example .env.local
# fill PREVIEW key, NEXT_PUBLIC_NETWORK=preview
pnpm install
pnpm dev
```

---

## 4. Mainnet go-live checklist

Do these in order.

1. `pnpm lint`, `pnpm typecheck`, `pnpm test`, `pnpm --filter web build`, and `pnpm contracts:check` are green locally (CI will repeat).
2. Push `main` to `benelferink/nft-market`. Wait for Actions.
3. Create the Vercel project (section 2) and set Production env (section 3).
4. First Production deploy. Confirm `https://<project>.vercel.app` loads.
5. Confirm crons: `GET /api/cron/chain-index` and `GET /api/cron/market-index` with the bearer token each return `{ queued: true }`. Watch `chain-indexer-*` queues for catalog catch-up and `market-indexer` for listings → sales → activity until `index/home` is written. First catch-up is long; later runs skip complete assets.
6. Connect a **mainnet** CIP-30 wallet. A preview wallet is rejected (`walletNetworkError`).
7. Open a known third-party listing. Holdings on `/wallet/cardano/<addr>` use Kupo when `KUPO_URL` is set.
8. Collection settings and media: only after Firebase Admin env is set.
9. Aggro Sign: list/buy/offer from a funded wallet. Confirm `POST /api/tx/build` then the wallet prompt, then `POST /api/tx/submit`. Third-party spends still error.
10. Before locking large value in Aggro scripts: third-party audit, freeze service payment key + default collection owner, `aiken build`, commit `plutus.json`.
11. Confirm `VENUE_CAPABILITIES` still matches watched third-party scripts before enabling a new foreign action.

DNS: point `aggro.pro` at Vercel when you are ready. No origin env var - sitemap, robots, and metadata use the host of the request.

---

## 5. Indexer: two pipelines on Vercel cron + queues

Chain discovery reads each Ogmios block once and commits that height only after the block's mints are handed to `sync-asset`. Kupo still loads datum and quantity for those units, and UI resync still walks one policy's `policy.*` matches. Asset ids live in `assets/{unit}` (not an array on the collection doc). Owner CMS fields and indexer chain fields share `collections/{policyId}` and do not overwrite each other.

The indexer is split into **two independent pipelines**. Each has its own cron, queues, and Firestore run state (`index/cardano-chain-run`, `index/cardano-market-run`). They can run in parallel — market activity is picked up even when the chain catalog walk is still catching up.

**Deep dive** (queue jobs, Kupo/Koios fetch patterns, slot-window pagination, Firestore read/write map, mermaid diagrams): [indexer-pipelines.md](./indexer-pipelines.md).

### Chain-indexer (collections + assets)

Daily cron (`0 0 * * *`): `GET /api/cron/chain-index` → `{ type: "chain-start", cronFlow: true }`.

Queues: `chain-indexer-discover`, `chain-indexer-policy`, `chain-indexer-asset`.

1. **`chain-start`** (`chain-indexer-discover`) — bind the chain run. Enqueue **`discover-blocks`** from the saved block height unless every policy shard is leased or retryable asset failures exceed that cap. Schedule the next `chain-start` (60s while busy, 5m when idle).
2. **`discover-blocks`** — Ogmios `nextBlock` from the stored point. A block is committed only after its transactions are read and any new units are enqueued to **`sync-asset`**. Cursor: `index/cardano-block-discover` (`height`, `slot`, `blockHash`), mirrored on the chain run. The height never resets.
3. **`sync-asset`** — datum, metadata, and quantity for units found in a block. Already complete assets are skipped unless the block changes supply.
4. **UI resync** — still **`sync-policy`** for one collection. It does not move the block cursor.

### Market-indexer (listings, sales, activity, home rollup)

Not scheduled. `GET /api/cron/market-index` and the market queues stay in the repo, and they are omitted from `apps/web/vercel.json` until chain block discovery is signed off.

Queue code: `market-indexer`. Cap when it is enabled: 2 watch addresses at a time (listings → sales → activity per address).

1. **`market-start`** — bind the market run. Prepare market cursors for every watch address (no dependency on chain-indexer). Claim one free market step. Schedule the next `market-start` **60 seconds** out and enqueue **`rollup`**.
2. **`scan-listings` / `scan-sales` / `scan-activity`** — window coordinators (2M-slot Kupo slice). Each enqueues **`scan-listing`**, **`scan-sale`**, or **`scan-activity-tx`** workers (DB skip when already indexed this run). Stale listing cleanup runs on the last sales window advance.
3. **`rollup`** — refresh `index/home`.

### Legacy queues

The old unified pipeline topics (`indexer`, `indexer-discover`, `indexer-policy`, `indexer-market`) only ack and drop stale messages. After deploying, **delete old production deployments** that still had active consumers — see [indexer-pause.md](./indexer-pause.md).

Set on Vercel: `KUPO_URL`, `KUPO_API_KEY`, `OGMIOS_URL`, Firebase Admin, `CRON_SECRET`. Ogmios is required for block discovery and optional for tx submit.

`pnpm indexer` / `pnpm indexer:once` drain both pipelines in-process (useful for laptop catch-up before queues).

**Pause / resume:** To stop cron, queues, and Firebase writes (e.g. billing limits), see [indexer-pause.md](./indexer-pause.md).

### Cron flow vs on-demand queue jobs

Only jobs in the **cron → queue pipeline** may write **pipeline-owned** `index/*` fields (run counters, shard seek cursors, discover/market cursors, global stale listing cleanup, home rollup). On-demand enqueue paths (collection-desk resync, future UI/API retriggers, `pnpm indexer:once`) reuse the same handlers but **do not** set `cronFlow`.

**Entry:** Vercel crons enqueue `{ type: "chain-start" | "market-start", chain, cronFlow: true }`. Every job those starters enqueue must propagate `cronFlow: true` via `withCronFlow()` in `packages/indexer/src/jobs.ts` — including delayed filler `chain-start` / `market-start`, `discover-blocks`, `finish-policy`, `sync-policy`, `sync-asset`, `scan-*` (coordinators + workers), `rollup`, and chained follow-ups.

Architecture: [indexer-architecture.md](./indexer-architecture.md).

**Rule when adding jobs:** gate pipeline-owned writes with `if (job.cronFlow) { … }`. Do not add per-caller flags like `isResyncFromUi` — new on-demand triggers stay safe by omitting `cronFlow`.

| State | Written when |
| ----- | ------------ |
| `index/{chain}-chain-run` / `index/{chain}-market-run` (`persistRun`, `bumpRun`) | `cronFlow` only |
| `index/{chain}-mint-discover` (phase, nativeOffset, plutusOffset) | `cronFlow` only |
| `index/{chain}-policy-shards` seek cursor (`finishPolicyShard`, `idlePolicyShard`) | `cronFlow` only; on-demand releases lease via `releasePolicyShardLease` |
| `index/{chain}-discover` market cursors (`beginMarketCursor`, `advanceMarketCursor`) | `cronFlow` only (`scan-*`) |
| `index/{chain}-cursor` sales/activity slots | `cronFlow` only |
| Global runId stale listing/offer cleanup | `cronFlow` only |
| `index/home` rollup | `cronFlow` only |
| Collection/catalog data (`collections/*`, `assets/*`, listings, offers, sales) | Any job that scans the data |

### Manual collection resync (collection desk)

The **Re-sync** button (`POST /api/collections/[chain]/[policy]/resync`) enqueues `sync-policy` (`resyncMarket: true`, no `cronFlow`) then `sync-market-policy` on the same queue topics. `resyncMarket` is routing only (chain walk → per-policy market replay); pipeline ownership is controlled solely by `cronFlow`.

While `syncStatus` is `queued` or `processing`, `pickPolicy` skips the collection during seek. If a shard lease is already held for that policy, `refresh-policies` re-enqueues `sync-policy` instead of going idle. Stalled leases (>2h) are released by `detectPolicyStalls`.

---

## 6. Preview network (before mainnet scripts)

Local and Vercel Preview: `NEXT_PUBLIC_NETWORK=preview` + `BLOCKFROST_PROJECT_ID_PREVIEW`. Third-party **mainnet** addresses in `VENUE_ADDRESSES` will not have UTxOs on preview; expect the seed catalog plus any Aggro UTxOs at the derived Ask/Bid addresses.

---

## 7. Media

`POST /api/media/upload` scans MIME/magic bytes, rejects scripted SVG, enforces size (logo 1.5 MB, banner 5 MB), stores in Firebase Storage when configured, writes `/media/<id>` on the collection record.

---

Midnight and other Cardano layers are not live. Do not add a second indexer until a native wallet connector exists for that layer. See [cross-chain.md](./cross-chain.md).
