# Pause and resume the indexer

Both pipelines run on GKE. The storefront stays on Vercel and keeps reading Postgres while the workers are scaled down.

## Pause

```bash
kubectl -n aggro scale deploy/indexer-coordinator --replicas=0
kubectl -n aggro scale deploy/indexer-items --replicas=0
```

Scaling the Deployments to 0 stops claim loops. The daily CronJobs can still insert `chain-start` and `market-start`; those rows wait in `indexer_jobs` until a worker is running again. To stop new kicks as well, suspend the CronJobs:

```bash
kubectl -n aggro patch cronjob chain-index -p '{"spec":{"suspend":true}}'
kubectl -n aggro patch cronjob market-index -p '{"spec":{"suspend":true}}'
```

Cursors in `block_cursors`, `policy_shards`, and `discover_addresses` stay where they are. Do not delete those rows to pause.

## Resume

```bash
kubectl -n aggro patch cronjob chain-index -p '{"spec":{"suspend":false}}'
kubectl -n aggro patch cronjob market-index -p '{"spec":{"suspend":false}}'
kubectl -n aggro scale deploy/indexer-coordinator --replicas=1
kubectl -n aggro scale deploy/indexer-items --replicas=2
kubectl -n aggro create job --from=cronjob/chain-index chain-index-now
kubectl -n aggro create job --from=cronjob/market-index market-index-now
```

Both indexers start. Chain discovery continues from `block_cursors` (a missing row is height `-1`). Market venues continue from `discover_addresses`. Setup for a new cluster is [gke.md](./gke.md).
