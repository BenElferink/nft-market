# Indexer pause and resume

**Paused 5 Oct 2026. Resume on or after 10 Oct 2026.** Firebase read quota was exceeded while chain block discovery was starting. Crons are disabled and this deploy has no queue consumers, so fillers cannot keep reading Firestore. The storefront keeps serving cached catalog data.

On resume, restore **chain-only** consumers in [`apps/web/vercel.json`](../apps/web/vercel.json): `chain-indexer-discover`, `chain-indexer-policy`, and `chain-indexer-asset`. Leave the market cron and market queues unscheduled. Re-enable crons with the PATCH below, delete the pause deployment's predecessors, then kick `GET /api/cron/chain-index` once. Do not reset the block cursor.

The 28 Sep 2026 pause below is the earlier billing pause. Its steps are the same procedure.

**Initial pause attempt (reverted):** [`8664c4f`](https://github.com/BenElferink/nft-market/commit/8664c4ff86c7961969c87a978ba3c3d90e603871) — added `INDEXER_HALTED` env guard. That was unnecessary; Vercel-native controls below are sufficient.

---

## Why queues kept running after 8664c4f

Vercel Queues **pin messages to the deployment that published them**. Removing `experimentalTriggers` from a new deploy stops *new* consumers on that deploy, but **older production deployments keep receiving callbacks** until you delete them or their messages expire.

Logs showed work on `dpl_KX7BnvKmXjGLcLJe4bUkEA3YpjHW` and `dpl_214n6uyxNYgfLqdajsJp9JcjB3xQ`, not the pause deploy. See [Vercel Queues — Stopping deliveries to a deployment](https://vercel.com/docs/queues/concepts#stopping-deliveries-to-a-deployment).

---

## How to pause (Vercel-native)

### 1. Crons

**Dashboard:** Project → **Settings** → **Cron Jobs** → **Disable Cron Jobs**.

**API / CLI auth** (no `vercel.json` change or redeploy):

```bash
# Disable (sets crons.disabledAt on the project)
curl -X PATCH "https://api.vercel.com/v1/projects/<project-id>/crons?teamId=<team-id>" \
  -H "Authorization: Bearer $VERCEL_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"enabled": false}'

# Re-enable after migration / backfill
curl -X PATCH "https://api.vercel.com/v1/projects/<project-id>/crons?teamId=<team-id>" \
  -H "Authorization: Bearer $VERCEL_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"enabled": true}'
```

For `nft-market`: project `prj_39lg4pGgePRDQ0oiHCKkhC0QqSQS`, team `team_3GVES5fsdoRC0Tby8vFJkpSs`. Verify with `GET /v9/projects/<id>` — `crons.disabledAt` is set when paused.

No env var or application code required. Disabled crons stay listed but do not fire. **`vercel crons ls` has no disable subcommand** — use dashboard or the PATCH above.

**Cron-only pause:** disabling crons stops the daily 00:00 UTC kickoff. In-flight queue work and fillers may still run until idle — clear stale leases in Firestore if needed (§3).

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

Use [`releaseIndexerLocks`](../../packages/indexer/src/firebase.ts) (exported from `@aggro/indexer`) from an ephemeral local Node session with Firebase admin env — **no committed pause/reset CLI**. It clears policy-shard leases, discover leases, and open window pending counters without bumping `queueGeneration`.

If the market cron keeps returning `{ skipped: ["cardano"] }` after queue consumers were deleted, call [`resetMarketIndexerState`](../../packages/indexer/src/firebase.ts) — sets watch venues to `wait`, clears leases. **Does not** bump `queueGeneration`.

If the chain indexer stalls after queue consumers were deleted, call [`resetChainIndexerState`](../../packages/indexer/src/firebase.ts) — clears shard/discover leases; preserves mint-discover cursor and policy seek cursors. Does **not** modify market fields on discover addresses.

Prefer **in-pipeline stall heal** (`detectPolicyStalls`, `detectMarketStalls`, orphan shard auto-resume) before manual Firestore resets. See [indexer-pipelines.md § Recovery](./indexer-pipelines.md#recovery-in-pipeline-only).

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

## How to resume (controlled procedure)

Deploy pipeline fixes **before** re-enabling crons and queue consumers. After the Sep 2026 reliability fixes:

- **Chain:** orphan policy shards (`currentPolicy` + expired lease) auto-resume via `refresh-policies` — preserve chain cursors.
- **Market:** resume-first claiming prioritizes in-progress venues (`listings`/`sales`/`activity`) over new `wait` promotions; use `resetMarketIndexerState` only if venues remain stuck after deploy.
- Chain discover pauses when all four policy shards are busy (unchanged).

### 1. Deploy code fixes

Merge and deploy the indexer pipeline fixes to production (market deadlock, discover backpressure, 4 policy shards, batched `sync-asset`).

### 2. Reset stale pipeline state (if needed)

Release in-flight leases without bumping `queueGeneration`. Call `releaseIndexerLocks` / `resetMarketIndexerState` / `resetChainIndexerState` from [`firebase.ts`](../../packages/indexer/src/firebase.ts) via ephemeral local Node — see §3.

**Market:** if venues are stuck at `listings`/`sales`/`activity` while others remain at `wait`, reset market pipeline state so resume-first claiming can re-walk cleanly. Sets watch venues to `wait` (optionally reset `marketCursor` to `1` for a clean re-walk).

**Chain (usually skip):** orphan shard auto-recovery preserves `currentPolicy`, shard `after`, and mint-discover cursors. Manual chain reset only if stall persists **> 30 min** after crons and queues are live.

After deploying script-list discovery (replacing Koios `asset_list`), reset the mint-discover cursor — legacy `offset` values are incompatible with the new dual-cursor schema. Set `index/cardano-mint-discover` to `{ phase: "native", nativeOffset: 0, plutusOffset: 0 }` in Firestore, or rely on the automatic legacy migration (resets to native phase at offset 0 when `phase` is absent).

### 3. Restore Vercel crons and queue consumers

**Re-enable crons** via dashboard (**Enable Cron Jobs**) or `PATCH /v1/projects/<id>/crons` with `{"enabled": true}`. No redeploy needed if `apps/web/vercel.json` already lists the jobs.

If queue consumers were removed during pause, restore `apps/web/vercel.json` and redeploy:

- `crons`: `chain-index` and `market-index` daily at 00:00 UTC (`0 0 * * *`)
- `experimentalTriggers` on all three queue routes: `chain-indexer-discover`, `chain-indexer-policy`, `market-indexer`

Deploy from the repo root (`apps/web` is the Vercel root directory).

### 4. Delete old production deployments

Remove every prior production deployment that still registered queue consumers (see §2 above). Vercel stops invoking deleted deployments immediately.

### 5. Confirm crons and first cycle

```bash
curl -s -H "Authorization: Bearer $CRON_SECRET" https://<prod>/api/cron/chain-index
curl -s -H "Authorization: Bearer $CRON_SECRET" https://<prod>/api/cron/market-index
```

Expect `{ queued: true, pipeline: "chain" }` / `{ queued: true, pipeline: "market" }` (or `{ skipped: ["cardano"] }` while a shard lease is briefly held).

**Watch the first ~2–4 hours:**

| Signal | Healthy |
| ------ | ------- |
| Market venues | Progress `wait → listings → sales → activity → done`; **≥ 1 venue reaches `sales` within ~2 h** after market reset |
| Resume-first | No new `wait → listings` claims while other venues remain in tier A (`listings`/`sales`/`activity`) |
| `inProcess` with 0 leases | Always false when no active leases or pending window workers |
| Chain orphans | `orphanedPolicyShards` log clears within ~1 filler cycle (~15 min); assets climbing without manual chain reset |
| `blocked` (chain monitor) | False when only stale `currentPolicy` (no active lease) |
| Koios discover pages / 15 min | Near 0 when all 4 policy shards are busy |
| New assets / 15 min | Climbing (batched sync-asset + 4 shards) |

Optional: call `releaseIndexerLocks` once more before step 3 if any leases were set during testing.

---

## Notes

- **Do not** use `INDEXER_HALTED` — removed from the codebase and Vercel env; use dashboard/API cron disable instead.
- **Do not** bump `CHAIN_QUEUE_GENERATION` or `MARKET_QUEUE_GENERATION` on resume — that orphans saved cursors (unrelated to **orphan policy shards**, which are recovered automatically).
- **Do not** commit offline backfill/repair/reset/monitor CLIs — see [aggro-indexer skill](../.cursor/skills/aggro-indexer/SKILL.md).
- **Chain vs market reset:** rely on orphan auto-resume for chain; use `resetMarketIndexerState` only when prod had abandoned mid-phase venues.
- **Storefront** still reads Firestore while paused; data goes stale until indexing resumes.
- General indexer architecture: [deploy.md §5](./deploy.md#5-indexer-two-pipelines-on-vercel-cron--queues).
- Cron vs on-demand queue jobs (`cronFlow` drilldown): [deploy.md §5 — Cron flow vs on-demand queue jobs](./deploy.md#cron-flow-vs-on-demand-queue-jobs).
