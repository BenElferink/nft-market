# Indexer pipelines: queues, chain reads, and Postgres writes

Two independent **CronJob → Postgres queue → `processIndexerJob`** pipelines index Cardano catalog data and market data. The workers run on GKE. Vercel hosts the storefront and inserts resync jobs into the same `indexer_jobs` table. Chain discovery reads Ogmios blocks in order and commits a height only after that block is fully handed off. The market cron reads Kupo slot windows after `createdSlot` and `spentSlot` and does not rewind those cursors. UI collection resync still walks one policy from slot 1. **Per-item workers** (`sync-asset`, `scan-listing`, …) handle datum/decode/persist with DB-first skip.

Table shapes are in [packages/indexer/migrations/001_init.sql](../packages/indexer/migrations/001_init.sql). Deploy steps are in [gke.md](./gke.md). A missing `block_cursors` row means height `-1`.

Architecture overview: [indexer-architecture.md](./indexer-architecture.md).

Implementation: [`packages/indexer/src/jobs.ts`](../packages/indexer/src/jobs.ts), [`packages/indexer/src/block-discover.ts`](../packages/indexer/src/block-discover.ts), [`packages/indexer/src/ogmios-chain.ts`](../packages/indexer/src/ogmios-chain.ts), [`packages/indexer/src/market-jobs.ts`](../packages/indexer/src/market-jobs.ts), [`packages/indexer/src/kupo.ts`](../packages/indexer/src/kupo.ts), [`packages/indexer/src/schedule.ts`](../packages/indexer/src/schedule.ts), [`packages/indexer/src/db/`](../packages/indexer/src/db/).

Related: [deploy.md §5](./deploy.md#5-indexer-two-pipelines-on-gke), [gke.md](./gke.md).

---

## Overview

```mermaid
flowchart TB
  subgraph cron [Kubernetes CronJobs]
    CC["chain-index<br/>daily 00:00 UTC"]
    CM["market-index<br/>daily 00:00 UTC"]
  end

  subgraph qChain [chain-indexer queues]
    QD["chain-indexer-discover"]
    QP["chain-indexer-policy"]
    QA["chain-indexer-asset"]
  end

  subgraph qMarket [market-indexer queues]
    QM["market-indexer"]
    QI["market-indexer-item"]
  end

  subgraph chain [Blockchain APIs]
    OGMIOS["Demeter Ogmios<br/>chain-sync blocks"]
    KUPO["Demeter Kupo<br/>matches, datums, tip"]
    KOIOS["Koios<br/>asset_info, script_info"]
    BF["Blockfrost fallback<br/>datums, historic sales"]
  end

  subgraph pg [Postgres]
    RUN["pipeline_runs"]
    DISC["discover_addresses"]
    SHARD["policy_shards"]
    BLOCK["block_cursors"]
    CUR["index_cursors"]
    HOME["home_rollups"]
    FAIL["index_sync_failures"]
    CAT["collections, assets"]
    MKT["listings, offers, sales, activity"]
    JOBS["indexer_jobs"]
  end

  CC -->|"chain-start + cronFlow"| JOBS
  CM -->|"market-start + cronFlow"| JOBS
  JOBS --> QD
  JOBS --> QM

  QD --> OGMIOS
  QP --> KUPO
  QP --> KOIOS
  QA --> KUPO
  QA --> KOIOS
  QM --> KUPO
  QI --> KUPO
  QM --> BF

  QD --> RUN
  QD --> BLOCK
  QD --> SHARD
  QD --> CAT
  QP --> RUN
  QP --> SHARD
  QP --> CAT
  QP --> FAIL
  QA --> CAT
  QA --> FAIL
  QM --> RUN
  QM --> DISC
  QM --> CUR
  QM --> HOME
  QM --> MKT
  QM --> CAT
  QM --> FAIL
```

| Pipeline | Cron | Queues | Run row | Parallelism |
| -------- | ---- | ------ | ------- | ----------- |
| **Chain** | Daily (`0 0 * * *`) on GKE | `chain-indexer-discover`, `chain-indexer-policy`, `chain-indexer-asset` | `pipeline_runs` pipeline `chain` | One block walker. Asset sync runs in parallel after a block commits. The walker pauses when every policy shard is leased or retryable asset failures exceed the shard cap |
| **Market** | Daily (`0 0 * * *`) on GKE | `market-indexer`, `market-indexer-item` | `pipeline_runs` pipeline `market` | **2** watch addresses leased at a time (`MARKET_PARALLEL`). Open windows resume first; otherwise the address furthest behind on `createdSlot`, then `spentSlot` |

Both pipelines share **`discover_addresses`** (one row per watch address). Chain jobs use catalog fields. Market jobs use `createdSlot` and `spentSlot` on the same address rows. Neither slot moves backward.

---

## Pagination model (important)

Kupo policy catalog uses a **coordinator + worker** split: one `sync-policy` message fetches a slot window; incomplete assets are batched into `sync-asset` messages (up to 12 units each, concurrency 8 inside the worker). Policy-level dedupe is unchanged (shard lease, one `sync-policy` per policy at a time).

| Source | Unit per queue message | In-message processing | Next message |
| ------ | ---------------------- | --------------------- | ------------ |
| Ogmios chain-sync | One block per commit, many blocks per queue message (`BLOCK_DISCOVER_BUDGET_MS`) | Read every transaction. Any parse, short tx list, or enqueue error stops the batch. Height advances only after that block's handoff succeeds | `discover-blocks` continues from the stored height. A block inside `k` (2160 slots) ends the cycle |
| Postgres policy seek | 30 collections (`POLICY_SEEK_PAGE`) with `assetsComplete == false` | Pick one policy needing sync. Parked gaps (`catalogGapParked`) are skipped so the shard can move on | `refresh-policies` seek or `sync-policy` |
| Kupo policy catalog window | **1M slots** default (`KUPO_SLOT_WINDOW` / `POLICY_SLOT_WINDOW`) | Fetch matches; enqueue batched `sync-asset` (12 units/msg). On timeout, retry the first **250k** slice, then halve down to **16k**. A span that still times out at the floor is **parked** — `catalogCursorSlot` does not move | Last `sync-asset` in window → next `sync-policy` window or handoff |
| Kupo policy catalog asset | **Up to 12 units** | DB skip if complete; datum + Koios; persist assets (concurrency 8) | Decrement window once per unit; advance when pending = 0 |
| Kupo venue created window | **1M slots** default (`MARKET_SLOT_WINDOW`), capped at the stable tip (`tip - 2160`); empty windows double up to **8M**, a non-empty window shrinks back to 1M | Fetch unspent matches after `createdSlot`; enqueue batched `scan-listing` (12 matches/msg). On timeout, retry one narrower slice (250k, then halves to 16k). A job behind the stored slot acks with no Kupo call | Last worker → `createdSlot = windowEnd`. Never resets |
| Kupo venue listing batch | **Up to 12 matches** | Skip if the listing row has the current `runId`; else decode + persist (datum concurrency 8) | Decrement `marketWindow.pending` once per batch |
| Kupo venue spent window | Same span as created, capped at the stable tip | One fetch fans out `scan-sale` per spent match and `scan-activity-tx` per spend tx. `pending` is the sum | Last of either worker → `spentSlot = windowEnd`. A decoded listing, asset bid, or collection bid is deleted even when the spend is not a sale and emits no activity event |
| Blockfrost sales fallback | 25 txs (`scanHistoricPage`) | Walk tx inputs for sales. The page cursor in `index_cursors.addressTx` is not cleared when the spent stream catches up | Re-enqueue the spent step until the page walk is done, then advance `spentSlot` |

Kupo returns **all matches for the slot window in one HTTP response** (no Kupo-side page cursor inside a window). Slot windows are split across **`sync-policy` deliveries**; assets inside a window fan out to **`sync-asset`** on `chain-indexer-asset`.

Coordinators (`chain-indexer-discover`, `chain-indexer-policy`, `market-indexer`) keep a **150s** application budget. Item workers (`chain-indexer-asset`, `market-indexer-item`) stay at **60s** so a backlog of asset or listing messages cannot stall the next window. The Kubernetes visibility timeout is 180s for coordinators and 90s for item workers.

---

## Chain-indexer

### Cron → queues

```mermaid
sequenceDiagram
  participant Cron as chain-index cron
  participant QD as chain-indexer-discover
  participant QP as chain-indexer-policy
  participant QA as chain-indexer-asset

  Note over Cron: Kubernetes CronJob daily 00:00 UTC
  Cron->>QD: chain-start (cronFlow)
  Note over QD: filler every 60s while a shard is leased or discovery is backpressured, else 5m
  QD->>QD: discover-blocks from stored height
  QD->>QA: sync-asset for mints in a committed block
  QA->>QP: finish-policy when that batch succeeds
  QD->>QP: sync-retry-failures (gap-fill, per ready shard)
  Note over QP: in-flight sync-policy and UI resync still use this queue
  QD->>QD: schedule next chain-start
```

The Kubernetes CronJob fires **once daily** at **00:00 UTC** (`0 0 * * *`) and enqueues `chain-start` (`cronFlow: true`). A delayed **`chain-start`** filler runs every **60 seconds** while a policy shard is leased or block discovery is backpressured, and every **5 minutes** otherwise (`fillerDelayMs`). One leased shard does not skip block discovery. Discovery pauses only when all 4 shards are leased or retryable asset failures exceed that cap.

### Job reference

#### `chain-start` → `chain-indexer-discover`

| | |
| --- | --- |
| **Chain reads** | None |
| **DB reads** | `pipeline_runs` pipeline `chain`, `block_cursors`, leased shard count, a bounded retryable-failure read |
| **DB writes** | `persistRun` when a chain run is created. That write keeps any mirrored `blockHeight`. Idle ticks do not `bumpRun` |
| **Enqueues** | `discover-blocks` unless backpressured, `sync-retry-failures` when a shard is ready, next delayed `chain-start`. Does not enqueue `refresh-policies` |

#### `discover-blocks` → `chain-indexer-discover`

| | |
| --- | --- |
| **Chain reads** | **Ogmios** `findIntersection` at the stored `{ slot, blockHash }` (or `origin` when nothing is committed), then `nextBlock` until the time budget, a mint-heavy handoff, or the stable tip. A timeout, short transaction list, rollback to a different point, or height gap throws or stops. None of those advance the cursor |
| **DB reads** | `block_cursors` and the chain-run mirror on `pipeline_runs` (resume at the higher height). Asset rows for units minted in the block |
| **DB writes** | New collection stubs only. One `catalogEpoch` bump per policy that queues new units. Cursor transaction writes the point only when `stored.height + 1 === block.height`, and mirrors it onto the chain run |
| **Enqueues** | `sync-asset` batches (`gapFill`, no shard lease) with idempotency `asset:{chain}:{unit}:{height}:{batch}:{epoch}`. The last batch enqueues `finish-policy`. A stale `fromHeight` acks without a chain call. The next `discover-blocks` is enqueued only after a committed prefix that should continue |

`block_cursors` stores `{ height, slot, blockHash }`. A missing row and a missing mirror mean height `-1` (next block is 0). A saved height is never reset, wrapped, or moved backward. `RollBackward` to the stored point is the chain-sync acknowledgement. Any other rollback stops the job and leaves the height in place. Blocks with `tipSlot - blockSlot < 2160` are not committed.

`finish-policy` sets `assetsComplete` only when `catalogEpoch` is still the epoch captured at handoff and the policy has no retryable asset failures. A newer block's epoch wins. Parallel `sync-asset` batches do not read-modify-write the collection row.

Queued `discover-mints` messages ack and do nothing. Block discovery uses `block_cursors`, not `mint_discover`.

#### `refresh-policies` → `chain-indexer-policy`

| | |
| --- | --- |
| **Chain reads** | **Kupo** tip slot only (`kupoTipSlot`) |
| **DB reads** | Policy shard state, up to **8 × 30** collections with `assetsComplete == false` (`fetchCollectionsNeedingSync`, ordered by `policyId`), held collection if lease active |
| **DB writes** | `claimPolicySync`, `idlePolicyShard` (15m sleep when any shard leased; 5m when all idle) |
| **Enqueues** | Exactly **one** `sync-policy`, or `refresh-policies` seek |

Does **not** fetch blockchain lists itself — it only chooses the next policy and hands off.

**Resume held policy:** when a shard has `currentPolicy` set (active lease or **orphan** — see below), `refresh-policies` re-enqueues **`sync-policy`** at the collection’s `catalogCursorSlot` instead of seeking a new policy.

**Stall release:** `detectPolicyStalls` runs at the start of each `refresh-policies` and `chain-start`. Shards with an **active lease** and no catalog progress for **2 hours** (`POLICY_STALL_MS`) while `syncStatus` is `queued`/`processing` release their lease via `releaseStalledPolicyShard`.

**Orphan recovery:** when `sync-policy` / `sync-asset` fails (e.g. Koios/Kupo **429**), the shard lease expires but `currentPolicy` can remain set. That is an **orphan** (`currentPolicy` + `leaseUntil <= now` + `idleUntil <= now`). Orphans are counted and logged by `detectPolicyStalls`; the pointer is **not** cleared. The next `refresh-policies` on that shard re-enqueues `sync-policy` for the held policy — no manual `reset-chain-indexer` required. Seek for a new policy only runs when `currentPolicy` is unset.

**Blocked vs orphan:** `isChainIndexerBlocked` (monitor `blocked`) is true only for **active** shard leases, shard `idleUntil`, or catalog discover leases — a stale `currentPolicy` alone does **not** block.

#### `sync-policy` → `chain-indexer-policy` (window coordinator)

| | |
| --- | --- |
| **Chain reads** | **Kupo** window fetch (default 1M slots, match timeout **40s**). Optional `If-None-Match` → 304 (still validates stored `assets.complete`). **Kupo** tip when marking complete. Timeout → one narrower slice: the first **250k** when the span is wider, otherwise the first half, down to a **16k** floor (`KUPO_MIN_SLOT_WINDOW`). A span that still times out at that floor is parked (`policy_window_parked`). The cursor stays. After **30 minutes** gap-fill retries that exact span. A parked policy sets `catalogGapParked`, which keeps `assetsComplete` false and lets the shard seek another policy. One Blockfrost asset page (up to 5 pages) may enqueue `sync-asset` for that parked span only. |
| **DB reads** | Collection, batch asset metas, `fetchPolicyAssetRows` completeness, open `catalogWindow` recovery |
| **DB writes** | `collections` cursor/etag/`assetsComplete`, `catalog_window.pending`; failures → `index_sync_failures` |
| **Enqueues** | Batched **`sync-asset`** (12 units/msg); next window or `handoffPolicy` when window + completeness gates pass |

Does **not** resolve datums itself — fans out to workers.

#### `sync-asset` → `chain-indexer-asset`

| | |
| --- | --- |
| **Chain reads** | **Kupo** `/datums/{hash}` or inline datum; optional CIP-68 sibling ref from coordinator. **Koios** `POST /asset_info` when metadata still incomplete. Block handoff passes no Kupo window match; the worker loads the current unspent output. A later supply change re-reads Kupo even when the asset row is already `complete` |
| **DB reads** | `assets` — **skip chain I/O when `complete`** |
| **DB writes** | `assets`, `index_sync_failures` on error, `bumpRun` (`cronFlow` only) |
| **Enqueues** | None directly; last unit in window triggers advance (next `sync-policy` or `handoffPolicy`) |

Policy dedupe: shard lease + idempotency on `sync-policy` / `sync-asset` keys; `pickPolicy` skips collections with active `syncStatus`.

```mermaid
flowchart LR
  SP["sync-policy<br/>Kupo window"]
  SA["sync-asset<br/>per unit"]
  GF["sync-retry-failures<br/>gap-fill"]
  F["index_sync_failures"]
  SP -->|"incomplete units"| SA
  SA -->|"error"| F
  GF -->|"gapFill sync-asset"| SA
  SA -->|"DB complete? skip"| SA
  SA -->|"persistAssetMeta"| SA
  SA -->|"last in window"| SP
  SP -->|"caught up + complete"| H["handoffPolicy"]
```

### Chain-indexer Postgres map

```mermaid
flowchart LR
  subgraph indexDocs [pipeline state]
    CR["pipeline_runs chain<br/>runId, phase, counters, queueGeneration"]
    MD["block_cursors<br/>height, slot, blockHash"]
    PS["policy_shards<br/>after, lease, currentPolicy"]
  end

  subgraph catalog [catalog data]
    COL["collections"]
    AST["assets"]
  end

  subgraph failures [sync failures]
    SF["index_sync_failures"]
  end

  discoverBlocks --> MD
  discoverBlocks --> COL
  refreshPolicies --> PS
  syncPolicy --> PS
  syncPolicy --> COL
  syncPolicy --> AST
  syncAsset --> SF
  chainStart --> CR
  chainStart --> SF
```

---

## Market-indexer

### Cron → queues

```mermaid
sequenceDiagram
  participant Cron as market-index cron
  participant QM as market-indexer
  participant QI as market-indexer-item
  participant FS as Postgres

  Note over Cron: Kubernetes CronJob daily 00:00 UTC
  Cron->>Cron: isMarketIndexerAtCapacity?
  alt active venues >= MARKET_PARALLEL
    Cron-->>Cron: skip claim (filler still schedules)
  else slots available
    Cron->>QM: market-start (cronFlow)
  end
  Note over QM: filler market-start every 60s while a venue is leased, else 5m
  QM->>QM: Kupo tip, stable tip = tip - 2160
  QM->>QM: claim up to MARKET_PARALLEL streams behind the stable tip
  QM->>QM: market-retry-failures (gap-fill when below cap)
  QM->>QM: scan-listings from createdSlot, then scan-sales from spentSlot
  QM->>QI: scan-listing, and for a spent window scan-sale plus scan-activity-tx
  QM->>QM: rollup (home stats, skipped when counts are unchanged)
```

The Kubernetes CronJob runs **once daily** at **00:00 UTC** (`0 0 * * *`). It **skips claiming new work** when active leases or open windows already fill `MARKET_PARALLEL`. An address whose `createdSlot` and `spentSlot` are both at the stable tip is idle and is not claimed. The filler interval follows in-flight leases and windows (60s), not the mere presence of a gap-fill enqueue (5m when idle).

`market-start` reads the Kupo tip, schedules itself, and enqueues **`rollup`** (~hourly idempotency bucket). At-capacity ticks do not `bumpRun`.

### Per-address cursors

```mermaid
stateDiagram-v2
  [*] --> created: createdSlot_below_stableTip
  created --> created: next_created_window
  created --> spent: createdSlot_at_stableTip
  spent --> spent: next_spent_window
  spent --> idle: spentSlot_at_stableTip
  idle --> created: stableTip_moves_past_createdSlot
  idle --> spent: stableTip_moves_past_spentSlot
```

`prepareMarketWork` only ensures discover rows exist. It does not rewind slots. Both cursors start at 1. A missing row is the same as slot 1. Up to **`MARKET_PARALLEL` (2)** watch addresses hold `marketLeaseUntil` at a time. `createdSlot` is the next unspent window (`created_after`). `spentSlot` is the next spent window (`spent_after`). A window ends at `min(cursor + span, stableTip)` where `stableTip = max(0, kupoTip - 2160)`, the same `k` as block discovery. The cursor advances to that end only after the window's workers finish and retryable failures for the window are clear. Catch-up does not write 1.

When `createdSlot` reaches the stable tip, the same address continues at its existing `spentSlot`. When both have reached it, the lease drops. The next run reads only slots after the stored cursors.

A listing, asset bid, or collection bid is removed when its UTxO is spent (buy, cancel, unlist, accept, reject, or replace). `scan-sale` still writes a sale only when the spend classifies as a sale. `scan-activity-tx` still writes an activity event only when `eventsFromSpend` produces one. Both delete the decoded row either way. A replacement is a new unspent output and is inserted by the created stream. A decode or delete failure is retryable and holds `spentSlot`.

#### Claiming (`pickMarketClaim`)

`claimMarketWork` → `claimMarketsParallel` → `pickMarketClaims` in [`schedule.ts`](../packages/indexer/src/schedule.ts). Claim order:

1. **Lease gate:** if `countActiveMarketLeases >= MARKET_PARALLEL`, return no claims; otherwise claim up to the remaining slots.
2. **Open windows:** an address with `marketWindow.pending > 0` and no lease is resumed at that window before any other address.
3. **Created, then spent:** if `createdSlot < stableTip`, claim created. Otherwise if `spentSlot < stableTip`, claim spent. Lowest slot, then address `localeCompare`.

`beginMarketCursor` acks a job whose window start is behind the stored slot and does not call Kupo. An expired lease re-enqueues the stored cursor for the stream that is actually behind. It does not rewind.

#### Stale market lease heal (`detectMarketStalls`)

`market-start` and `kickMarketIfIdle` call `detectMarketStalls` before claiming. When a watch address holds `marketLeaseUntil > now`, has no `marketWindow.pending`, and no cursor/window progress for **`MARKET_STALL_MS`** (~12 min, `LEASE_MS × 4`), the lease is cleared (`marketLeaseUntil = 0`) so the next claim can take that address at its stored slot. Progress is tracked on `marketUpdatedAt` (bumped on claim, cursor advance, and window fan-out/finish). An abandoned window (pending, lease already gone, no progress for `MARKET_STALL_MS`) is dropped without moving the slot.

### Job reference

#### `market-start` → `market-indexer`

| | |
| --- | --- |
| **Chain reads** | **Kupo** tip slot, to compute the stable tip |
| **DB reads** | `pipeline_runs` pipeline `market`, `discover_addresses` |
| **DB writes** | `persistRun`, `prepareMarketWork`, `claimMarketWork` (lease up to `MARKET_PARALLEL` streams that are behind the stable tip) |
| **Enqueues** | Up to `MARKET_PARALLEL` `scan-listings` / `scan-sales`, `rollup`, delayed `market-start` |

#### `scan-listings` → `market-indexer` (window coordinator)

| | |
| --- | --- |
| **Chain reads** | **Kupo** unspent matches at one script address, after `createdSlot`, never past the stable tip. Default 1M-slot window; an empty window doubles the next span up to 8M, and the first non-empty window shrinks it back to 1M. Timeout retries one narrower slice (250k, then halves to 16k) |
| **DB reads** | Market run, open `marketWindow` on discover address |
| **DB writes** | `createdSlot` when the window finishes; `marketWindow.pending` while workers run |
| **Enqueues** | Batched **`scan-listing`** (12 matches/msg, up to 32 parallel sends); `pending` = batch count; advance when pending = 0 |
| **Timing fields** | `kupoFetchMs`, `matchCount`, `fanOutMs`, `fanOutQueued` on coordinator result; **`market-listings-window`** event on advance (see below) |

#### `scan-listing` → `market-indexer-item`

| | |
| --- | --- |
| **Chain reads** | Datum per match (`matchesToUtxos`, concurrency 8; retryable errors isolated per match) |
| **DB reads** | Listing docs — **skip write if `runId` already matches** |
| **DB writes** | `listings`, `offers`, activity events, `index_sync_failures` on decode/datum errors; last batch triggers `bumpRun` via window advance |
| **Enqueues** | None; last batch in window advances cursor |
| **Timing fields** | `datumMs`, `persistMs`, `skip`, `remaining` on worker result |

#### Listings window timing (`market-listings-window`)

When a listings window completes (`advanceListingsWindow` after the last `scan-listing` batch, or immediately for empty Kupo windows), the indexer emits a structured log line:

```
[indexer-timing] {"pipeline":"market","step":"market-listings-window","durationMs":…,"detail":{…}}
```

| Field | Meaning |
| ----- | ------- |
| `durationMs` | Wall time from `marketWindow.startedAt` (fan-out) through cursor advance |
| `detail.address` | Truncated script address |
| `detail.cursorFrom` / `cursorTo` | Slot window bounds (`createdAfter` / `createdBefore`; default 1M span) |
| `detail.matchCount` | Kupo unspent matches in the window |
| `detail.batches` | `scan-listing` batch count enqueued |

**Ops watch** (`.monitor/success-criteria.md`): alert when `openWindows > 0` + flat `pendingUnits` for 2+ ticks (fan-out stuck), when `pendingUnits → 0` but cursor unchanged with active lease >12 min (advance stalled → stale-lease heal), or when log P95 **>90s** per window.

**Home rollup:** `home_rollups` is rebuilt by the hourly **`rollup`** job only (not on each listings window advance). Hero stats may lag by up to ~1 hour during active market indexing.

#### `scan-sales` → `market-indexer` / `scan-sale` → `market-indexer-item`

Coordinator fetches one spent window after `spentSlot` (capped at the stable tip) and enqueues **`scan-sale`** per match and **`scan-activity-tx`** per spend tx. `pending` is the sum. `spentSlot` advances when both are done.

`scan-sale` writes a sale and volume only when the spend classifies as a sale. It deletes the decoded listing or offer either way. `scan-activity-tx` writes activity events when `eventsFromSpend` produces them, and deletes every decoded spent listing and offer even when it does not. The cron path does not re-walk spent history as a separate activity phase, and it does not point-check every older row by `runId`.

A cron `scan-activity` message is handled as this same spent window. Per-policy resync still walks listings, then sales, then activity on its own cursor and does not move `createdSlot` or `spentSlot`.

Blockfrost fallback (`scanHistoricPage`) remains inline when Kupo spent is unsupported. Its `index_cursors.addressTx` page cursor is not cleared when `spentSlot` catches up. `index_cursors.salesSlot` and `activityByAddress` are not cron watermarks.

#### `rollup` → `market-indexer`

| | |
| --- | --- |
| **Chain reads** | None |
| **DB reads** | `count()` on listings, offers, and sales, plus the previous `home_rollups` row for that chain. When those three counts match the stored rollup, the job returns without a collection scan. Otherwise ranking uses `fetchCollectionsWithIndexedAssets` (`onChainAssetCount > 0`) — not a full `collections` scan |
| **DB writes** | That chain's `home_rollups` row and the merged `all` row only when the counts changed. No empty `bumpRun` |

#### `sync-market-policy` (on-demand / collection resync)

Same Kupo patterns as `scan-*`, but **filtered to one `policyId`** and chained via `addressIndex` + `kind` + `cursor` on the **same queue**, starting at slot 1 for that policy. Does **not** use discover market cursor leases and does **not** call `advanceMarketCursor` (`cronFlow` false for manual resync). Writes listings/offers/sales/activity for that policy only; may call `finalizePolicyMarketSync` for derived floor/bid/volume. The cron `runId` stale sweep is not used here unless `cronFlow` is set.

### Market-indexer Postgres map

```mermaid
flowchart LR
  subgraph indexDocs [pipeline state]
    MR["pipeline_runs market"]
    DISC["discover_addresses<br/>createdSlot, spentSlot, leases"]
    CUR["index_cursors<br/>addressTx page cursor"]
    HOME["home_rollups"]
  end

  subgraph market [market data]
    L["listings"]
    O["offers"]
    S["sales"]
    E["activity"]
    COL["collections derived floor, volume"]
  end

  subgraph failures [sync failures]
    SF["index_sync_failures"]
  end

  marketStart --> MR
  marketStart --> DISC
  marketStart --> SF
  scanListings --> DISC
  scanListings --> L
  scanListings --> O
  scanListing --> SF
  scanSales --> DISC
  scanSales --> S
  scanSales --> L
  scanSales --> O
  scanSales --> E
  rollup --> HOME
```

---

## External APIs summary

| API | Used by | Endpoints / pattern |
| --- | ------- | ------------------- |
| **Ogmios** | Chain discovery | Chain-sync `findIntersection` + `nextBlock` (transaction bodies and mint maps) |
| **Kupo** | Both pipelines | `/matches/{pattern}` (policy, address, tx), `/datums/{hash}`, tip |
| **Koios** | Chain mainly | `POST /asset_info`, `POST /script_info` |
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

## Sync failure registry

Durable failures live in `index_sync_failures` (deterministic id: `{chain}_{pipeline}_{entityType}_{entityKey}`). Code: [`sync-errors.ts`](../packages/indexer/src/sync-errors.ts), [`failures.ts`](../packages/indexer/src/db/failures.ts).

```mermaid
flowchart LR
  W["worker error"] --> R["recordSyncFailure<br/>transaction"]
  R --> F["index_sync_failures"]
  GF["gap-fill filler"] -->|"gapFill job"| W2["retry worker"]
  W2 -->|"success"| X["resolveSyncFailure"]
  W2 -->|"fail again"| R
  F --> GF
```

| Pipeline | Records on | Gap-fill filler |
| -------- | ---------- | --------------- |
| Chain | `sync-asset`, `sync-policy` window fetch | `sync-retry-failures` from `chain-start` (24 assets/tick, per `policyShard`) |
| Market | `scan-listing`, `scan-sale`, `scan-activity-tx` | `market-retry-failures` from `market-start` (16/tick). Gap-fill does not move `createdSlot` or `spentSlot` |

**Catalog complete:** `assetsComplete` needs zero retryable failures **and** every stored asset row `complete: true` (304 does not skip this). A `policy_window_parked` row keeps the policy incomplete and does **not** advance `catalogCursorSlot`. Gap-fill retries that span after 30 minutes (`PARKED_GAP_RETRY_MS`). Permanent `kupo_no_quantity` is skipped in fan-out. **Market windows** block `createdSlot` or `spentSlot` while retryable failures remain for that venue+window (`attempts < 5`). A spent listing or bid is deleted from the spent stream; the cron path does not scan older rows to find ones that disappeared.

Gap-fill jobs set `gapFill: true` so they do not decrement open window `pending`. Query indexes are in [`001_init.sql`](../packages/indexer/migrations/001_init.sql). `backfillSyncFailurePolicyShards` remains in [`failures.ts`](../packages/indexer/src/db/failures.ts) for one-off ops only (not a committed CLI).

**Env:** `KUPO_SLOT_WINDOW` (1_000_000), `KUPO_HEAVY_SLOT_WINDOW` (250_000), `KUPO_MIN_SLOT_WINDOW` (16_000), `MARKET_SLOT_WINDOW_MAX` (8_000_000), `KUPO_MATCH_TIMEOUT_MS` (40_000), `KUPO_TIMEOUT_MAX_RETRIES` (1), `SYNC_ASSET_CONCURRENCY` (4), `FANOUT_CONCURRENCY` (32). Discover lease rewrites are skipped while more than 60s remains on the lease.

---

## Recovery (in-pipeline only)

There are **no committed offline repair/backfill CLIs**. Recovery is handled by the two cron pipelines, fillers, stall detection, and gap-fill. Pause the workers by scaling the Deployments to 0. See [gke.md](./gke.md).

| Symptom | Action |
| ------- | ------ |
| Chain stall: block walker stopped on a parse, gap, or rollback | Height is unchanged. The next filler retries the same block. Do **not** reset `block_cursors`. |
| Chain stall: orphan shard (`currentPolicy` set, lease expired) after 429 / queue failure | **Wait ~15 min** — `refresh-policies` auto-resumes `sync-policy` for work already on that queue. Do **not** reset chain cursors. |
| Chain stall: active lease + no catalog progress **> 2 h** | `detectPolicyStalls` releases lease; filler re-seeks. |
| Market: a stream stopped on a Kupo or decode error | The slot is unchanged. The next filler retries that window. Do **not** reset `createdSlot` or `spentSlot`. |
| Market stall: active lease + `pending=0` + cursor unchanged **> ~12 min** | `detectMarketStalls` on filler tick releases the lease. The stored slot stays. |
| Retryable asset/listing/sale failures | `sync-retry-failures` / `market-retry-failures` gap-fill from cron fillers |
| Cron always `{ skipped }` after workers are down | Scale the Deployments back up. Clear stale leases with `releaseIndexerLocks` in [`pipeline.ts`](../packages/indexer/src/db/pipeline.ts) if a lease is still in the future |
| Collection catalog out of date | UI **Resync** → [`prepareCollectionResync`](../packages/indexer/src/resync-collection.ts) (on-demand queue, no `cronFlow`) |

Orphan shard recovery preserves the block cursor, policy seek cursors (`after`), and per-collection `catalogCursorSlot`. See [gke.md](./gke.md) for where the workers run.
