# Indexer architecture: coordinator + worker queues

Both pipelines use the same pattern: **one queue message fetches a bounded window**, then **fans out to per-item workers** that read the DB first and skip redundant chain I/O.

Full job reference: [indexer-pipelines.md](./indexer-pipelines.md).

## Pattern

```mermaid
flowchart LR
  COORD["Window coordinator<br/>sync-policy / scan-listings / …"]
  WORK["Per-item worker<br/>sync-asset / scan-listing / …"]
  DB[(Postgres)]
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
| **Dedupe** | Policy/address lease + `indexer_jobs` idempotency keys |

## Chain catalog

| Job | Queue | Idempotency |
| --- | ----- | ----------- |
| `sync-policy` | `chain-indexer-policy` | `pol:{chain}:{policyId}:{slot}` |
| `sync-asset` | `chain-indexer-asset` | `asset:{chain}:{unit}:{createdAfter}` |

Window state: `collections.catalog_window` (`pending`).

## Market scans

| Coordinator | Worker | Idempotency |
| ----------- | ------ | ----------- |
| `scan-listings` | `scan-listing` | `list-batch:{chain}:{addr}:{createdAfter}:{batch}` |
| `scan-sales` | `scan-sale` and `scan-activity-tx` | `sale-utxo:…` and `act-tx:{chain}:{addr}:{spendTx}:{window}` |

Window state: `discover_addresses.body` → `createdSlot`, `spentSlot`, and `marketWindow.pending`. Cron cursors only move forward, and only up to `tip - 2160`. A spent window deletes every decoded listing, asset bid, and collection bid.

Workers skip listing writes when the listing row already has the current `runId`. Policy resync (`sync-market-policy`) reuses the same workers with a `policyId` filter and does not move the cron cursors. A cron `scan-activity` message is run as a spent window.

## Cron skip (in progress)

| Pipeline | Skip when |
| -------- | --------- |
| Chain cron + `chain-start` filler | Every policy shard is leased, or retryable asset failures exceed that cap |
| Market cron | Active market leases or open windows already fill `MARKET_PARALLEL` |
| Market `market-start` filler | Same cap (no new claim; filler and rollup still schedule) |

## Recovery

| Stuck state | In-pipeline action |
| ----------- | ------------------ |
| Chain orphan shard | `refresh-policies` auto-resumes; `detectPolicyStalls` releases stale leases |
| Market stream stall | `detectMarketStalls` releases the lease; the stored slot is claimed again |
| Open `catalogWindow` / `marketWindow` | `recover*Window` on next coordinator delivery |
| Retryable failures | Gap-fill fillers (`sync-retry-failures`, `market-retry-failures`) |

No offline reset/backfill scripts are committed. Pause/resume: [indexer-pause.md](./indexer-pause.md).

Implementation: [`packages/indexer/src/jobs.ts`](../packages/indexer/src/jobs.ts), [`packages/indexer/src/market-jobs.ts`](../packages/indexer/src/market-jobs.ts).
