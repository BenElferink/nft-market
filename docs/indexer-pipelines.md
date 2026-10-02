# Indexer pipelines: queues, chain reads, and Firestore writes

Two independent **cron → Vercel Queue → `processIndexerJob`** pipelines index Cardano catalog data and market data. Window coordinators fetch one bounded Kupo/Koios slice; **per-item workers** (`sync-asset`, `scan-listing`, …) handle datum/decode/persist with DB-first skip.

Architecture overview: [indexer-architecture.md](./indexer-architecture.md).

Implementation: [`packages/indexer/src/jobs.ts`](../packages/indexer/src/jobs.ts), [`packages/indexer/src/market-jobs.ts`](../packages/indexer/src/market-jobs.ts), [`packages/indexer/src/kupo.ts`](../packages/indexer/src/kupo.ts), [`packages/indexer/src/schedule.ts`](../packages/indexer/src/schedule.ts).

Related: [deploy.md §5](./deploy.md#5-indexer-two-pipelines-on-vercel-cron--queues), [indexer-pause.md](./indexer-pause.md).

---

## Overview

```mermaid
flowchart TB
  subgraph cron [Vercel Crons]
    CC["GET /api/cron/chain-index<br/>daily"]
    CM["GET /api/cron/market-index<br/>daily"]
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
    KOIOS["Koios<br/>script_list, asset_info, script_info"]
    BF["Blockfrost fallback<br/>datums, historic sales"]
  end

  subgraph fs [Firestore]
    RUN["index/*-run"]
    DISC["index/*-discover"]
    SHARD["index/*-policy-shards"]
    MINT["index/*-mint-discover"]
    CUR["index/*-cursor"]
    HOME["index/*-home"]
    FAIL["indexSyncFailures/*"]
    CAT["collections/*, assets/*"]
    MKT["listings/*, offers/*, sales/*, activity/*"]
  end

  CC -->|"daily 00:00 UTC<br/>chain-start + cronFlow"| QD
  CM -->|"daily 00:00 UTC<br/>market-start + cronFlow"| QM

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
  QP --> FAIL
  QM --> RUN
  QM --> DISC
  QM --> CUR
  QM --> HOME
  QM --> MKT
  QM --> CAT
  QM --> FAIL
```

| Pipeline | Cron | Queues | Run doc | Parallelism |
| -------- | ---- | ------ | ------- | ----------- |
| **Chain** | Daily (`0 0 * * *`) | `chain-indexer-discover`, `chain-indexer-policy` | `index/{chain}-chain-run` | 4 policy shards; mint discover pauses when all shards leased **or** all in idle cooldown |
| **Market** | Daily (`0 0 * * *`) | `market-indexer` | `index/{chain}-market-run` | **2** watch addresses leased at a time (`MARKET_PARALLEL`); **resume-first** claim (`listings`/`sales`/`activity` before `wait`) |

Both pipelines share **`index/{chain}-discover`** (per-address cursors). Chain jobs use catalog fields; market jobs use `market` / `marketCursor` on the same address rows.

---

## Pagination model (important)

Kupo policy catalog uses a **coordinator + worker** split: one `sync-policy` message fetches a slot window; incomplete assets are batched into `sync-asset` messages (up to 12 units each, concurrency 8 inside the worker). Policy-level dedupe is unchanged (shard lease, one `sync-policy` per policy at a time).

| Source | Unit per queue message | In-message processing | Next message |
| ------ | ---------------------- | --------------------- | ------------ |
| Koios `native_script_list` / `plutus_script_list` | 500 rows (`MINT_DISCOVER_PAGE`) | Extract policy ids from `script_hash`, stub collections | `discover-mints` at next phase offset **only when `canEnqueueDiscover`** (fewer than 4 leases and at least one shard ready or orphan-resumable) |
| Firestore policy seek | 30 collections (`POLICY_SEEK_PAGE`) | Pick one policy needing sync | `refresh-policies` seek or `sync-policy` |
| Kupo policy catalog window | **1M slots** default (`KUPO_SLOT_WINDOW` / `POLICY_SLOT_WINDOW`) | Fetch matches; enqueue batched `sync-asset` (12 units/msg). On timeout, **bisect** window and re-enqueue halves | Last `sync-asset` in window → next `sync-policy` window or handoff |
| Kupo policy catalog asset | **Up to 12 units** | DB skip if complete; datum + Koios; persist assets (concurrency 8) | Decrement window once per unit; advance when pending = 0 |
| Kupo venue listings window | **1M slots** default (`MARKET_SLOT_WINDOW`) | Fetch matches; enqueue batched `scan-listing` (12 matches/msg). On timeout, **bisect** and re-enqueue | Last worker → next window or step |
| Kupo venue listing batch | **Up to 12 matches** | Skip if listing doc has current `runId`; else decode + persist (datum concurrency 8) | Decrement `marketWindow.pending` once per batch |
| Kupo venue sales window | **2M slots** spent | Enqueue `scan-sale` per spent match | Last worker → activity or next window |
| Kupo venue activity window | **2M slots** spent | Enqueue `scan-activity-tx` per spend tx | Last worker → next window or address |
| Blockfrost sales fallback | 25 txs (`scanHistoricPage`) | Walk tx inputs for sales | Re-enqueue sales step |

Kupo returns **all matches for the slot window in one HTTP response** (no Kupo-side page cursor inside a window). Slot windows are split across **`sync-policy` deliveries**; assets inside a window fan out to **`sync-asset`** on `chain-indexer-policy`.

Both pipelines fan out window fetches to per-item workers on the same queue topic (`chain-indexer-policy` / `market-indexer`).

---

## Chain-indexer

### Cron → queues

```mermaid
sequenceDiagram
  participant Cron as chain-index cron
  participant QD as chain-indexer-discover
  participant QP as chain-indexer-policy

  Note over Cron: Vercel cron daily 00:00 UTC
  Cron->>Cron: isChainIndexerInProcess?
  alt shard lease held
    Cron-->>Cron: skip (no enqueue)
  else idle
    Cron->>QD: chain-start (cronFlow)
  end

  Note over QD: filler chain-start every 15m between daily crons
  QD->>QD: isChainIndexerInProcess?
  alt shard lease held
    QD-->>QD: skip start (no mint/seek, no filler)
  else idle
    QD->>QD: bind chain run
    QD->>QD: discover-mints (Koios script-list cursor, skip if canEnqueueDiscover false)
    QD->>QP: refresh-policies (per idle shard, max 4)
    QD->>QP: sync-retry-failures (gap-fill, per ready shard)
    QP->>QP: sync-policy (Kupo window)
    QP->>QP: sync-asset × N (one per incomplete unit)
    Note over QP: last asset advances window or handoff
    QP->>QP: refresh-policies seek (next policy)
    QD->>QD: schedule next chain-start (+15m)
  end
```

The Vercel cron fires **once daily** at **00:00 UTC** (`0 0 * * *`) and enqueues `chain-start` (`cronFlow: true`) **unless** `isChainIndexerInProcess` (any policy shard holds `leaseUntil`). A delayed **`chain-start`** filler runs every **15 minutes** (`FILL_DELAY_SECONDS`) between cron fires; filler messages also skip when `cronFlow` and a shard lease is active.

### Job reference

#### `chain-start` → `chain-indexer-discover`

| | |
| --- | --- |
| **Chain reads** | None |
| **DB reads** | `index/{chain}-chain-run`, `index/{chain}-mint-discover` (phase + offsets), `policyShardsReady` |
| **DB writes** | `persistRun` / `bumpRun` on chain run (`cronFlow` only) |
| **Enqueues** | `discover-mints` (unless `canEnqueueDiscover` false), one `refresh-policies` per ready shard (0–4), next delayed `chain-start` |

#### `discover-mints` → `chain-indexer-discover`

| | |
| --- | --- |
| **Chain reads** | **Koios** `GET /native_script_list` or `GET /plutus_script_list` (`limit=1000`, phase-specific offset) — one page |
| **DB reads** | `fetchChainRun`, `fetchCollectionsByIds` |
| **DB writes** | `ensureCollections` (stubs), `persistMintDiscoverState`, `bumpRun` |
| **Enqueues** | Next `discover-mints` if page length ≥ `MINT_DISCOVER_PAGE` **and** `canEnqueueDiscover`; up to 4 `refresh-policies` wakes (one incomplete policy per shard max) |

Script-list pagination: empty native page advances to plutus; empty plutus page wraps to native at offset 0. Legacy `offset`-only Firestore docs reset to `{ phase: "native", nativeOffset: 0, plutusOffset: 0 }` on read.

#### `refresh-policies` → `chain-indexer-policy`

| | |
| --- | --- |
| **Chain reads** | **Kupo** tip slot only (`kupoTipSlot`) |
| **DB reads** | Policy shard state, up to **8 × 30** collection docs (`fetchCollectionPage`), held collection if lease active |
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
| **Chain reads** | **Kupo** window fetch (default 1M slots). Optional `If-None-Match` → 304 (still validates stored `assets.complete`). **Kupo** tip when marking complete. Timeout → bisect down to 250k (`KUPO_MIN_SLOT_WINDOW`); after **5** failed attempts at a window, **skip** and advance cursor past it. |
| **DB reads** | Collection, batch asset metas, `fetchPolicyAssetRows` completeness, open `catalogWindow` recovery |
| **DB writes** | `collections/*` cursor/etag/`assetsComplete`, `catalogWindow.pending`; failures → `indexSyncFailures` |
| **Enqueues** | Batched **`sync-asset`** (12 units/msg); next window or `handoffPolicy` when window + completeness gates pass |

Does **not** resolve datums itself — fans out to workers.

#### `sync-asset` → `chain-indexer-policy`

| | |
| --- | --- |
| **Chain reads** | **Kupo** `/datums/{hash}` or inline datum; optional CIP-68 sibling ref from coordinator. **Koios** `POST /asset_info` when metadata still incomplete. |
| **DB reads** | `assets/{unit}` — **skip chain I/O when `complete`** |
| **DB writes** | `assets/{unit}`, `indexSyncFailures` on error, `bumpRun` (`cronFlow` only) |
| **Enqueues** | None directly; last unit in window triggers advance (next `sync-policy` or `handoffPolicy`) |

Policy dedupe: shard lease + idempotency on `sync-policy` / `sync-asset` keys; `pickPolicy` skips collections with active `syncStatus`.

```mermaid
flowchart LR
  SP["sync-policy<br/>Kupo window"]
  SA["sync-asset<br/>per unit"]
  GF["sync-retry-failures<br/>gap-fill"]
  F["indexSyncFailures"]
  SP -->|"incomplete units"| SA
  SA -->|"error"| F
  GF -->|"gapFill sync-asset"| SA
  SA -->|"DB complete? skip"| SA
  SA -->|"persistAssetMeta"| SA
  SA -->|"last in window"| SP
  SP -->|"caught up + complete"| H["handoffPolicy"]
```

### Chain-indexer Firestore map

```mermaid
flowchart LR
  subgraph indexDocs [index/* pipeline state]
    CR["cardano-chain-run<br/>runId, phase, counters, queueGeneration"]
    MD["cardano-mint-discover<br/>phase, nativeOffset, plutusOffset"]
    PS["cardano-policy-shards<br/>after, lease, currentPolicy"]
  end

  subgraph catalog [catalog data]
    COL["collections/{chain}:{policyId}"]
    AST["assets/{unit}"]
  end

  subgraph failures [sync failures]
    SF["indexSyncFailures/{id}"]
  end

  discoverMints --> MD
  discoverMints --> COL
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
  participant FS as Firestore

  Note over Cron: Vercel cron daily 00:00 UTC
  Cron->>Cron: isMarketIndexerAtCapacity?
  alt active venues >= MARKET_PARALLEL
    Cron-->>Cron: skip claim (filler still schedules)
  else slots available
    Cron->>QM: market-start (cronFlow)
  end
  Note over QM: filler market-start every 60s between daily crons
  QM->>QM: claim up to MARKET_PARALLEL scan steps
  QM->>QM: market-retry-failures (gap-fill when below cap)
  QM->>QM: scan-listings | scan-sales | scan-activity (windows)
  QM->>QM: scan-listing | scan-sale | scan-activity-tx (workers)
  Note over QM: per address: listings then sales then activity
  QM->>QM: rollup (home stats)
```

The Vercel cron runs **once daily** at **00:00 UTC** (`0 0 * * *`). It **skips claiming new work** when any watch address holds an active `marketLeaseUntil` or has `marketWindow.pending > 0`. Idle venues sitting at `listings`/`sales`/`activity` without a lease do **not** block the filler.

`market-start` also schedules itself every **60 seconds** (`MARKET_FILL_DELAY_SECONDS`) and enqueues **`rollup`** (~hourly idempotency bucket).

### Per-address state machine

```mermaid
stateDiagram-v2
  [*] --> wait
  wait --> listings: claimMarketWork (promote on claim)
  listings --> listings: next 2M slot window
  listings --> sales: window caught up to tip
  sales --> sales: next spent window
  sales --> activity: caught up
  activity --> activity: next spent window
  activity --> done: caught up
  done --> wait: restartMarketIfIdle (all addresses done)
```

`prepareMarketWork` only ensures discover rows exist — it does **not** bulk-promote venues from `wait` to `listings`. Up to **`MARKET_PARALLEL` (2)** watch addresses hold `marketLeaseUntil` at a time (lease gate scoped to watch addresses only). Phase handoffs call `kickMarketIfIdle` when a venue completes listings or sales and internal claim fails — it fills any empty parallel slots. Cursor for the active step lives in `index/{chain}-discover.addresses[addr].marketCursor`.

#### Resume-first claiming (`pickMarketClaim`)

`claimMarketWork` → `claimMarketsParallel` → `pickMarketClaims` in [`schedule.ts`](../packages/indexer/src/schedule.ts). Claim order:

1. **Lease gate:** if `countActiveMarketLeases >= MARKET_PARALLEL`, return no claims; otherwise claim up to the remaining slots.
2. **Tier A — in progress:** prefer venues already at `listings`, `sales`, or `activity` over `wait`. Among in-progress venues: phase priority `listings` → `sales` → `activity`, then lowest `marketCursor`, then address `localeCompare`.
3. **Tier B — wait:** pick lowest `marketCursor`, then address; promote `wait → listings` on claim (existing behavior).

Several venues may sit at `listings` (or other in-progress phases) in Firestore simultaneously; the filler resumes the earliest stalled walk instead of claiming new `wait` venues while tier A is non-empty. `beginMarketCursor` **heal** (expired lease + stored cursor) still re-enqueues the coordinator for that address and complements resume-first claiming.

#### Stale market lease heal (`detectMarketStalls`)

`market-start` and `kickMarketIfIdle` call `detectMarketStalls` before claiming. When a watch address holds `marketLeaseUntil > now`, has no `marketWindow.pending`, and no cursor/window progress for **`MARKET_STALL_MS`** (~12 min, `LEASE_MS × 4`), the lease is cleared (`marketLeaseUntil = 0`) so resume-first claim can reclaim the venue. Progress is tracked on `addresses[addr].marketUpdatedAt` (bumped on claim, cursor advance, and window fan-out/finish).

### Job reference

#### `market-start` → `market-indexer`

| | |
| --- | --- |
| **Chain reads** | None |
| **DB reads** | `index/{chain}-market-run`, discover address map |
| **DB writes** | `persistRun`, `prepareMarketWork`, `claimMarketWork` (lease up to `MARKET_PARALLEL` steps) |
| **Enqueues** | Up to `MARKET_PARALLEL` `scan-listings` / `scan-sales` / `scan-activity`, `rollup`, delayed `market-start` |

#### `scan-listings` → `market-indexer` (window coordinator)

| | |
| --- | --- |
| **Chain reads** | **Kupo** unspent matches at one script address, default 1M-slot window (bisect on timeout) |
| **DB reads** | Market run, open `marketWindow` on discover address |
| **DB writes** | `addresses[addr].marketWindow.pending` while workers run |
| **Enqueues** | Batched **`scan-listing`** (12 matches/msg, up to 32 parallel sends); `pending` = batch count; advance when pending = 0 |
| **Timing fields** | `kupoFetchMs`, `matchCount`, `fanOutMs`, `fanOutQueued` on coordinator result; **`market-listings-window`** event on advance (see below) |

#### `scan-listing` → `market-indexer`

| | |
| --- | --- |
| **Chain reads** | Datum per match (`matchesToUtxos`, concurrency 8; retryable errors isolated per match) |
| **DB reads** | Listing docs — **skip write if `runId` already matches** |
| **DB writes** | `listings/*`, `offers/*`, activity events, `indexSyncFailures` on decode/datum errors; last batch triggers `bumpRun` via window advance |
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

**Home rollup:** `index/home` is rebuilt by the hourly **`rollup`** job only (not on each listings window advance). Hero stats may lag by up to ~1 hour during active market indexing.

#### `scan-sales` / `scan-sale` → `market-indexer`

Coordinator fetches spent window and enqueues **`scan-sale`** per match. Worker classifies sale (Kupo spend tx + outputs), persists `sales/*` and volume. Advance step runs **`recordSpendActivity`** for the full window; stale listings deleted on last sales window; stale offers only after Kupo confirms UTXO gone.

Blockfrost fallback (`scanHistoricPage`) remains inline when Kupo spent is unsupported.

#### `scan-activity` / `scan-activity-tx` → `market-indexer`

Coordinator groups spent matches by spend tx and enqueues **`scan-activity-tx`**. Worker runs `spendObservation` + `eventsFromSpend` for one tx group.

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

  subgraph failures [sync failures]
    SF["indexSyncFailures/{id}"]
  end

  marketStart --> MR
  marketStart --> DISC
  marketStart --> SF
  scanListings --> DISC
  scanListings --> L
  scanListings --> O
  scanListing --> SF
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
| **Koios** | Chain mainly | `GET /native_script_list`, `GET /plutus_script_list`, `POST /asset_info`, `POST /script_info` |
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

Durable failures live in `indexSyncFailures/{id}` (deterministic id: `{chain}_{pipeline}_{entityType}_{entityKey}`). Code: [`sync-errors.ts`](../packages/indexer/src/sync-errors.ts), [`firebase.ts`](../packages/indexer/src/firebase.ts).

```mermaid
flowchart LR
  W["worker error"] --> R["recordSyncFailure<br/>transaction"]
  R --> F["indexSyncFailures"]
  GF["gap-fill filler"] -->|"gapFill job"| W2["retry worker"]
  W2 -->|"success"| X["resolveSyncFailure"]
  W2 -->|"fail again"| R
  F --> GF
```

| Pipeline | Records on | Gap-fill filler |
| -------- | ---------- | --------------- |
| Chain | `sync-asset`, `sync-policy` window fetch | `sync-retry-failures` from `chain-start` (24 assets/tick, per `policyShard`) |
| Market | `scan-listing`, `scan-sale`, `scan-activity-tx` | `market-retry-failures` from `market-start` (16/tick, resume-first venues) |

**Catalog complete:** `assetsComplete` needs zero retryable asset failures **and** every stored asset row `complete: true` (304 does not skip this). Permanent `kupo_no_quantity` is skipped in fan-out. **Market windows** block advance while retryable failures remain for that venue+window (`attempts < 5`). **Stale offers:** deleted only when Kupo shows the bid UTXO is gone.

Gap-fill jobs set `gapFill: true` so they do not decrement open window `pending`. Indexes in [`firestore.indexes.json`](../firestore.indexes.json) — deployed to `nft-market-b4008` (includes `policyShard` composites for chain gap-fill). Legacy failure rows missing `policyShard` are handled at runtime by `fetchRetryableFailures` global fallback; `backfillSyncFailurePolicyShards` remains in [`firebase.ts`](../packages/indexer/src/firebase.ts) for one-off ops only (not a committed CLI).

**Env:** `KUPO_SLOT_WINDOW` (1_000_000), `KUPO_MIN_SLOT_WINDOW` (250_000), `KUPO_MATCH_TIMEOUT_MS` (22_000), `KUPO_TIMEOUT_MAX_RETRIES` (1), `SYNC_ASSET_CONCURRENCY` (4), `FANOUT_CONCURRENCY` (32).

---

## Recovery (in-pipeline only)

There are **no committed offline repair/backfill CLIs**. Recovery is handled by the two cron pipelines, fillers, stall detection, and gap-fill — or by pausing/resuming via Vercel (see [indexer-pause.md](./indexer-pause.md)).

| Symptom | Action |
| ------- | ------ |
| Chain stall: orphan shard (`currentPolicy` set, lease expired) after 429 / queue failure | **Wait ~15 min** — `refresh-policies` auto-resumes `sync-policy`. Do **not** reset chain cursors. |
| Chain stall: active lease + no catalog progress **> 2 h** | `detectPolicyStalls` releases lease; filler re-seeks. |
| Market: venues stuck at `listings`/`sales` while filler keeps promoting `wait` | Resume-first claiming reclaims in-progress venues; deploy fix if needed. |
| Market stall: active lease + `pending=0` + cursor unchanged **> ~12 min** | `detectMarketStalls` on filler tick releases lease. |
| Retryable asset/listing/sale failures | `sync-retry-failures` / `market-retry-failures` gap-fill from cron fillers |
| Cron always `{ skipped }` after dead queue consumers | Re-enable crons + promote deployment with queue consumers; clear stale leases via Firestore (`releaseIndexerLocks` in [`firebase.ts`](../packages/indexer/src/firebase.ts)) if needed |
| Collection catalog out of date | UI **Resync** → [`prepareCollectionResync`](../packages/indexer/src/resync-collection.ts) (chain-only, on-demand queue) |

Orphan shard recovery preserves mint-discover offsets, policy seek cursors (`after`), and per-collection `catalogCursorSlot`. See [indexer-pause.md](./indexer-pause.md) for pause/resume.
