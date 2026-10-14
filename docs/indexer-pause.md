# Pause and resume indexing

The Go API remains running in `public` and reads the committed catalog while the two `cardano` workers pause. Select and verify the intended cluster before these commands:

```bash
make gke-credentials
kubectl --context gke_ben-gcloud_us-central1_aggro -n cardano scale deploy/chain-indexer deploy/market-indexer --replicas=0
```

Queued jobs, durable window membership and cursors remain in PostgreSQL. In-flight claims expire; fencing prevents a late worker from committing after replacement. Do not delete cursor, window, item or queue tables to pause. There are no storefront worker crons.

Resume using the same verified context:

```bash
kubectl --context gke_ben-gcloud_us-central1_aggro -n cardano scale deploy/chain-indexer deploy/market-indexer --replicas=1
make status
```

Each process verifies the provider network/checkpoint and kicks its own pipeline at startup. Claim recovery continues from recorded progress and repairs durable failed deliveries. Restore verification must already exist before initial backfill; see [GKE operations](gke.md).
