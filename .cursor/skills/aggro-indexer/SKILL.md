---
name: aggro-indexer
description: >-
  Cardano indexer for Aggro: two Vercel cron pipelines (chain + market) and one
  UI collection resync trigger. Use when changing indexer jobs, crons, queues,
  resync, sync failures, gap-fill, or pause/resume. Do NOT add committed offline
  CLI scripts for backfill, repair, reset, audit, or monitor ticks.
---

# Aggro indexer

Canonical architecture: [docs/indexer-pipelines.md](../../../docs/indexer-pipelines.md). Pause/resume: [docs/indexer-pause.md](../../../docs/indexer-pause.md).

## Production entry points (only these)

| Entry | Route / trigger | Code |
| ----- | --------------- | ---- |
| **Chain cron** | `GET /api/cron/chain-index` (daily 00:00 UTC) | [`jobs.ts`](../../../packages/indexer/src/jobs.ts) via queue consumer |
| **Market cron** | `GET /api/cron/market-index` (daily 00:00 UTC) | [`market-jobs.ts`](../../../packages/indexer/src/market-jobs.ts) via queue consumer |
| **UI resync** | `POST /api/collections/[chain]/[policy]/resync` | [`resync-collection.ts`](../../../packages/indexer/src/resync-collection.ts) |

Fillers (`chain-start` / `market-start` every 60s while work is in flight, otherwise 5 min) and all follow-on queue jobs are enqueued **from these pipelines** with `cronFlow: true`. Gap-fill (`sync-retry-failures`, `market-retry-failures`) runs inside the same pipelines.

## Do not commit

- **Offline CLIs in `packages/indexer/src/`** — no backfill, reset, pause, audit, or verify scripts in the repo.
- **Entire `.monitor/` directory** — gitignored. Includes the resume watcher (`tick.sh`, `watch.ts`), `watch.jsonl`, baselines, and any local ops output. **Keep these on disk locally**; never add to git.

## Local watcher (post-re-go)

After crons are re-enabled, run ticks locally:

```bash
.monitor/tick.sh          # append one resume snapshot to .monitor/watch.jsonl
# or loop every 5m:
while true; do .monitor/tick.sh; sleep 300; done
```

The tick checks mint-offset direction, `retryableTotal`, aggregation counts for needing-sync and indexed collections, and home `listingCount` / `collectionCount` / `saleCount`. It does not scan collection stubs. Watcher code lives under `.monitor/` only — not in `packages/indexer/src/`.

If one-off Firestore repair is needed, use **Vercel logs + Firestore console**, or call existing helpers in [`firebase.ts`](../../../packages/indexer/src/firebase.ts) (`releaseIndexerLocks`, `resetMarketIndexerState`, `recordSyncFailure`) from an **ephemeral local REPL** — do not add a new committed script unless it becomes a production entry point (cron, API, or queue worker).

## Agents: when fixing indexer issues

1. Prefer **in-pipeline** fixes: workers, gap-fill, stall heal, completeness gates in `jobs.ts` / `market-jobs.ts`.
2. For catalog gaps on one collection, use **UI resync** (chain-only) — not a new backfill script.
3. For retryable failures, use **`indexSyncFailures` + gap-fill** — not offline unit retry batches.
4. Pause/resume via **Vercel cron PATCH** and `.monitor/PAUSED` — not committed pause CLIs.
5. Never commit `.monitor/*` backfill or watch output.

## Related skills

- [aggro-deploy](../../../.cursor/skills/aggro-deploy/SKILL.md) — Vercel crons, env, prod deploy
