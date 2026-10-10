---
name: aggro-indexer
description: >-
  Cardano indexer for Aggro. Chain-indexer and market-indexer both run on GKE
  as Kubernetes CronJobs plus a Postgres job table. Vercel hosts the storefront
  only. One UI collection resync trigger inserts a job. Use when changing indexer
  jobs, crons, queues, resync, sync failures, gap-fill, or pause/resume. Do NOT
  add committed offline CLI scripts for backfill, repair, reset, audit, or
  monitor ticks. Do NOT put indexer crons or queues back on vercel.json.
---

# Aggro indexer

Canonical architecture: [docs/indexer-pipelines.md](../../../docs/indexer-pipelines.md). Cluster: [docs/gke.md](../../../docs/gke.md).

## Production entry points (only these)

| Entry | Trigger | Code |
| ----- | ------- | ---- |
| **Chain cron** | Kubernetes CronJob `chain-index` daily 00:00 UTC | [`kick.ts`](../../../apps/indexer/src/kick.ts) enqueues `chain-start` |
| **Market cron** | Kubernetes CronJob `market-index` daily 00:00 UTC | [`kick.ts`](../../../apps/indexer/src/kick.ts) enqueues `market-start` |
| **Workers** | Deployments `indexer-coordinator` and `indexer-items` | [`worker.ts`](../../../apps/indexer/src/worker.ts) → `processIndexerJob` |
| **UI resync** | `POST /api/collections/[chain]/[policy]/resync` | [`resync-collection.ts`](../../../packages/indexer/src/resync-collection.ts) inserts `indexer_jobs` |

Fillers (`chain-start` / `market-start` every 60s while work is in flight, otherwise 5 min) and all follow-on jobs are enqueued **from these pipelines** with `cronFlow: true`. Gap-fill (`sync-retry-failures`, `market-retry-failures`) runs inside the same pipelines.

Postgres is the catalog, CMS, media store, and job queue. `DATABASE_URL` on Vercel is the public pooler. Workers use the in-cluster primary.

## Do not commit

- **Offline CLIs in `packages/indexer/src/`** — no backfill, reset, pause, audit, or verify scripts in the repo.
- **Entire `.monitor/` directory** — gitignored. Includes the resume watcher (`tick.sh`, `watch.ts`), `watch.jsonl`, baselines, and any local ops output. **Keep these on disk locally**; never add to git.
- **Indexer crons or queue consumers on `apps/web`.** Both pipelines run on GKE.

## Agents: when fixing indexer issues

1. Prefer **in-pipeline** fixes: workers, gap-fill, stall heal, completeness gates in `jobs.ts` / `market-jobs.ts`.
2. For catalog gaps on one collection, use **UI resync** (chain-only) — not a new backfill script.
3. For retryable failures, use **`index_sync_failures` + gap-fill** — not offline unit retry batches.
4. Pause by scaling the GKE Deployments to 0. Do not add a committed pause CLI.
5. Never commit `.monitor/*` backfill or watch output.
6. Both pipelines stay scheduled. Do not turn market-indexer off.

## Change verification

- Trace the full job lifecycle for the affected behavior: producer/trigger,
  persisted job, claim/lease, worker, database writes, retries or gap-fill,
  completion state, and the UI/API that observes the result. Check both
  scheduled and on-demand flows when they share code.
- Exercise idempotency, duplicate delivery, retryable and terminal failure,
  stale leases/cursors, and partial progress as applicable. Verify transaction
  boundaries and `cronFlow` propagation for every new follow-on job.
- For schema or query changes, inspect migration compatibility, constraints,
  indexes, transaction scope, and production-sized query behavior. Update the
  architecture/runbook docs when operational behavior changes. Respect the
  existing prohibition on committed offline repair scripts and `.monitor/`
  artifacts.
- Run focused job/database tests and relevant package/type checks. Review
  authorization of resync endpoints, input bounds, SQL parameterization, and
  sensitive payloads in logs whenever the change crosses those boundaries.

## Related skills

- [aggro-deploy](../../../.cursor/skills/aggro-deploy/SKILL.md) — Vercel storefront, GKE env, prod deploy
