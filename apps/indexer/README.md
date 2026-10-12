# Indexer worker

Long-running process for the chain-indexer and market-indexer queues. Production runs it on GKE. See [docs/gke.md](../../docs/gke.md).

Fresh databases use the consolidated [initial schema](../../packages/indexer/migrations/001_init.sql).
Run `pnpm db:migrate` after PostgreSQL is ready and before starting the worker;
subsequent runs skip migrations recorded in `schema_migrations`.
This baseline is for fresh databases. A database that already recorded `001_init`
will skip it and will not receive changes folded into that file.

```bash
docker compose -f deploy/docker-compose.yml up -d
DATABASE_URL=postgresql://aggro:aggro@localhost:5432/aggro pnpm db:migrate
DATABASE_URL=postgresql://aggro:aggro@localhost:5432/aggro \
  INDEXER_QUEUES=chain-indexer-discover,chain-indexer-policy,chain-indexer-asset,market-indexer,market-indexer-item \
  PG_POOL_MAX=4 \
  pnpm --filter @aggro/indexer-app exec tsx src/worker.ts
```

`node kick.js chain` and `node kick.js market` enqueue the daily starts. Kubernetes CronJobs run both.
