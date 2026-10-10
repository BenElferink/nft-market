---
name: aggro-deploy
description: >-
  Mainnet and production deploy for Aggro: private GitHub benelferink/nft-market,
  Vercel Node storefront, GKE Autopilot Postgres plus chain-indexer and
  market-indexer, Demeter Kupo, optional Ogmios (Kupmios) for txs, Evolution + CIP-30.
  Use when changing deploy docs, .env.example, apps/web/vercel.json, CI, Blockfrost keys,
  KUPO_URL, OGMIOS_URL, DATABASE_URL, or production/mainnet instructions.
---

# Aggro production / mainnet

Canonical steps: [docs/deploy.md](../../../docs/deploy.md). Cluster: [docs/gke.md](../../../docs/gke.md). Env names: [`.env.example`](../../../.env.example).

Repo will live at **`github.com/benelferink/nft-market`** (private), branch **`main`**. Only `apps/web` deploys to Vercel. Indexer workers deploy from [apps/indexer/Dockerfile](../../../apps/indexer/Dockerfile).

## Do not

- Do not run `cardano-node` on **Vercel** or as part of the indexer image. Kupo/Ogmios are Demeter HTTP/WebSocket ports.
- Do not bulk-index with Blockfrost (429s). Indexer jobs call Demeter Kupo.
- Do not put asset id arrays on the collection row. Assets are rows in `assets` with `policy_id`.
- Do not let CMS writes overwrite chain fields (`floorLovelace`, `assetsComplete`, `catalogEtag`, …). `mergeCollectionCms` keeps them.
- Do not set `NEXT_PUBLIC_BLOCKFROST_PROJECT_ID` on Vercel.
- Do not read `SERVICE_ADDRESS` from env.
- Do not put indexer crons or queues in `apps/web/vercel.json`.
- Catalog, CMS, media, and the job queue are Postgres (`DATABASE_URL`). Do not add a second store.

## Required production env

Vercel (storefront) and the GKE indexer secret both need:

- `NEXT_PUBLIC_NETWORK=mainnet`
- `KUPO_URL`, `KUPO_API_KEY` — Demeter Kupo Port (indexer + wallet holdings)
- `DATABASE_URL`
- `DATABASE_SSL_CA`

Vercel only:

- `PG_POOL_MAX=1`
- Do not set `DATABASE_SSL_SERVERNAME` (the pooler IP is not on the certificate)

Workers only:

- `DATABASE_SSL_SERVERNAME=aggro-pg-rw.aggro.svc`
- `OGMIOS_URL` — required for block discovery

Optional: `OGMIOS_URL` + `OGMIOS_API_KEY` on Vercel (Demeter Ogmios → Evolution Kupmios for tx build/submit). If unset, Blockfrost is still used for txs. `BLOCKFROST_PROJECT_ID_MAINNET`, `ADA_USD_RATE`.

## Vercel

Root Directory is **`apps/web`**. `vercel.json` has no crons and no queue consumers. **Node runtime**, not Edge.

## Sign

`evaluateSubmit` → `POST /api/tx/build` (Evolution + Kupmios or Blockfrost) → CIP-30 `signTx` → `POST /api/tx/submit`. Kupo alone cannot submit or evaluate scripts.

## Indexer

Chain-indexer and market-indexer both run on GKE. CronJobs `chain-index` and `market-index` fire daily at 00:00 UTC. Fillers re-enqueue `chain-start` and `market-start`. One coordinator replica claims `chain-indexer-discover`. Item workers claim `chain-indexer-asset` and `market-indexer-item`.

Each message is one address or one policy and one slot window. Cursors are per address and per policy, so a later cron does not start again at slot 1. Market scans do not wait for chain-indexer to finish. A missing `block_cursors` row means height `-1`.

Storefront reads `home_rollups`, `collections`, `assets`, and listing/offer/sale queries through `DATABASE_URL`.

## Cron flow (`cronFlow`) vs on-demand queue jobs

Crons enqueue `{ type: "chain-start" | "market-start", cronFlow: true }`. **Every** follow-on job the pipeline enqueues must propagate `cronFlow` via `withCronFlow()` in `packages/indexer/src/jobs.ts`.

**Only when `job.cronFlow`:** `persistRun`, `bumpRun`, `finishPolicyShard`, `idlePolicyShard`, mint-discover cursor (phase + offsets), market/discover cursors, global stale listing cleanup, home rollup.

On-demand jobs (collection-desk resync) omit `cronFlow`. Gate new pipeline writes with `if (job.cronFlow)`.

Full table: [docs/deploy.md §5 — Cron flow vs on-demand queue jobs](../../../docs/deploy.md).

## Change verification and operational safety

- Trace configuration changes across local examples, CI, Vercel, GKE
  manifests/secrets, runtime consumers, and deployment/runbook documentation.
  Verify which environment owns each variable; do not copy secrets into tracked
  examples, command output, screenshots, or logs.
- For build or runtime changes, run the relevant build/type/lint checks and
  inspect the generated deployment configuration. For data or service changes,
  verify both the storefront and worker side where applicable.
- Review least privilege, secret exposure, network boundaries, TLS settings,
  rollback/recovery steps, and whether a change alters production traffic.
  Keep deploys, migrations, secret updates, and production mutations behind the
  user's existing authorization; a code-change request alone is not permission
  to perform a live operation.
- Update operational docs and examples with changed behavior. Never claim a
  deployment, smoke test, secret audit, or rollback check ran unless it did.
