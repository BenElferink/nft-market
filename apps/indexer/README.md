# Indexer worker

Same code as `packages/indexer`. Default production does **not** use this process: Vercel Cron hits `GET /api/cron/chain-index` and `GET /api/cron/market-index` (no Cardano node).

Use this long-running entry when you outgrow Vercel’s schedule or Blockfrost rate limits - see `docs/deploy.md` (optional Demeter/Fly). Today the worker still speaks Blockfrost, not Kupo.

```bash
pnpm --filter @aggro/indexer start
```

Needs `NEXT_PUBLIC_NETWORK` and the matching `BLOCKFROST_PROJECT_ID_*`. On mainnet also set `CRON_SECRET` if you still expose the HTTP cron.
