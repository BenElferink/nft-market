/** Bump to orphan in-flight jobs from the previous pipeline revision. */
export const CHAIN_QUEUE_GENERATION = "chain-v1";
export const MARKET_QUEUE_GENERATION = "market-v1";

/** How many venue addresses may walk Kupo at once. */
export const DISCOVER_PARALLEL = 2;
/** One in-flight policy sync per shard. Shards split the policy id space. */
export const POLICY_SHARD_COUNT = 4;
/** How many watch addresses may walk Kupo at once (listings, sales, activity). */
export const MARKET_PARALLEL = 2;

function envInt(name: string, fallback: number): number {
  const raw = process.env[name];
  if (raw == null || raw === "") return fallback;
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

/** Slot span of one Kupo window fetch. Override via `KUPO_SLOT_WINDOW` (default 1M). */
export const KUPO_SLOT_WINDOW = envInt("KUPO_SLOT_WINDOW", 1_000_000);
/**
 * Park a policy window only after it still times out at this span.
 * Default 16k — small enough that a 250k timeout can keep splitting before a gap is parked.
 */
export const KUPO_MIN_SLOT_WINDOW = envInt("KUPO_MIN_SLOT_WINDOW", 16_000);
/** First timeout of a wide window retries a 250k slice instead of another 500k half. */
export const KUPO_HEAVY_SLOT_WINDOW = envInt("KUPO_HEAVY_SLOT_WINDOW", 250_000);
/** Cap for empty market windows that double after a zero-match fetch. */
export const MARKET_SLOT_WINDOW_MAX = envInt("MARKET_SLOT_WINDOW_MAX", 8_000_000);

export const DISCOVER_SLOT_WINDOW = KUPO_SLOT_WINDOW;
export const MARKET_SLOT_WINDOW = KUPO_SLOT_WINDOW;
export const POLICY_SLOT_WINDOW = KUPO_SLOT_WINDOW;

/** Split an oversized slot window in half for retry after Kupo timeout. */
export function bisectSlotWindow(
  createdAfter: number,
  createdBefore: number,
): Array<[number, number]> | null {
  const span = createdBefore - createdAfter;
  if (span <= KUPO_MIN_SLOT_WINDOW) return null;
  const mid = createdAfter + Math.floor(span / 2);
  return [
    [createdAfter, mid],
    [mid, createdBefore],
  ];
}

/**
 * Next single slice after a Kupo timeout. Wide windows start at 250k.
 * Returns null at the park floor — the caller must not advance the cursor.
 */
export function narrowSlotWindow(
  createdAfter: number,
  createdBefore: number,
): [number, number] | null {
  const span = createdBefore - createdAfter;
  if (span <= KUPO_MIN_SLOT_WINDOW) return null;
  if (span > KUPO_HEAVY_SLOT_WINDOW) {
    return [createdAfter, createdAfter + KUPO_HEAVY_SLOT_WINDOW];
  }
  const mid = createdAfter + Math.floor(span / 2);
  if (mid <= createdAfter || mid >= createdBefore) return null;
  return [createdAfter, mid];
}

/** Empty market windows double until `MARKET_SLOT_WINDOW_MAX`. A hit shrinks back to the default. */
export function nextMarketSlotSpan(span: number, empty: boolean): number {
  const current = span > 0 ? span : KUPO_SLOT_WINDOW;
  if (!empty) return KUPO_SLOT_WINDOW;
  return Math.min(current * 2, MARKET_SLOT_WINDOW_MAX);
}

export const LEASE_MS = 3 * 60_000;
/** Release a venue lease when cursor/window progress stalls longer than four renewals. */
export const MARKET_STALL_MS = LEASE_MS * 4;
/** Short enough that a lost message can be requeued by the next filler, long enough to cover retries. */
export const MESSAGE_RETENTION_SECONDS = 20 * 60;
/** Chain + market filler interval while work is in flight, and cron idempotency bucket width. */
export const FILL_DELAY_MS = 60_000;
/** Filler interval when a pipeline has nothing leased and nothing to claim. */
export const FILL_IDLE_DELAY_MS = 5 * 60_000;

export function fillerDelayMs(workInFlight: boolean): number {
  return workInFlight ? FILL_DELAY_MS : FILL_IDLE_DELAY_MS;
}

/** Skip a lease rewrite when the lease still has more than a minute left. */
export function shouldRenewLease(leaseUntil: number, now: number, slackMs = 60_000): boolean {
  return leaseUntil - now <= slackMs;
}
export const POLICY_SEEK_PAGE = 30;
/** Cooldown before a shard re-seeks the next policy after finishing one. */
export const SHARD_IDLE_MS = 60_000;

/** Shorter cooldown when no shard holds a lease — refresh re-seeks sooner after wrap-with-no-work. */
export function shardIdleMs(activeLeases: number): number {
  return activeLeases === 0 ? SHARD_IDLE_MS / 3 : SHARD_IDLE_MS;
}

/** Matches per scan-listing worker message during venue listings fan-out. */
export const SCAN_LISTING_BATCH_SIZE = 12;
/** Datum resolution concurrency inside a batched scan-listing worker. */
export const SCAN_LISTING_CONCURRENCY = 8;

/** How many enqueue calls to run at once when fanning out window workers. Override via `FANOUT_CONCURRENCY`. */
export const FANOUT_CONCURRENCY = envInt("FANOUT_CONCURRENCY", 32);

export function listingWindowBatchCount(matchCount: number): number {
  if (matchCount <= 0) return 0;
  return Math.ceil(matchCount / SCAN_LISTING_BATCH_SIZE);
}

export const TOPICS = {
  chainDiscover: "chain-indexer-discover",
  chainPolicy: "chain-indexer-policy",
  chainAsset: "chain-indexer-asset",
  market: "market-indexer",
  marketItem: "market-indexer-item",
} as const;

export type PolicyShard = 0 | 1 | 2 | 3;
export const POLICY_SHARDS: PolicyShard[] = [0, 1, 2, 3];
export type MarketKind = "listings" | "sales" | "activity";

export type MarketWindowState = {
  kind: MarketKind;
  createdAfter: number;
  createdBefore: number;
  pending: number;
  /** Wall-clock start for listings-window timing (set on fan-out). */
  startedAt?: number;
  /** Present for per-policy resync windows. */
  policyId?: string;
  addressIndex?: number;
};

export type AddrCursor = {
  cursor: number;
  caughtUp: boolean;
  leaseUntil: number;
  market: "wait" | MarketKind | "done";
  marketCursor: number;
  marketLeaseUntil: number;
  /** Last market cursor/window progress — used for stale-lease heal. */
  marketUpdatedAt?: number;
  marketWindow?: MarketWindowState;
};

export function indexerTopic(type: string): string {
  if (type === "discover-mints" || type === "discover-blocks" || type === "chain-start") {
    return TOPICS.chainDiscover;
  }
  if (type === "finish-policy") return TOPICS.chainPolicy;
  if (type === "sync-asset") return TOPICS.chainAsset;
  if (type === "sync-policy" || type === "sync-retry-failures" || type === "refresh-policies") {
    return TOPICS.chainPolicy;
  }
  if (type === "scan-listing" || type === "scan-sale" || type === "scan-activity-tx") {
    return TOPICS.marketItem;
  }
  if (
    type === "scan-listings" ||
    type === "scan-sales" ||
    type === "scan-activity" ||
    type === "sync-market-policy" ||
    type === "market-retry-failures" ||
    type === "rollup" ||
    type === "market-start"
  ) {
    return TOPICS.market;
  }
  return TOPICS.chainDiscover;
}

export function emptyAddr(): AddrCursor {
  return {
    cursor: 1,
    caughtUp: false,
    leaseUntil: 0,
    market: "wait",
    marketCursor: 1,
    marketLeaseUntil: 0,
  };
}

export function policyShard(policyId: string): PolicyShard {
  const head = policyId.trim().toLowerCase()[0] ?? "0";
  const n = Number.parseInt(head, 16);
  if (!Number.isFinite(n)) return 0;
  return Math.min(3, Math.floor(n / 4)) as PolicyShard;
}

/** `startAfter` cursor so a shard walk begins at its first policy id. */
export function shardScanStart(shard: PolicyShard): string | undefined {
  if (shard === 0) return undefined;
  const prefix = (["4", "8", "c"] as const)[shard - 1];
  return `${prefix}${"f".repeat(55)}`;
}

export function shardContains(shard: PolicyShard, policyId: string): boolean {
  return policyShard(policyId) === shard;
}

export { needsChainPolicySync as needsPolicySync, POLICY_RECHECK_SLOTS } from "./catalog-sync.ts";
import { needsChainPolicySync, type CollectionSyncGate } from "./catalog-sync.ts";

export type PolicyCandidate = CollectionSyncGate & { policyId: string };

export function pickPolicy(
  shard: PolicyShard,
  page: PolicyCandidate[],
  pageSize: number,
  tip = 0,
): { policyId: string } | { seekAfter: string } | { wrap: true } {
  let lastInShard: string | undefined;
  let leftShard = false;
  for (const row of page) {
    if (!shardContains(shard, row.policyId)) {
      if (lastInShard) leftShard = true;
      continue;
    }
    lastInShard = row.policyId;
    if (row.syncStatus === "queued" || row.syncStatus === "processing") continue;
    if (needsChainPolicySync(row, tip)) return { policyId: row.policyId };
  }
  if (leftShard || !lastInShard || page.length < pageSize) return { wrap: true };
  return { seekAfter: lastInShard };
}

export function discoverCandidates(
  addresses: string[],
  cursors: Record<string, Pick<AddrCursor, "cursor" | "caughtUp" | "leaseUntil"> | undefined>,
  now: number,
  limit: number,
): string[] {
  return addresses
    .filter((address) => {
      const row = cursors[address];
      if (!row) return true;
      if (row.caughtUp) return false;
      return row.leaseUntil <= now;
    })
    .sort((left, right) => (cursors[left]?.cursor ?? 1) - (cursors[right]?.cursor ?? 1))
    .slice(0, limit);
}

export function claimDiscover(
  addresses: string[],
  map: Record<string, AddrCursor>,
  now: number,
  limit: number,
): { map: Record<string, AddrCursor>; claimed: Array<{ address: string; cursor: number }> } {
  const picked = discoverCandidates(addresses, map, now, limit);
  if (!picked.length) return { map, claimed: [] };
  const next = cloneAddrs(map);
  const claimed = picked.map((address) => {
    const prev = next[address] ?? emptyAddr();
    next[address] = { ...prev, leaseUntil: now + LEASE_MS, caughtUp: false };
    return { address, cursor: prev.cursor };
  });
  return { map: next, claimed };
}

export function beginObject(
  row: AddrCursor | undefined,
  cursor: number,
  now: number,
): { ok: true; row: AddrCursor } | { ok: false } {
  if (!row || row.cursor !== cursor) return { ok: false };
  return { ok: true, row: { ...row, leaseUntil: now + LEASE_MS } };
}

export function advanceDiscover(
  addresses: string[],
  map: Record<string, AddrCursor>,
  address: string,
  nextCursor: number,
  caughtUp: boolean,
  now: number,
): {
  map: Record<string, AddrCursor>;
  nextDiscover?: { address: string; cursor: number };
} {
  const next = cloneAddrs(map);
  const row = { ...(next[address] ?? emptyAddr()) };
  if (!caughtUp) {
    row.cursor = nextCursor;
    row.caughtUp = false;
    row.leaseUntil = now + LEASE_MS;
    next[address] = row;
    return { map: next, nextDiscover: { address, cursor: nextCursor } };
  }
  row.cursor = nextCursor;
  row.caughtUp = true;
  row.leaseUntil = 0;
  next[address] = row;
  const opened = claimDiscover(addresses, next, now, 1);
  return { map: opened.map, nextDiscover: opened.claimed[0] };
}

/** Ensure every watch address has a discover row. Does not promote venues out of `wait`. */
export function ensureMarketAddresses(
  addresses: string[],
  map: Record<string, AddrCursor>,
): Record<string, AddrCursor> {
  const next = cloneAddrs(map);
  let changed = false;
  for (const address of addresses) {
    if (!next[address]) {
      next[address] = emptyAddr();
      changed = true;
    }
  }
  return changed ? next : map;
}

function marketVenueActive(row: AddrCursor | undefined, now: number): boolean {
  if (!row) return false;
  if ((row.marketLeaseUntil ?? 0) > now) return true;
  return (row.marketWindow?.pending ?? 0) > 0;
}

export function countActiveMarketLeases(
  addresses: string[],
  map: Record<string, AddrCursor>,
  now: number,
): number {
  return addresses.filter((address) => (map[address]?.marketLeaseUntil ?? 0) > now).length;
}

export function countActiveMarketVenues(
  addresses: string[],
  map: Record<string, AddrCursor>,
  now: number,
): number {
  return addresses.filter((address) => marketVenueActive(map[address], now)).length;
}

/** True while a venue holds an active lease or has in-flight window workers. */
export function marketIndexerInProcess(
  addresses: string[],
  map: Record<string, AddrCursor>,
  now = Date.now(),
): boolean {
  return countActiveMarketVenues(addresses, map, now) > 0;
}

/** True when no additional market walk can start (lease + pending window cap). */
export function marketIndexerAtCapacity(
  addresses: string[],
  map: Record<string, AddrCursor>,
  now = Date.now(),
): boolean {
  return countActiveMarketVenues(addresses, map, now) >= MARKET_PARALLEL;
}

/** Restart market walks when every address finished a full listings→sales→activity cycle. */
export function restartMarketIfIdle(
  addresses: string[],
  map: Record<string, AddrCursor>,
): Record<string, AddrCursor> {
  const ready = addresses.filter((address) => {
    const row = map[address];
    return row && row.market !== "wait";
  });
  if (!ready.length) return map;
  const allDone = ready.every((address) => map[address]?.market === "done");
  if (!allDone) return map;
  const next = cloneAddrs(map);
  for (const address of ready) {
    const row = next[address]!;
    next[address] = { ...row, market: "wait", marketLeaseUntil: 0 };
  }
  return next;
}

export const MARKET_PHASE_PRIORITY: Record<MarketKind | "wait" | "done", number> = {
  listings: 0,
  sales: 1,
  activity: 2,
  wait: 3,
  done: 99,
};

function compareMarketClaim(
  left: string,
  right: string,
  map: Record<string, AddrCursor>,
  usePhasePriority: boolean,
): number {
  const leftRow = map[left]!;
  const rightRow = map[right]!;
  if (usePhasePriority) {
    const leftPhase = leftRow.market as MarketKind;
    const rightPhase = rightRow.market as MarketKind;
    const byPhase = MARKET_PHASE_PRIORITY[leftPhase] - MARKET_PHASE_PRIORITY[rightPhase];
    if (byPhase !== 0) return byPhase;
  }
  const byCursor = (leftRow.marketCursor ?? 1) - (rightRow.marketCursor ?? 1);
  if (byCursor !== 0) return byCursor;
  return left.localeCompare(right);
}

/** Pick the next market address: in-progress phases before wait, then cursor asc. */
export function pickMarketClaim(
  addresses: string[],
  map: Record<string, AddrCursor>,
  now: number,
): string | null {
  return pickMarketClaims(addresses, map, now, 1)[0] ?? null;
}

/** Pick up to `limit` market addresses without active leases. */
export function pickMarketClaims(
  addresses: string[],
  map: Record<string, AddrCursor>,
  now: number,
  limit: number,
): string[] {
  if (limit <= 0 || countActiveMarketLeases(addresses, map, now) >= MARKET_PARALLEL) {
    return [];
  }

  const inProgress: string[] = [];
  const waiting: string[] = [];
  for (const address of addresses) {
    const row = map[address];
    if (!row || row.market === "done") continue;
    if ((row.marketLeaseUntil ?? 0) > now) continue;
    if (row.market === "wait") waiting.push(address);
    else inProgress.push(address);
  }

  const pickBest = (candidates: string[], usePhasePriority: boolean): string[] =>
    [...candidates].sort((left, right) => compareMarketClaim(left, right, map, usePhasePriority));

  const ordered = [...pickBest(inProgress, true), ...pickBest(waiting, false)];
  const slots = Math.min(limit, MARKET_PARALLEL - countActiveMarketLeases(addresses, map, now));
  return ordered.slice(0, slots);
}

function claimMarketAddress(
  map: Record<string, AddrCursor>,
  address: string,
  now: number,
): { map: Record<string, AddrCursor>; claimed: { address: string; kind: MarketKind; cursor: number } | null } {
  const row = map[address];
  if (!row || row.market === "done") return { map, claimed: null };
  const kind: MarketKind = row.market === "wait" ? "listings" : row.market;
  const next = cloneAddrs(map);
  const updated = { ...next[address]! };
  updated.market = kind;
  updated.marketLeaseUntil = now + LEASE_MS;
  updated.marketUpdatedAt = now;
  if (row.market === "wait") {
    updated.marketCursor = row.marketCursor || 1;
  }
  next[address] = updated;
  return { map: next, claimed: { address, kind, cursor: updated.marketCursor } };
}

/** Claim up to `limit` market steps. Independent of chain discover progress. */
export function claimMarketsParallel(
  addresses: string[],
  map: Record<string, AddrCursor>,
  now: number,
  limit = MARKET_PARALLEL,
): {
  map: Record<string, AddrCursor>;
  claimed: Array<{ address: string; kind: MarketKind; cursor: number }>;
} {
  let next = map;
  const claimed: Array<{ address: string; kind: MarketKind; cursor: number }> = [];
  for (const address of pickMarketClaims(addresses, next, now, limit)) {
    const applied = claimMarketAddress(next, address, now);
    next = applied.map;
    if (applied.claimed) claimed.push(applied.claimed);
  }
  return { map: next, claimed };
}

/** Claim the next market step. Independent of chain discover progress. */
export function claimMarketIndependent(
  addresses: string[],
  map: Record<string, AddrCursor>,
  now: number,
): { map: Record<string, AddrCursor>; claimed: { address: string; kind: MarketKind; cursor: number } | null } {
  const result = claimMarketsParallel(addresses, map, now, 1);
  return { map: result.map, claimed: result.claimed[0] ?? null };
}

export function advanceMarket(
  map: Record<string, AddrCursor>,
  addresses: string[],
  address: string,
  kind: MarketKind,
  nextCursor: number,
  caughtUp: boolean,
  now: number,
): {
  map: Record<string, AddrCursor>;
  next?: { address: string; kind: MarketKind; cursor: number };
} {
  const row = map[address];
  if (!row || row.market !== kind) return { map };
  const next = cloneAddrs(map);
  const updated = { ...next[address]! };
  if (!caughtUp) {
    updated.marketCursor = nextCursor;
    updated.marketLeaseUntil = now + LEASE_MS;
    updated.marketUpdatedAt = now;
    next[address] = updated;
    return { map: next, next: { address, kind, cursor: nextCursor } };
  }
  if (kind === "listings") {
    updated.market = "sales";
    updated.marketCursor = 1;
    updated.marketLeaseUntil = now + LEASE_MS;
    updated.marketUpdatedAt = now;
    next[address] = updated;
    return { map: next, next: { address, kind: "sales", cursor: 1 } };
  }
  if (kind === "sales") {
    updated.market = "activity";
    updated.marketCursor = 1;
    updated.marketLeaseUntil = now + LEASE_MS;
    updated.marketUpdatedAt = now;
    next[address] = updated;
    return { map: next, next: { address, kind: "activity", cursor: 1 } };
  }
  updated.market = "done";
  updated.marketLeaseUntil = 0;
  updated.marketUpdatedAt = now;
  next[address] = updated;
  const claimed = claimMarketIndependent(addresses, next, now);
  return { map: claimed.map, next: claimed.claimed ?? undefined };
}

function cloneAddrs(map: Record<string, AddrCursor>): Record<string, AddrCursor> {
  return Object.fromEntries(Object.entries(map).map(([key, row]) => [key, { ...row }]));
}

const ACTIVE_MARKET_PHASES = new Set<MarketKind>(["listings", "sales", "activity"]);

function marketProgressAt(row: AddrCursor, now: number): number {
  if (row.marketUpdatedAt) return row.marketUpdatedAt;
  if ((row.marketLeaseUntil ?? 0) > now) return row.marketLeaseUntil - LEASE_MS;
  return 0;
}

/** True when a venue holds a lease with no in-flight window and no recent cursor progress. */
export function isMarketAddressStalled(row: AddrCursor, now: number): boolean {
  if (!ACTIVE_MARKET_PHASES.has(row.market as MarketKind)) return false;
  if ((row.marketLeaseUntil ?? 0) <= now) return false;
  if ((row.marketWindow?.pending ?? 0) > 0) return false;
  const progressAt = marketProgressAt(row, now);
  if (progressAt <= 0) return false;
  return now - progressAt > MARKET_STALL_MS;
}

/**
 * True when a listings/sales/activity window still has pending units, the lease
 * is already gone, and `marketUpdatedAt` has not moved for `MARKET_STALL_MS`.
 * A live worker bumps `marketUpdatedAt` on each finished unit, so a slow window stays.
 */
export function isAbandonedMarketWindow(row: AddrCursor, now: number): boolean {
  if (!ACTIVE_MARKET_PHASES.has(row.market as MarketKind)) return false;
  if ((row.marketLeaseUntil ?? 0) > now) return false;
  if ((row.marketWindow?.pending ?? 0) <= 0) return false;
  if (!row.marketUpdatedAt) return false;
  return now - row.marketUpdatedAt > MARKET_STALL_MS;
}

export type MarketStallReport = {
  released: number;
  addresses: string[];
};

/** Clear stale leases and abandoned windows so resume-first claim can restart the same phase. */
export function releaseMarketStallsFromState(
  addresses: string[],
  map: Record<string, AddrCursor>,
  now: number,
): { map: Record<string, AddrCursor>; report: MarketStallReport } {
  const next = cloneAddrs(map);
  const released: string[] = [];
  let changed = false;
  for (const address of addresses) {
    let row = next[address];
    if (!row) continue;
    if (
      !row.marketUpdatedAt &&
      ACTIVE_MARKET_PHASES.has(row.market as MarketKind) &&
      (row.marketLeaseUntil ?? 0) > now
    ) {
      row = { ...row, marketUpdatedAt: row.marketLeaseUntil - LEASE_MS };
      next[address] = row;
      changed = true;
    }
    if (isAbandonedMarketWindow(row, now)) {
      const { marketWindow: _drop, ...rest } = row;
      next[address] = { ...rest, marketLeaseUntil: 0 };
      released.push(address);
      changed = true;
      continue;
    }
    if (!isMarketAddressStalled(row, now)) continue;
    next[address] = { ...row, marketLeaseUntil: 0 };
    released.push(address);
    changed = true;
  }
  return {
    map: changed ? next : map,
    report: { released: released.length, addresses: released },
  };
}
