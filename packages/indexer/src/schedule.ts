/** Bump this to make in-flight jobs from the previous pipeline no-op. */
export const QUEUE_GENERATION = "v2";

/** How many venue addresses may walk Kupo at once. */
export const DISCOVER_PARALLEL = 2;
/** One in-flight policy sync per shard. Shards split the policy id space. */
export const POLICY_SHARD_COUNT = 3;
/** One market address (listings, then sales, then activity) at a time. */
export const MARKET_PARALLEL = 1;

/** Slot span of one discover or market message. Small enough to finish before the function timeout. */
export const DISCOVER_SLOT_WINDOW = 2_000_000;
export const MARKET_SLOT_WINDOW = DISCOVER_SLOT_WINDOW;
export const POLICY_SLOT_WINDOW = 10_000_000;

export const LEASE_MS = 3 * 60_000;
/** Short enough that a lost message can be requeued by the next filler, long enough to cover retries. */
export const MESSAGE_RETENTION_SECONDS = 20 * 60;
export const FILL_DELAY_SECONDS = 15 * 60;
export const POLICY_SEEK_PAGE = 30;
export const SHARD_IDLE_MS = 15 * 60_000;

export const TOPICS = {
  discover: "indexer-discover",
  policy: "indexer-policy",
  market: "indexer-market",
} as const;

export type PolicyShard = 0 | 1 | 2;
export type MarketKind = "listings" | "sales" | "activity";

export type AddrCursor = {
  cursor: number;
  caughtUp: boolean;
  leaseUntil: number;
  market: "wait" | MarketKind | "done";
  marketCursor: number;
  marketLeaseUntil: number;
};

export function indexerTopic(type: string): string {
  if (type === "sync-policy" || type === "refresh-policies") return TOPICS.policy;
  if (type === "scan-listings" || type === "scan-sales" || type === "scan-activity" || type === "rollup") {
    return TOPICS.market;
  }
  return TOPICS.discover;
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
  if (head < "6") return 0;
  if (head < "b") return 1;
  return 2;
}

/** `startAfter` cursor so a shard walk begins at its first policy id. */
export function shardScanStart(shard: PolicyShard): string | undefined {
  if (shard === 0) return undefined;
  if (shard === 1) return `5${"f".repeat(55)}`;
  return `a${"f".repeat(55)}`;
}

export function shardContains(shard: PolicyShard, policyId: string): boolean {
  return policyShard(policyId) === shard;
}

/** Slots of tip lag before a finished, still-open policy is worth another Kupo call. */
export const POLICY_RECHECK_SLOTS = 200_000;

export type PolicyCandidate = {
  policyId: string;
  assetsComplete?: boolean;
  policyLocked?: boolean;
  catalogCursorSlot?: number;
};

/**
 * Incomplete policies need a window. Locked, finished policies stay put.
 * A finished policy that can still mint is checked again only after the tip
 * has moved, so a full pass does not re-read every open policy.
 */
export function needsPolicySync(row: PolicyCandidate, tip = 0): boolean {
  if (row.assetsComplete !== true) return true;
  if (row.policyLocked === true) return false;
  return tip > 0 && (row.catalogCursorSlot ?? 0) + POLICY_RECHECK_SLOTS < tip;
}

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
    if (needsPolicySync(row, tip)) return { policyId: row.policyId };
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
  nextMarket?: { address: string; kind: MarketKind; cursor: number };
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
  if (row.market === "wait") {
    row.market = "listings";
    row.marketCursor = 1;
  }
  next[address] = row;
  const opened = claimDiscover(addresses, next, now, 1);
  const market = claimMarket(opened.map, now);
  return { map: market.map, nextDiscover: opened.claimed[0], nextMarket: market.claimed ?? undefined };
}

export function claimMarket(
  map: Record<string, AddrCursor>,
  now: number,
): { map: Record<string, AddrCursor>; claimed: { address: string; kind: MarketKind; cursor: number } | null } {
  if (Object.values(map).some((row) => row.marketLeaseUntil > now)) {
    return { map, claimed: null };
  }
  const address = Object.keys(map).find((key) => {
    const row = map[key];
    return row?.caughtUp && row.market !== "done" && row.marketLeaseUntil <= now;
  });
  if (!address) return { map, claimed: null };
  const next = cloneAddrs(map);
  const row = { ...next[address]! };
  const kind: MarketKind = row.market === "wait" || row.market === "done" ? "listings" : row.market;
  row.market = kind;
  row.marketLeaseUntil = now + LEASE_MS;
  next[address] = row;
  return { map: next, claimed: { address, kind, cursor: row.marketCursor } };
}

export function advanceMarket(
  map: Record<string, AddrCursor>,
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
    next[address] = updated;
    return { map: next, next: { address, kind, cursor: nextCursor } };
  }
  if (kind === "listings") {
    updated.market = "sales";
    updated.marketCursor = 1;
    updated.marketLeaseUntil = now + LEASE_MS;
    next[address] = updated;
    return { map: next, next: { address, kind: "sales", cursor: 1 } };
  }
  if (kind === "sales") {
    updated.market = "activity";
    updated.marketCursor = 1;
    updated.marketLeaseUntil = now + LEASE_MS;
    next[address] = updated;
    return { map: next, next: { address, kind: "activity", cursor: 1 } };
  }
  updated.market = "done";
  updated.marketLeaseUntil = 0;
  next[address] = updated;
  const claimed = claimMarket(next, now);
  return { map: claimed.map, next: claimed.claimed ?? undefined };
}

function cloneAddrs(map: Record<string, AddrCursor>): Record<string, AddrCursor> {
  return Object.fromEntries(Object.entries(map).map(([key, row]) => [key, { ...row }]));
}
