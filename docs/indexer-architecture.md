# Indexer architecture: coordinator + worker queues

Both pipelines use the same pattern: **one queue message fetches a bounded window**, then **fans out to per-item workers** that read the DB first and skip redundant chain I/O.

Full job reference: [indexer-pipelines.md](./indexer-pipelines.md).

## Pattern

```mermaid
flowchart LR
  COORD["Window coordinator<br/>sync-policy / scan-listings / …"]
  WORK["Per-item worker<br/>sync-asset / scan-listing / …"]
  DB[(Firestore)]
  CHAIN[Kupo / Koios]

  COORD --> CHAIN
  COORD -->|"pending count"| DB
  COORD --> WORK
  WORK --> DB
  WORK -->|"skip if indexed"| WORK
  WORK --> CHAIN
  WORK -->|"last item"| COORD
```

| Layer | Responsibility |
| ----- | -------------- |
| **Coordinator** | One Kupo/Koios window per message; set `catalogWindow` or `marketWindow.pending`; enqueue workers |
| **Worker** | Idempotent per item; DB short-circuit; persist; decrement pending; last worker advances cursor |
| **Dedupe** | Policy/address lease + Vercel Queue idempotency keys |

## Chain catalog

| Job | Queue | Idempotency |
| --- | ----- | ----------- |
| `sync-policy` | `chain-indexer-policy` | `pol:{chain}:{policyId}:{slot}` |
| `sync-asset` | `chain-indexer-policy` | `asset:{chain}:{unit}:{createdAfter}` |

Window state: `collections/{id}.catalogWindow.pending`.

## Market scans

| Coordinator | Worker | Idempotency |
| ----------- | ------ | ----------- |
| `scan-listings` | `scan-listing` | `list-utxo:{chain}:{addr}:{tx}:{ix}:{window}` |
| `scan-sales` | `scan-sale` | `sale-utxo:…` |
| `scan-activity` | `scan-activity-tx` | `act-tx:{chain}:{addr}:{spendTx}:{window}` |

Window state: `index/{chain}-discover.addresses[addr].marketWindow.pending`.

Workers skip listing writes when the listing doc already has the current `runId`. Policy resync (`sync-market-policy`) reuses the same workers with a `policyId` filter.

## Cron skip (in progress)

| Pipeline | Skip when |
| -------- | --------- |
| Chain cron + `chain-start` filler | Any policy shard holds `leaseUntil` |
| Market cron | Any address mid `listings`/`sales`/`activity` or `marketLeaseUntil` |
| Market `market-start` filler | Same (no new claim; filler + rollup still schedule) |

## Recovery

| Stuck state | Script |
| ----------- | ------ |
| Chain shard lease / `{ skipped }` | `reset-chain-indexer.ts --apply` |
| Market mid-cycle / `{ skipped }` | `reset-market-indexer.ts --apply` |
| Open `catalogWindow` / `marketWindow` | Next coordinator run recovers via `recover*Window`; or reset scripts |

Implementation: [`packages/indexer/src/jobs.ts`](../packages/indexer/src/jobs.ts), [`packages/indexer/src/market-jobs.ts`](../packages/indexer/src/market-jobs.ts).
