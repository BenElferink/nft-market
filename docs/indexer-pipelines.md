# Indexer pipelines: queues, chain reads, and Firestore writes

Two independent **cron → Vercel Queue → `processIndexerJob`** pipelines index Cardano catalog data and market data. Each queue message does **one bounded unit of work** (one Koios page, one Kupo slot window, one policy seek page, one venue step). Results are processed **inside that consumer**; the job enqueues **follow-up messages** to continue pagination — there is no separate “raw fetch queue” that fans out individual UTxOs.

Implementation: [`packages/indexer/src/jobs.ts`](../packages/indexer/src/jobs.ts), [`packages/indexer/src/kupo.ts`](../packages/indexer/src/kupo.ts), [`packages/indexer/src/schedule.ts`](../packages/indexer/src/schedule.ts).

Related: [deploy.md §5](./deploy.md#5-indexer-two-pipelines-on-vercel-cron--queues), [indexer-pause.md](./indexer-pause.md).

---

## Overview

```mermaid
flowchart TB
  subgraph cron [Vercel Crons]
    CC["GET /api/cron/chain-index<br/>hourly"]
    CM["GET /api/cron/market-index<br/>every 5 min"]
  end

  subgraph qChain [chain-indexer queues]
    QD["chain-indexer-discover"]
    QP["chain-indexer-policy"]
  end

  subgraph qMarket [market-indexer queue]
    QM["market-indexer"]
  end

  subgraph chain [Blockchain APIs]
    KUPO["Demeter Kupo<br/>matches, datums, tip"]
    KOIOS["Koios<br/>asset_list, asset_info, script_info"]
    BF["Blockfrost fallback<br/>datums, historic sales"]
  end

  subgraph fs [Firestore]
    RUN["index/*-run"]
    DISC["index/*-discover"]
    SHARD["index/*-policy-shards"]
    MINT["index/*-mint-discover"]
    CUR["index/*-cursor"]
    HOME["index/*-home"]
    CAT["collections/*, assets/*"]
    MKT["listings/*, offers/*, sales/*, activity/*"]
  end

  CC -->|"chain-start + cronFlow<br/>(skip if in-process)"| QD
  CM -->|"market-start + cronFlow<br/>(skip if in-process)"| QM

  QD --> KUPO
  QD --> KOIOS
  QP --> KUPO
  QP --> KOIOS
  QM --> KUPO
  QM --> BF

  QD --> RUN
  QD --> MINT
  QD --> SHARD
  QD --> CAT
  QP --> RUN
  QP --> SHARD
  QP --> CAT
  QM --> RUN
  QM --> DISC
  QM --> CUR
  QM --> HOME
  QM --> MKT
  QM --> CAT
```

| Pipeline | Cron | Queues | Run doc | Parallelism |
| -------- | ---- | ------ | ------- | ----------- |
| **Chain** | Hourly | `chain-indexer-discover`, `chain-indexer-policy` | `index/{chain}-chain-run` | 2 policy shards; mint discover is serial |
| **Market** | Every 5 minutes | `market-indexer` | `index/{chain}-market-run` | 1 watch address at a time (`listings → sales → activity`) |

Both pipelines share **`index/{chain}-discover`** (per-address cursors). Chain jobs use catalog fields; market jobs use `market` / `marketCursor` on the same address rows.

---

## Pagination model (important)

There is **no** “download everything, then enqueue one message per row” pattern for Kupo.

| Source | Unit per queue message | In-message processing | Next message |
| ------ | ---------------------- | --------------------- | ------------ |
| Koios `asset_list` | 500 rows | Extract policy ids, stub collections | `discover-mints` at `offset + 500` |
| Firestore policy seek | 30 collections (`POLICY_SEEK_PAGE`) | Pick one policy needing sync | `refresh-policies` seek or `sync-policy` |
| Kupo policy catalog | **10M slots** (`POLICY_SLOT_WINDOW`) | All unspent matches in window → assets | `sync-policy` with next `createdAfter` |
| Kupo venue listings | **2M slots** (`MARKET_SLOT_WINDOW`) | All unspent UTxOs at address → listings/offers | Same address, next slot window, or next step |
| Kupo venue sales/activity | **2M slots** spent window | Classify spends, optional tx fetch | Same pattern |
| Blockfrost sales fallback | 25 txs (`scanHistoricPage`) | Walk tx inputs for sales | Re-enqueue sales step |

Kupo returns **all matches for the slot window in one HTTP response** (no Kupo-side page cursor inside a window). Large windows are split across **multiple queue deliveries**, not smaller sub-queues.

Within a single job, extra chain calls happen **inline** (e.g. `/datums/{hash}` per match, `/matches/{txHash}` per sale classification, Koios `asset_info` batches for missing metadata).

---

## Chain-indexer

### Cron → queues

```mermaid
sequenceDiagram
  participant Cron as chain-index cron
  participant QD as chain-indexer-discover
  participant QP as chain-indexer-policy

  Cron->>Cron: isChainIndexerInProcess?
  alt shard lease held
    Cron-->>Cron: skip (no enqueue)
  else idle
    Cron->>QD: chain-start (cronFlow)
  end

  Note over QD: filler chain-start every 15m (cronFlow)
  QD->>QD: isChainIndexerInProcess?
  alt shard lease held
    QD-->>QD: skip start (no mint/seek, no filler)
  else idle
    QD->>QD: bind chain run
    QD->>QD: discover-mints (Koios offset)
    QD->>QP: refresh-policies (per idle shard, max 2)
    QP->>QP: sync-policy (one policy)
    Note over QP: re-enqueue self until policy caught up
    QP->>QP: refresh-policies seek (next policy)
    QD->>QD: schedule next chain-start (+15m)
  end
```

Hourly cron enqueues `chain-start` (`cronFlow: true`) **unless** `isChainIndexerInProcess` (any policy shard holds `leaseUntil`). A delayed **`chain-start`** filler runs every **15 minutes** (`FILL_DELAY_SECONDS`); filler messages also skip when `cronFlow` and a shard lease is active.

### Job reference

#### `chain-start` → `chain-indexer-discover`

| | |
| --- | --- |
| **Chain reads** | None |
| **DB reads** | `index/{chain}-chain-run`, `index/{chain}-mint-discover.offset`, `policyShardsReady` |
| **DB writes** | `persistRun` / `bumpRun` on chain run (`cronFlow` only) |
| **Enqueues** | `discover-mints`, one `refresh-policies` per ready shard (0–2), next delayed `chain-start` |

#### `discover-mints` → `chain-indexer-discover`

| | |
| --- | --- |
| **Chain reads** | **Koios** `GET /asset_list?limit=500&offset=N` — one page |
| **DB reads** | `fetchChainRun`, `fetchCollectionsByIds` |
| **DB writes** | `ensureCollections` (stubs), `persistMintDiscoverOffset`, `bumpRun` |
| **Enqueues** | Next `discover-mints` if page length ≥ 500; optional `refresh-policies` wake |

Mint pagination wraps: empty page resets offset to 0.

#### `refresh-policies` → `chain-indexer-policy`

| | |
| --- | --- |
| **Chain reads** | **Kupo** tip slot only (`kupoTipSlot`) |
| **DB reads** | Policy shard state, up to **8 × 30** collection docs (`fetchCollectionPage`), held collection if lease active |
| **DB writes** | `claimPolicySync`, `idlePolicyShard` (15m sleep when nothing to sync) |
| **Enqueues** | Exactly **one** `sync-policy`, or `refresh-policies` seek |

Does **not** fetch blockchain lists itself — it only chooses the next policy and hands off.

#### `sync-policy` → `chain-indexer-policy`

| | |
| --- | --- |
| **Chain reads** | **Kupo** `GET /matches/policy.{policyId}?unspent&created_after&created_before` (10M-slot window). Optional `If-None-Match` → 304 skip. Per match: datum via Kupo `/datums/{hash}` or **Blockfrost** fallback. **Koios** `POST /asset_info` (batched) for incomplete metadata. **Koios** `POST /script_info` when marking complete (timelock policies). **Kupo** tip for catch-up. |
| **DB reads** | Collection, existing asset metas, policy asset rows for derived title/media |
| **DB writes** | `assets/{unit}`, collection derived fields (`catalogCursorSlot`, `assetsComplete`, counts, …), `bumpRun` |
| **Enqueues** | Self with next slot window until caught up; then `handoffPolicy` → shard seek (`refresh-policies`) or manual `sync-market-policy` |

If metadata for units in the window is still incomplete, re-enqueues **same** `createdAfter` with `forceRefresh` (same window, retry).

```mermaid
flowchart LR
  subgraph oneJob [One sync-policy message]
    W["Kupo window<br/>10M slots"]
    M["matches[]"]
    D["datum / metadata<br/>inline N+1"]
    W --> M --> D
    D --> A["persistAssetMeta"]
    D --> C["persistCollectionDerived"]
  end
  oneJob -->|"not caught up"| oneJob
  oneJob -->|"caught up"| H["handoffPolicy"]
```

### Chain-indexer Firestore map

```mermaid
flowchart LR
  subgraph indexDocs [index/* pipeline state]
    CR["cardano-chain-run<br/>runId, phase, counters, queueGeneration"]
    MD["cardano-mint-discover<br/>offset"]
    PS["cardano-policy-shards<br/>after, lease, currentPolicy"]
  end

  subgraph catalog [catalog data]
    COL["collections/{chain}:{policyId}"]
    AST["assets/{unit}"]
  end

  discoverMints --> MD
  discoverMints --> COL
  refreshPolicies --> PS
  syncPolicy --> PS
  syncPolicy --> COL
  syncPolicy --> AST
  chainStart --> CR
```

---

## Market-indexer

### Cron → queues

```mermaid
sequenceDiagram
  participant Cron as market-index cron
  participant QM as market-indexer
  participant FS as Firestore

  Cron->>Cron: isMarketIndexerInProcess?
  alt mid-cycle or lease held
    Cron-->>Cron: skip (no enqueue)
  else idle or all wait/done
    Cron->>QM: market-start (cronFlow)
  end
  Note over QM: filler market-start every 60s (always re-schedules)
  QM->>QM: claim one scan step
  QM->>QM: scan-listings | scan-sales | scan-activity
  Note over QM: per address: listings then sales then activity
  QM->>QM: rollup (home stats)
```

Cron runs **every 5 minutes** (`*/5 * * * *`). It **skips** enqueue when any watch address has `market` in `listings`/`sales`/`activity` or holds `marketLeaseUntil`.

`market-start` also schedules itself every **60 seconds** (`MARKET_FILL_DELAY_SECONDS`) and enqueues **`rollup`** (~hourly idempotency bucket).

### Per-address state machine

```mermaid
stateDiagram-v2
  [*] --> wait
  wait --> listings: prepareMarketWork
  listings --> listings: next 2M slot window
  listings --> sales: window caught up to tip
  sales --> sales: next spent window
  sales --> activity: caught up
  activity --> activity: next spent window
  activity --> done: caught up
  done --> listings: restartMarketIfIdle (all addresses done)
```

Only **one** address holds `marketLeaseUntil` at a time. Cursor for the active step lives in `index/{chain}-discover.addresses[addr].marketCursor`.

### Job reference

#### `market-start` → `market-indexer`

| | |
| --- | --- |
| **Chain reads** | None |
| **DB reads** | `index/{chain}-market-run`, discover address map |
| **DB writes** | `persistRun`, `prepareMarketWork`, `claimMarketWork` (lease one step) |
| **Enqueues** | One `scan-listings` / `scan-sales` / `scan-activity`, `rollup`, delayed `market-start` |

#### `scan-listings` → `market-indexer`

| | |
| --- | --- |
| **Chain reads** | **Kupo** unspent matches at **one** script address, 2M-slot window. Per match: datum resolution. |
| **DB reads** | Market run, asset metas for listing units |
| **DB writes** | `listings/*`, `offers/*` (tagged `runId`), activity events, `bumpRun`, optional inline `index/home` touch |
| **Enqueues** | Same address + next window, or `advanceMarketCursor` → next step/address |

#### `scan-sales` → `market-indexer`

| | |
| --- | --- |
| **Chain reads** | **Kupo** `fetchSpentWindow` (2M slots). Per candidate sale: **Kupo** `GET /matches/{spendTx}` for outputs. If Kupo spent unsupported: **Blockfrost** paginated address txs (`scanHistoricPage`, 25 txs/msg). |
| **DB reads** | Market run, `index/{chain}-cursor.salesSlot`, collections for volume |
| **DB writes** | `sales/*`, collection `volumeLovelace`, activity events, `salesSlot` cursor, `bumpRun`. On **last sales window** for address cycle: delete listings/offers with **other** `runId` (up to 400 each). |
| **Enqueues** | Same address next window or advance to activity / next address |

#### `scan-activity` → `market-indexer`

| | |
| --- | --- |
| **Chain reads** | **Kupo** spent window (2M slots). Per tx group: spend tx outputs for activity decode. |
| **DB reads** | Market run, `index/{chain}-cursor.activityByAddress` |
| **DB writes** | Activity events, per-address activity slot, `bumpRun` |
| **Enqueues** | Next window or next address; may `kickMarketIfIdle` when all addresses `done` |

#### `rollup` → `market-indexer`

| | |
| --- | --- |
| **Chain reads** | None |
| **DB reads** | Listings, offers, sales, collections (for home rollup) |
| **DB writes** | `index/{chain}-home`, merged `index/home` stats |

#### `sync-market-policy` (on-demand / collection resync)

Same Kupo patterns as `scan-*`, but **filtered to one `policyId`** and chained via `addressIndex` + `kind` + `cursor` on the **same queue**. Does **not** use discover market cursor leases (`cronFlow` false for manual resync). Writes listings/offers/sales/activity for that policy only; may call `finalizePolicyMarketSync` for derived floor/bid/volume.

### Market-indexer Firestore map

```mermaid
flowchart LR
  subgraph indexDocs [index/* pipeline state]
    MR["cardano-market-run"]
    DISC["cardano-discover<br/>addresses[].market, marketCursor, leases"]
    CUR["cardano-cursor<br/>salesSlot, activityByAddress"]
    HOME["cardano-home / home"]
  end

  subgraph market [market data]
    L["listings/*"]
    O["offers/*"]
    S["sales/*"]
    E["activity/*"]
    COL["collections/* derived floor, volume"]
  end

  marketStart --> MR
  marketStart --> DISC
  scanListings --> DISC
  scanListings --> L
  scanListings --> O
  scanSales --> DISC
  scanSales --> CUR
  scanSales --> S
  scanSales --> L
  scanActivity --> DISC
  scanActivity --> CUR
  rollup --> HOME
```

---

## External APIs summary

| API | Used by | Endpoints / pattern |
| --- | ------- | ------------------- |
| **Kupo** | Both pipelines | `/matches/{pattern}` (policy, address, tx), `/datums/{hash}`, tip |
| **Koios** | Chain mainly | `GET /asset_list`, `POST /asset_info`, `POST /script_info` |
| **Blockfrost** | Fallback | Datum CBOR; historic sales when Kupo spent unsupported |

Production bulk indexing uses **Kupo + Koios**, not Blockfrost list walks.

---

## On-demand vs cron (`cronFlow`)

Cron entry sets `cronFlow: true` on `chain-start` / `market-start`; every downstream enqueue propagates it via `withCronFlow()`.

| Writes | `cronFlow` required? |
| ------ | -------------------- |
| Run counters, shard/discover/cursor state, stale listing cleanup, home rollup | Yes |
| `collections/*`, `assets/*`, listings, offers, sales, activity | No (any job) |

Collection-desk **Re-sync** enqueues `sync-policy` + `sync-market-policy` **without** `cronFlow`. See [deploy.md §5](./deploy.md#cron-flow-vs-on-demand-queue-jobs).

---

## Recovery scripts

| Symptom | Script |
| ------- | ------ |
| Market cron always `{ skipped }` after dead queue consumers | `pnpm exec tsx packages/indexer/src/reset-market-indexer.ts --apply` |
| Chain cron always `{ skipped }` after dead queue consumers | `pnpm exec tsx packages/indexer/src/reset-chain-indexer.ts --apply` |
| Pause / release leases only | `pnpm exec tsx packages/indexer/src/pause-indexer.ts` |

See [indexer-pause.md](./indexer-pause.md).
