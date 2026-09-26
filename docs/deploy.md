# Deploy Aggro (mainnet / production)

GitHub: private repo **`benelferink/nft-market`**, default branch **`main`**.
Only **`apps/web`** ships to Vercel. Contracts compile in CI; `packages/contracts/plutus.json` is the committed blueprint.

**What this deploy does today:** browse, index Cardano listings/offers via Blockfrost, CIP-30 connect, collection CMS, cart, UI, and **live Aggro list/buy/offer** (Evolution builder → CIP-30 sign → Blockfrost submit). Production does **not** show the demo seed catalog. Third-party buy/unlist/migrate is still read-only.

**Scripts:** Ask/Bid addresses are derived from `plutus.json` + `SERVICE_ADDRESS` / `DEFAULT_COLLECTION_OWNER`. The indexer watches those automatically. `MARKET_ADDRESSES` is optional extra bech32.

You do **not** run a Cardano node for the default path.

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

| Component | Needed? | Alternatives | Why this |
| --- | --- | --- | --- |
| **GitHub** (`benelferink/nft-market`, private) | Yes, for CI and Vercel git deploys | SourceHut, GitLab, local zip uploads | Vercel + Actions expect GitHub; private keeps scripts and env discussion off the public internet |
| **Vercel** (Next.js, **Node** runtime, Pro recommended) | Yes for the storefront | Fly, Railway, a VPS with Node 20 | App Router + Cron live here; Edge is **not** used (`firebase-admin` and Evolution need Node) |
| **Node 20** + **pnpm 10.17.1** | Yes | npm/yarn | Lockfile and `packageManager` field are pnpm |

Hobby Vercel only allows **daily** crons. `apps/web/vercel.json` is `0 0 * * 0` (Sunday 00:00 UTC). That route only **enqueues** `{ type: "start" }` on the `indexer` Vercel Queue. Trigger `/api/cron/index` with `CRON_SECRET` when you need a scan sooner. `pnpm indexer` drains the same job handlers in-process.

### Cardano chain reads (no node)

| Component | Needed? | Alternatives | Why this |
| --- | --- | --- | --- |
| **Blockfrost** (project id for the **same** network as `NEXT_PUBLIC_NETWORK`) | Yes, for live listings, offers, and wallet holdings | Self-hosted `cardano-node` + **Kupo** (Demeter.run or a Fly VM); Koios; Ogmios + Kupo | HTTP UTxO queries without operating a node. Indexer and holdings pick `BLOCKFROST_PROJECT_ID_MAINNET` when the app is mainnet — they will not silently use a preview key if both are set |
| `cardano-node` + Kupo | **No**, unless Blockfrost rate-limits or you need every script UTxO | Stay on Blockfrost; pay for a higher Blockfrost plan | Operating a node is ops (disk, replay, upgrades). Do not run a node on Vercel. Only add this when the cron 429s |
| Aggro **Ask/Bid** script addresses | Derived from `plutus.json` | Seed catalog (no chain Aggro listings) | `VENUE_ADDRESSES` are **third-party mainnet** desks. Extra watch addresses go in `MARKET_ADDRESSES` (unknown extras decode with the Aggro adapter) |

### Optional CMS

| Component | Needed? | Alternatives | Why this |
| --- | --- | --- | --- |
| **Firebase Admin** (Firestore + Storage) | **Yes on Vercel production.** Per-item listings/offers/sales, CIP-25 asset cache, collection CMS, `index/home` rollup | Postgres | Owner-editable collection settings live on the same `collections/{policyId}` doc as indexer floor/volume. Pages read `index/home` or point queries — not a giant snapshot JSON |

### Wallets, txs, compilers (in the repo, not hosted)

| Component | Needed? | Alternatives | Why this |
| --- | --- | --- | --- |
| **Weld** (`@ada-anvil/weld`) CIP-30 | Yes for Cardano connect | Raw `window.cardano`, Mesh | CIP-30 discovery/connect without Mesh WASM. Bitcoin/Dogecoin will not use this |
| **Evolution SDK** | Yes for unsigned Aggro txs (`POST /api/tx/build`) | Lucid, Mesh | TypeScript, no WASM. CIP-30 `signTx` then `POST /api/tx/submit` |
| **Aiken 1.1.23** Plutus V3 | Yes to compile validators | Plutus Tx, Helios | `packages/contracts`; CI uses `aiken-lang/setup-aiken@v1` |
| **TanStack Virtual** | Activity feed only | Windowing by hand, no virtualize | Long activity lists |
| **next-themes** | Theme toggle | Manual `class` on `<html>` | Matches Tailwind `dark:` + `aggro-theme` in `localStorage` |
| **CoinGecko**, then **Coinbase** | ADA/USD hints | Set `ADA_USD_RATE`; hide USD | Server fetch, 120s revalidate. Not required to boot |

### Compile-time addresses (not env)

`SERVICE_ADDRESS` and `DEFAULT_COLLECTION_OWNER` live in `packages/types/src/constants.ts`. They are **not** read from `.env`. Changing them means a new Aiken parameter set, `aiken build`, committed `plutus.json`, and redeployed scripts. The `.env.example` copies of those strings were removed so Vercel cannot look like it overrides the chain.

---

## 2. Vercel project

1. [Vercel](https://vercel.com) → **Add New** → **Project** → Import **`benelferink/nft-market`**. Install the Vercel GitHub app on that **private** repo if prompted.
2. **Framework Preset:** Next.js.
3. **Root Directory:** `apps/web` (Next.js auto-detect). Cron config must live in `apps/web/vercel.json` — a repo-root `vercel.json` is ignored.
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

| Name | Production value |
| --- | --- |
| `NEXT_PUBLIC_NETWORK` | `mainnet` |
| `BLOCKFROST_PROJECT_ID_MAINNET` | Mainnet project id from [blockfrost.io](https://blockfrost.io) |
| `CRON_SECRET` | Long random string. **Required on mainnet** — the cron route returns 503 without it |
| `MARKET_ADDRESSES` | Optional extra script bech32. Ask/Bid/registry for this network are already derived from the blueprint |
| `FIREBASE_*` | **Required on Vercel** so the queue consumer can write listings/offers/sales and `index/home`. Also CMS + media. |

Do **not** set `NEXT_PUBLIC_BLOCKFROST_PROJECT_ID` on Vercel.

Do **not** put a preview Blockfrost key in Production. The code will ignore `BLOCKFROST_PROJECT_ID_PREVIEW` when the network is mainnet, but mixing keys in one environment is still a footgun.

Firebase private key: paste the PEM with `\n` between lines.

Cron: Vercel sends `Authorization: Bearer $CRON_SECRET` to `GET /api/cron/index` once a week (`0 0 * * 0` in `apps/web/vercel.json`). That handler only `send("indexer", { type: "start" })`. The consumer is `src/app/api/queues/indexer/route.ts` (`queue/v2beta` trigger, 60s slices). Trigger the cron route with the bearer token when you need a scan off-schedule.

Deploy Firestore composite indexes once: `firebase deploy --only firestore:indexes` from `firestore.indexes.json` (optional — page queries use equality filters that auto-index; composites speed ordered policy/seller lookups when an owner account can deploy them).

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
5. Confirm cron: Vercel → Project → Cron Jobs, or `GET /api/cron/index` with the bearer token. Response is `{ queued: true }` (or `{ skipped: true }` from the queue consumer if Blockfrost/Firebase is missing). Watch the `indexer` queue until `index/home` is written.
6. Connect a **mainnet** CIP-30 wallet. A preview wallet is rejected (`walletNetworkError`).
7. Open a known third-party listing (addresses in `VENUE_ADDRESSES`). Holdings on `/wallet/cardano/<addr>` need Blockfrost.
8. Collection settings and media: only after Firebase Admin env is set.
9. Aggro Sign: list/buy/offer from a funded wallet. Confirm `POST /api/tx/build` then the wallet prompt, then `POST /api/tx/submit`. Third-party spends still error.
10. Before locking large value in Aggro scripts: third-party audit, freeze service payment key + default collection owner, `aiken build`, commit `plutus.json`.
11. Confirm `VENUE_CAPABILITIES` still matches watched third-party scripts before enabling a new foreign action.

DNS: point `aggro.pro` at Vercel when you are ready. No origin env var — sitemap, robots, and metadata use the host of the request.

---

## 5. Optional: Blockfrost is not enough

When the cron 429s or you need Kupo’s full script-address view:

1. **Demeter.run** managed node+Kupo, or a **Fly.io** machine with `cardano-node` + Kupo on **mainnet**.
2. Watch Aggro script addresses **and** third-party addresses (including JPG Store).
3. Run `pnpm indexer` (`packages/indexer` tsx worker) with the same `NEXT_PUBLIC_NETWORK=mainnet`, Blockfrost **or** your Kupo adapter (Kupo is not wired today — today the worker still uses Blockfrost and the same Firestore job handlers). If you add Kupo, keep it behind the same `runIndexer` entry.
4. Same Firebase project as the web app. The worker writes per-item docs and `index/home`, not `chain/snapshot.json`.
5. You can disable the Vercel cron if the worker is the indexer.

Until Kupo is implemented, this worker is the same Blockfrost scan as the queue consumer, useful as a process that is not tied to Vercel’s schedule.

---

## 6. Preview network (before mainnet scripts)

Local and Vercel Preview: `NEXT_PUBLIC_NETWORK=preview` + `BLOCKFROST_PROJECT_ID_PREVIEW`. Third-party **mainnet** addresses in `VENUE_ADDRESSES` will not have UTxOs on preview; expect the seed catalog plus any Aggro UTxOs at the derived Ask/Bid addresses.

---

## 7. Media

`POST /api/media/upload` scans MIME/magic bytes, rejects scripted SVG, enforces size (logo 1.5 MB, banner 5 MB), stores in Firebase Storage when configured, writes `/media/<id>` on the collection record.

---

Cross-chain is UTXO-only and not live. Do not add a second indexer until a native wallet connector exists for that chain. See [cross-chain.md](./cross-chain.md).
