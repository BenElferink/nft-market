# Deploy Aggro (mainnet / production)

GitHub: private repo **`benelferink/nft-market`**, default branch **`main`**.
Only **`apps/web`** ships to Vercel. Contracts compile in CI; `packages/contracts/plutus.json` is the committed blueprint.

**What this deploy does today:** browse, catalog Cardano collections/assets then listings/sales via **Demeter Kupo on the GKE indexer**, CIP-30 connect, collection CMS, cart, UI, and **live Aggro list/buy/offer** (Evolution → CIP-30 sign → Kupmios or Blockfrost submit). Production does **not** show the demo seed catalog. Third-party buy/unlist/migrate is still read-only.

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
| **Vercel** (Next.js, **Node** runtime, Pro recommended) | Yes for the storefront | The indexer runs on GKE | App Router, wallet, and tx routes. Indexer crons and queues are on GKE |
| **GKE Autopilot** | Yes for Postgres and both indexers | — | [gke.md](./gke.md) |
| **Node 22** + **pnpm 10.17.1**                          | Yes                                       | npm/yarn                             | Lockfile and `packageManager` field are pnpm                                                     |

Both indexer crons run **once daily** at 00:00 UTC (`0 0 * * *`) as Kubernetes CronJobs. Between those fires, **`chain-start`** and **`market-start`** fillers keep the pipelines moving via the Postgres `indexer_jobs` table.

### Cardano chain reads

| Component                                                 | Needed?                                                         | Alternatives          | Why this                                                                             |
| --------------------------------------------------------- | --------------------------------------------------------------- | --------------------- | ------------------------------------------------------------------------------------ |
| **Demeter Kupo Port** (`KUPO_URL` + `KUPO_API_KEY`)       | **Yes** for catalog, listings, sales, and wallet holdings | Self-hosted node+Kupo | Unspent/spent matches at scripts and `policy.*` without Blockfrost 429s              |
| **Demeter Ogmios Port** (`OGMIOS_URL` + `OGMIOS_API_KEY`) | Optional; **required to drop Blockfrost for txs**               | Stay on Blockfrost    | Evolution `withKupmios`. Kupo cannot submit or evaluate scripts alone                |
| **Blockfrost**                                            | Fallback for tx build/submit when Ogmios is unset               | Kupmios               | Not used for bulk indexing                                                           |
| `cardano-node`                                            | No, Demeter operates the node                                   | Run your own          | Do not run a node on Vercel                                                          |
| Aggro **Ask/Bid** script addresses                        | Derived from `plutus.json`                                      | Seed catalog          | — |

### Optional CMS

| Component                                | Needed?                                                                                                                                                                         | Alternatives | Why this                                                                                                   |
| ---------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------ | ---------------------------------------------------------------------------------------------------------- |
| **Postgres** (`DATABASE_URL`) | **Yes.** Catalog, listings, CMS, media bytes, and `indexer_jobs` | — | Owner CMS and indexer chain fields share a collection row; `mergeCollectionCms` keeps them apart |

### Wallets, txs, compilers (in the repo, not hosted)

| Component                           | Needed?                                           | Alternatives                     | Why this                                                                       |
| ----------------------------------- | ------------------------------------------------- | -------------------------------- | ------------------------------------------------------------------------------ |
| **Weld** (`@ada-anvil/weld`) CIP-30 | Yes for Cardano connect                           | Raw `window.cardano`, Mesh       | CIP-30 discovery/connect without Mesh WASM. Bitcoin/Dogecoin will not use this |
| **Evolution SDK**                   | Yes for unsigned Aggro txs (`POST /api/tx/build`) | Lucid, Mesh                      | TypeScript, no WASM. CIP-30 `signTx` then `POST /api/tx/submit`                |
| **Aiken 1.1.23** Plutus V3          | Yes to compile validators                         | Plutus Tx, Helios                | `packages/contracts`; CI uses `aiken-lang/setup-aiken@v1`                      |
| **TanStack Virtual**                | Activity feed only                                | Windowing by hand, no virtualize | Long activity lists                                                            |
| **next-themes**                     | Theme toggle                                      | Manual `class` on `<html>`       | Matches Tailwind `dark:` + `aggro_theme` in `localStorage`                     |
| **CoinGecko**, then **Coinbase**    | ADA/USD hints                                     | Set `ADA_USD_RATE`; hide USD     | Server fetch, 120s revalidate. Not required to boot                            |

### Compile-time addresses (not env)

`SERVICE_ADDRESS` lives in `packages/types/src/constants.ts`. It is **not** read from `.env`. Changing it means a new Aiken parameter set, `aiken build`, committed `plutus.json`, and redeployed scripts. The `.env.example` copy was removed so Vercel cannot look like it overrides the chain.

---

## 2. Vercel project

1. [Vercel](https://vercel.com) → **Add New** → **Project** → Import **`benelferink/nft-market`**. Install the Vercel GitHub app on that **private** repo if prompted.
2. **Framework Preset:** Next.js.
3. **Root Directory:** `apps/web` (Next.js auto-detect). `apps/web/vercel.json` does not schedule indexer crons.
4. **Build Command:** leave default (Next in `apps/web`). Workspace packages are transpiled (`transpilePackages`).
5. **Install Command:** leave default (`pnpm install` from the detected workspace).
6. **Output:** Next default.
7. **Node.js Version:** 22. The indexer image is Node 22 as well.
8. Confirm **Node** runtime (not Edge). API routes set `export const runtime = "nodejs"`.
9. Attach `aggro.pro` in the domain UI when DNS is ready. This repo does not buy or configure DNS. Set `NEXT_PUBLIC_SITE_URL` to that origin. Request hosts are ignored unless they match it, this Vercel deployment, or localhost.

Preview deployments (PRs) should stay on **preview** network. Production is mainnet. Use Vercel **environment** scopes (Production vs Preview) on every secret below.

---

## 3. Environment (production)

Set these on the Vercel project, **Production** environment. Copy the names from `.env.example`.

| `NEXT_PUBLIC_NETWORK` | `mainnet` |
| `KUPO_URL` | Demeter Kupo HTTP endpoint, e.g. `https://mainnet.kupo-v1.demeter.run` |
| `KUPO_API_KEY` | Demeter `dmtr-api-key` |
| `DATABASE_URL` | Public PgBouncer URL. See [gke.md](./gke.md) |
| `DATABASE_SSL_CA` | CloudNativePG CA. No `DATABASE_SSL_SERVERNAME` on Vercel |
| `PG_POOL_MAX` | `1` |
| `PG_STATEMENT_TIMEOUT_MS` | `15000` on Vercel only. The storefront applies it inside each query. The pooler also sets it on server release. Do not set this on the indexer workers |
| `NEXT_PUBLIC_SITE_URL` | Canonical origin, `https://aggro.pro` |
| `CRON_SECRET` | Unused. Indexer crons run on GKE and no route reads this value |
| `OGMIOS_URL` / `OGMIOS_API_KEY` | Optional Demeter Ogmios. With Kupo, txs use Kupmios. Required on the GKE workers for block discovery |
| `BLOCKFROST_PROJECT_ID_MAINNET` | Fallback for txs if Ogmios is unset |
Do **not** set `NEXT_PUBLIC_BLOCKFROST_PROJECT_ID` on Vercel.

Indexer: both pipelines run on GKE (see §5 and [gke.md](./gke.md)). `pnpm db:migrate` applies the schema.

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
5. Confirm the GKE CronJobs exist and kick both once: [gke.md §7](./gke.md#7-start-both-indexers). Watch coordinator logs for `discover-blocks` and market scans until `home_rollups` has a row. First catch-up is long.
6. Connect a **mainnet** CIP-30 wallet. A preview wallet is rejected (`walletNetworkError`).
7. Open a known third-party listing. Holdings on `/wallet/cardano/<addr>` use Kupo when `KUPO_URL` is set.
8. Collection settings and media: only after `DATABASE_URL` is set. Uploads are stored in Postgres.
9. Aggro Sign: list/buy/offer from a funded wallet. Confirm `POST /api/tx/build` then the wallet prompt, then `POST /api/tx/submit`. Third-party spends still error.
10. Before locking large value in Aggro scripts: third-party audit, freeze service payment key + default collection owner, `aiken build`, commit `plutus.json`.
11. Confirm `VENUE_CAPABILITIES` still matches watched third-party scripts before enabling a new foreign action.

DNS: point `aggro.pro` at Vercel when you are ready. Set `NEXT_PUBLIC_SITE_URL=https://aggro.pro` so sitemap, robots, and metadata do not follow a forwarded host.

---

## 5. Indexer: two pipelines on GKE

Chain discovery reads each Ogmios block once and commits that height only after the block's mints are handed to `sync-asset`. Kupo still loads datum and quantity for those units, and UI resync still walks one policy's `policy.*` matches. Asset ids live in `assets` (not an array on the collection row). Owner CMS fields and indexer chain fields share `collections` and do not overwrite each other.

The indexer is split into **two independent pipelines**. Each has its own CronJob, queues, and Postgres run row (`pipeline_runs` for `chain` and `market`). They can run in parallel — market activity is picked up even when the chain catalog walk is still catching up.

**Deep dive** (queue jobs, Kupo/Koios fetch patterns, slot-window pagination, Postgres read/write map, mermaid diagrams): [indexer-pipelines.md](./indexer-pipelines.md). Cluster setup: [gke.md](./gke.md).

### Chain-indexer (collections + assets)

Daily CronJob (`0 0 * * *`): enqueue `{ type: "chain-start", cronFlow: true }`.

Queues: `chain-indexer-discover`, `chain-indexer-policy`, `chain-indexer-asset`.

1. **`chain-start`** (`chain-indexer-discover`) — bind the chain run. Enqueue **`discover-blocks`** from the saved block height unless every policy shard is leased or retryable asset failures exceed that cap. Schedule the next `chain-start` (60s while busy, 5m when idle).
2. **`discover-blocks`** — Ogmios `nextBlock` from the stored point. A block is committed only after its transactions are read and any new units are enqueued to **`sync-asset`**. Cursor: `block_cursors` (`height`, `slot`, `block_hash`), mirrored on the chain run. The height never resets. A missing row means height `-1`.
3. **`sync-asset`** — datum, metadata, and quantity for units found in a block. Already complete assets are skipped unless the block changes supply.
4. **UI resync** — still **`sync-policy`** for one collection. It does not move the block cursor. The Vercel route inserts the job into `indexer_jobs`.

### Market-indexer (listings, sales, activity, home rollup)

Daily CronJob (`0 0 * * *`): enqueue `{ type: "market-start", cronFlow: true }`.

Queues: `market-indexer`, `market-indexer-item`. Cap: 2 watch addresses at a time.

1. **`market-start`** — bind the market run. Ensure a discover row for every watch address (no dependency on chain-indexer). Read the Kupo tip and claim streams whose `createdSlot` or `spentSlot` is behind `tip - 2160`. Schedule the next `market-start` (**60 seconds** while a lease or window is in flight, **5 minutes** when idle) and enqueue **`rollup`**.
2. **`scan-listings`** — unspent window after `createdSlot`. Enqueues **`scan-listing`**. The slot advances only after that window finishes, and it never rewinds.
3. **`scan-sales`** — one spent window after `spentSlot`. Enqueues **`scan-sale`** and **`scan-activity-tx`**. A decoded listing, asset bid, or collection bid is deleted when its UTxO is spent. A sale row is written only for a classified sale.
4. **`rollup`** — refresh `home_rollups`.

Set on the workers: `KUPO_URL`, `KUPO_API_KEY`, `OGMIOS_URL`, `DATABASE_URL`. Ogmios is required for block discovery. The same Kupo and Ogmios values stay on Vercel for wallet holdings and transaction submit.

`pnpm indexer` runs the worker in-process when `DATABASE_URL` points at a reachable Postgres.

**Pause:** scale `indexer-coordinator` and `indexer-items` to 0. Resume by scaling them back to 1 and 2 and kicking both CronJobs. See [indexer-pause.md](./indexer-pause.md) and [gke.md](./gke.md).

### Cron flow vs on-demand queue jobs

Only jobs in the **cron pipeline** may write **pipeline-owned** run counters, shard seek cursors, discover/market cursors, and the home rollup. On-demand enqueue paths (collection-desk resync) reuse the same handlers but **do not** set `cronFlow`.

**Entry:** Kubernetes CronJobs enqueue `{ type: "chain-start" | "market-start", chain, cronFlow: true }`. Every job those starters enqueue must propagate `cronFlow: true` via `withCronFlow()` in `packages/indexer/src/jobs.ts` — including delayed filler `chain-start` / `market-start`, `discover-blocks`, `finish-policy`, `sync-policy`, `sync-asset`, `scan-*` (coordinators + workers), `rollup`, and chained follow-ups.

Architecture: [indexer-architecture.md](./indexer-architecture.md).

**Rule when adding jobs:** gate pipeline-owned writes with `if (job.cronFlow) { … }`. Do not add per-caller flags like `isResyncFromUi` — new on-demand triggers stay safe by omitting `cronFlow`.

| State | Written when |
| ----- | ------------ |
| `pipeline_runs` (`persistRun`, `bumpRun`) | `cronFlow` only |
| `mint_discover` (phase, nativeOffset, plutusOffset) | `cronFlow` only |
| `policy_shards` seek cursor (`finishPolicyShard`, `idlePolicyShard`) | `cronFlow` only; on-demand releases the lease via `releasePolicyShardLease` |
| `discover_addresses` `createdSlot` / `spentSlot` (`beginMarketCursor`, `advanceMarketCursor`) | `cronFlow` only (`scan-listings`, `scan-sales`) |
| `index_cursors.addressTx` (Blockfrost spent fallback) | `cronFlow` only. Not cleared when `spentSlot` catches up |
| `home_rollups` | `cronFlow` only |
| Collection/catalog data (`collections`, `assets`, listings, offers, sales) | Any job that scans the data |

### Manual collection resync (collection desk)

The **Re-sync** button (`POST /api/collections/[chain]/[policy]/resync`) enqueues `sync-policy` (`resyncMarket: true`, no `cronFlow`) then `sync-market-policy` on the same queue topics. `resyncMarket` is routing only (chain walk → per-policy market replay); pipeline ownership is controlled solely by `cronFlow`.

While `syncStatus` is `queued` or `processing`, `pickPolicy` skips the collection during seek. If a shard lease is already held for that policy, `refresh-policies` re-enqueues `sync-policy` instead of going idle. Stalled leases (>2h) are released by `detectPolicyStalls`.

---

## 6. Preview network (before mainnet scripts)

Local and Vercel Preview: `NEXT_PUBLIC_NETWORK=preview` + `BLOCKFROST_PROJECT_ID_PREVIEW`. Third-party **mainnet** addresses in `VENUE_ADDRESSES` will not have UTxOs on preview; expect the seed catalog plus any Aggro UTxOs at the derived Ask/Bid addresses.

---

## 7. Media

`POST /api/media/upload` scans MIME/magic bytes, rejects scripted SVG, enforces size (logo 1.5 MB, banner 5 MB), stores the bytes in the `media` table, and writes `/media/<id>` on the collection row.

---

Midnight and other Cardano layers are not live. Do not add a second indexer until a native wallet connector exists for that layer. See [cross-chain.md](./cross-chain.md).
