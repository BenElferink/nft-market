# Indexer pause and resume

Production indexer was paused on **28 Sep 2026** to stay under Firebase billing limits. The storefront keeps serving cached catalog data from Firestore; only the Kupo walk and Firebase writes stop.

**Initial pause attempt (reverted):** [`8664c4f`](https://github.com/BenElferink/nft-market/commit/8664c4ff86c7961969c87a978ba3c3d90e603871) — added `INDEXER_HALTED` env guard. That was unnecessary; Vercel-native controls below are sufficient.

---

## Why queues kept running after 8664c4f

Vercel Queues **pin messages to the deployment that published them**. Removing `experimentalTriggers` from a new deploy stops *new* consumers on that deploy, but **older production deployments keep receiving callbacks** until you delete them or their messages expire.

Logs showed work on `dpl_KX7BnvKmXjGLcLJe4bUkEA3YpjHW` and `dpl_214n6uyxNYgfLqdajsJp9JcjB3xQ`, not the pause deploy. See [Vercel Queues — Stopping deliveries to a deployment](https://vercel.com/docs/queues/concepts#stopping-deliveries-to-a-deployment).

---

## How to pause (Vercel-native)

### 1. Crons

**Dashboard:** Project → **Settings** → **Cron Jobs** → **Disable Cron Jobs**.

No env var or application code required. Disabled crons stay listed but do not fire.

### 2. Queues

There is **no dashboard “pause queues” toggle**. Push-mode consumers are registered via `experimentalTriggers` in `apps/web/vercel.json`.

To stop compute immediately:

1. **Deploy without `experimentalTriggers`** (remove the `functions` block), **or** promote that deployment to production.
2. **Delete old production deployments** that still had queue consumers:

```bash
cd apps/web
vercel link --yes --project nft-market --scope yulegent
vercel rm dpl_<old-id> ... --yes   # every prior prod deploy except the paused one
```

Vercel stops invoking deleted deployments immediately. Pending messages expire (indexer retention is 20 minutes).

### 3. Firestore run state (resume-safe)

Before pausing, release in-flight leases so resume does not wait on stale workers. Cursors and `queueGeneration` are preserved.

```bash
pnpm exec tsx packages/indexer/src/pause-indexer.ts
```

---

## Firestore state at pause

| Field | Value |
| ----- | ----- |
| **runId** (legacy) | `cardano-1790522804057` |
| **phase** | `catalog` |
| **queueGeneration** (legacy) | `v2:cardano-1790522804057` |
| **Discover addresses** | 48 (leases cleared) |
| **Policy shards** | 3 (leases + idle cleared) |

On resume, `chain-start` / `market-start` create or reuse runs in `index/cardano-chain-run` and `index/cardano-market-run` and continue from saved cursors.

---

## How to resume

1. **Re-enable crons:** Dashboard → Settings → Cron Jobs → enable, **or** restore the `crons` block in `apps/web/vercel.json` (`chain-index` and `market-index`, both hourly for now).
2. **Re-enable queue consumers:** Restore `experimentalTriggers` in `apps/web/vercel.json` for `chain-indexer-discover`, `chain-indexer-policy`, and `market-indexer`.
3. **Deploy** production.
4. **Delete old production deployments** that still had the unified `indexer-*` queue consumers (see §2 above).
5. Confirm:
   - `GET /api/cron/chain-index` with `Authorization: Bearer $CRON_SECRET` returns `{ queued: true, pipeline: "chain" }`
   - `GET /api/cron/market-index` with `Authorization: Bearer $CRON_SECRET` returns `{ queued: true, pipeline: "market" }`
6. Optional: run `pause-indexer.ts` once more before step 3 if any leases were set during testing.

After market scan is fully caught up, change the **market-index** cron schedule from `0 * * * *` to `* * * * *` in `apps/web/vercel.json`.

---

## Firestore consistency audit

While paused (or after resume), you can scan production Firestore for collection/asset/index drift without running the indexer:

```bash
pnpm exec tsx packages/indexer/src/audit-firestore.ts
```

Requires Firebase admin env vars (`FIREBASE_PROJECT_ID`, `FIREBASE_CLIENT_EMAIL`, `FIREBASE_PRIVATE_KEY`) from `.env` or Vercel. The script prints JSON: asset/collection counts, home rollup vs DB listing totals, `assetCount` mismatches, and pause run state (leases, cursors). It is read-only.

After deploying the datum-resolution fix, re-sync live marketplace listings from Kupo (default) or patch existing Firestore rows:

```bash
# Re-index all unspent Flipr / CNFT.io / Genesis House / Tokhun listings with correct prices
pnpm exec tsx packages/indexer/src/repair-listing-prices.ts

# Also walk existing Firestore rows (uses Kupo for spent checks, not Blockfrost script lookups)
pnpm exec tsx packages/indexer/src/repair-listing-prices.ts --repair-existing

# Preview only
pnpm exec tsx packages/indexer/src/repair-listing-prices.ts --dry-run
```

By default this re-scans unspent UTxOs at each affected venue address. Pass `--repair-existing` to also update/delete stored rows under 5 ₳ for those venues.

After deploying the `listedAt` / `soldAt` read-path fix, backfill existing Firestore rows from on-chain UTxO creation slots (requires Firebase admin env, `KUPO_URL`, and Blockfrost from `.env` or Vercel):

```bash
# Preview counts
pnpm indexer:repair-listed-at -- --dry-run

# Backfill listings from Kupo slots (+ Blockfrost tx fallback), refresh index/home
pnpm indexer:repair-listed-at

# Listings only (live listing cards)
pnpm indexer:repair-listed-at -- --listings-only

# Legacy: copy listedAtMs -> listedAt only (index time, not on-chain)
pnpm indexer:repair-listed-at -- --from-ms
```

---

## Notes

- **Do not** use `INDEXER_HALTED` — removed from Vercel production env.
- **Do not** bump `CHAIN_QUEUE_GENERATION` or `MARKET_QUEUE_GENERATION` on resume — that orphans saved cursors.
- **Storefront** still reads Firestore while paused; data goes stale until indexing resumes.
- General indexer architecture: [deploy.md §5](./deploy.md#5-indexer-two-pipelines-on-vercel-cron--queues).
