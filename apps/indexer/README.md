# Indexer worker

Long-running process for the chain-indexer and market-indexer queues. Production runs it on GKE. See [docs/gke.md](../../docs/gke.md).

```bash
docker compose -f deploy/docker-compose.yml up -d
DATABASE_URL=postgresql://aggro:aggro@localhost:5432/aggro pnpm db:migrate
DATABASE_URL=postgresql://aggro:aggro@localhost:5432/aggro \
  INDEXER_QUEUES=chain-indexer-discover,chain-indexer-policy,chain-indexer-asset,market-indexer,market-indexer-item \
  PG_POOL_MAX=4 \
  pnpm --filter @aggro/indexer-app exec tsx src/worker.ts
```

`node kick.js chain` and `node kick.js market` enqueue the daily starts. Kubernetes CronJobs run both.
