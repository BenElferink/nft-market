import type { ChainId } from "@aggro/types";
import { LIVE_CHAINS, resolveChain } from "@aggro/types";
import { marketWatchAddresses } from "../config.ts";
import { mergeHomeRollups } from "../home.ts";
import { applyMintDiscoverProposal } from "../mint-discover.ts";
import {
  applyBlockPoint,
  BLOCK_CURSOR_ORIGIN,
  resumeBlockPoint,
} from "../block-discover.ts";
import {
  advanceDiscover,
  advanceMarket,
  claimDiscover,
  claimMarketsParallel,
  emptyAddr,
  ensureMarketAddresses,
  LEASE_MS,
  MARKET_PARALLEL,
  marketIndexerAtCapacity,
  marketIndexerInProcess,
  POLICY_SHARDS,
  policyShard,
  releaseMarketStallsFromState,
  restartMarketIfIdle,
  shardIdleMs,
  shardScanStart,
  shouldRenewLease,
  type AddrCursor,
  type MarketKind,
  type MarketStallReport,
  type MarketWindowState,
  type PolicyShard,
} from "../schedule.ts";
import {
  clearStuckCollectionSync,
  fetchCollection,
  fetchCollectionUpdatedAt,
} from "./catalog.ts";
import { asNumber, databaseConfigured, query, withTx, type SqlClient } from "./pool.ts";
import {
  blockPointFromFields,
  canEnqueueDiscoverFromState,
  countOrphanedPolicyShards,
  emptyIndexCursor,
  isChainIndexerBlockedFromState,
  isOrphanedPolicyShard,
  jsonClone,
  mintDiscoverStateFromDoc,
  POLICY_STALL_MS,
  stripHomeArrays,
  type HomeRollup,
  type HomeStats,
  type IndexCursor,
  type IndexPipeline,
  type IndexRun,
  type IndexRunPhase,
  type MintDiscoverState,
  type PolicyShardState,
  type PolicyStallReport,
} from "./types.ts";

export {
  canEnqueueDiscoverFromState,
  countOrphanedPolicyShards,
  isChainIndexerBlockedFromState,
  isOrphanedPolicyShard,
  POLICY_STALL_MS,
};
export type { PolicyShardState, PolicyStallReport };

type RunRow = { body: IndexRun };

function emptyShards(): PolicyShardState[] {
  return POLICY_SHARDS.map((shard) => {
    const after = shardScanStart(shard);
    return { ...(after ? { after } : {}), leaseUntil: 0, idleUntil: 0 };
  });
}

function mergeShards(stored: Array<Partial<PolicyShardState> | undefined> | undefined): PolicyShardState[] {
  return emptyShards().map((row, index) => {
    const extra = stored?.[index];
    if (!extra) return row;
    return {
      after: extra.after ?? row.after,
      leaseUntil: asNumber(extra.leaseUntil),
      idleUntil: asNumber(extra.idleUntil),
      currentPolicy: extra.currentPolicy,
    };
  });
}

async function ensureShardRows(chain: ChainId, client: SqlClient): Promise<void> {
  const desk = resolveChain(chain);
  const empty = emptyShards();
  for (const shard of POLICY_SHARDS) {
    const row = empty[shard]!;
    await query(
      `INSERT INTO policy_shards (chain, shard, after_policy, lease_until, idle_until, current_policy)
       VALUES ($1,$2,$3,$4,$5,$6)
       ON CONFLICT (chain, shard) DO NOTHING`,
      [desk, shard, row.after ?? null, row.leaseUntil, row.idleUntil, row.currentPolicy ?? null],
      client,
    );
  }
}

async function readShardRows(chain: ChainId, client: SqlClient, lock: boolean): Promise<PolicyShardState[]> {
  await ensureShardRows(chain, client);
  const result = await query<{
    shard: number;
    after_policy: string | null;
    lease_until: string | number;
    idle_until: string | number;
    current_policy: string | null;
  }>(
    `SELECT shard, after_policy, lease_until, idle_until, current_policy
     FROM policy_shards WHERE chain = $1 ORDER BY shard${lock ? " FOR UPDATE" : ""}`,
    [resolveChain(chain)],
    client,
  );
  const stored: Array<Partial<PolicyShardState>> = [];
  for (const row of result.rows) {
    stored[row.shard] = {
      ...(row.after_policy ? { after: row.after_policy } : {}),
      leaseUntil: asNumber(row.lease_until),
      idleUntil: asNumber(row.idle_until),
      ...(row.current_policy ? { currentPolicy: row.current_policy } : {}),
    };
  }
  return mergeShards(stored);
}

async function writeShards(chain: ChainId, shards: PolicyShardState[], client: SqlClient): Promise<void> {
  const desk = resolveChain(chain);
  for (const shard of POLICY_SHARDS) {
    const row = shards[shard]!;
    await query(
      `UPDATE policy_shards
       SET after_policy = $3, lease_until = $4, idle_until = $5, current_policy = $6
       WHERE chain = $1 AND shard = $2`,
      [desk, shard, row.after ?? null, row.leaseUntil ?? 0, row.idleUntil ?? 0, row.currentPolicy ?? null],
      client,
    );
  }
}

async function withShards<T>(
  chain: ChainId,
  update: (shards: PolicyShardState[]) => { shards: PolicyShardState[]; result: T },
): Promise<T> {
  if (!databaseConfigured()) return update(emptyShards()).result;
  return withTx(async (client) => {
    const current = await readShardRows(chain, client, true);
    const { shards, result } = update(current);
    if (shards !== current) await writeShards(chain, shards, client);
    return result;
  });
}

async function loadShards(chain: ChainId): Promise<PolicyShardState[]> {
  if (!databaseConfigured()) return emptyShards();
  return withTx((client) => readShardRows(chain, client, false));
}

async function readAddressMap(chain: ChainId, client: SqlClient, lock: boolean): Promise<Record<string, AddrCursor>> {
  const result = await query<{ address: string; body: AddrCursor }>(
    `SELECT address, body FROM discover_addresses WHERE chain = $1${lock ? " FOR UPDATE" : ""}`,
    [resolveChain(chain)],
    client,
  );
  const map: Record<string, AddrCursor> = {};
  for (const row of result.rows) map[row.address] = row.body;
  return map;
}

async function writeAddressMap(chain: ChainId, map: Record<string, AddrCursor>, client: SqlClient): Promise<void> {
  const desk = resolveChain(chain);
  const addresses = Object.keys(map);
  await query(
    `DELETE FROM discover_addresses WHERE chain = $1 AND NOT (address = ANY($2::text[]))`,
    [desk, addresses],
    client,
  );
  for (const [address, body] of Object.entries(map)) {
    await query(
      `INSERT INTO discover_addresses (chain, address, body) VALUES ($1,$2,$3::jsonb)
       ON CONFLICT (chain, address) DO UPDATE SET body = EXCLUDED.body`,
      [desk, address, JSON.stringify(body)],
      client,
    );
  }
}

async function withDiscover<T>(
  chain: ChainId,
  update: (map: Record<string, AddrCursor>) => { map: Record<string, AddrCursor>; result: T },
): Promise<T> {
  if (!databaseConfigured()) return update({}).result;
  return withTx(async (client) => {
    const current = await readAddressMap(chain, client, true);
    const { map, result } = update(current);
    if (map !== current) await writeAddressMap(chain, map, client);
    return result;
  });
}

export async function readDiscoverAddresses(chain: ChainId): Promise<Record<string, AddrCursor>> {
  if (!databaseConfigured()) return {};
  return withTx((client) => readAddressMap(chain, client, false));
}

async function readRun(chain: ChainId, pipeline: IndexPipeline, client?: SqlClient): Promise<IndexRun | null> {
  const result = await query<RunRow>(
    `SELECT body FROM pipeline_runs WHERE chain = $1 AND pipeline = $2`,
    [resolveChain(chain), pipeline],
    client,
  );
  const body = result.rows[0]?.body;
  if (!body) return null;
  return { ...body, chain: resolveChain(body.chain ?? chain) };
}

async function writeRun(run: IndexRun, pipeline: IndexPipeline, client?: SqlClient): Promise<void> {
  await query(
    `INSERT INTO pipeline_runs (chain, pipeline, body) VALUES ($1,$2,$3::jsonb)
     ON CONFLICT (chain, pipeline) DO UPDATE SET body = EXCLUDED.body`,
    [resolveChain(run.chain), pipeline, JSON.stringify(jsonClone(run))],
    client,
  );
}

export async function fetchRun(chain?: ChainId): Promise<IndexRun | null> {
  if (!databaseConfigured()) return null;
  return readRun(resolveChain(chain), "legacy");
}

export async function fetchChainRun(chain?: ChainId): Promise<IndexRun | null> {
  if (!databaseConfigured()) return null;
  return readRun(resolveChain(chain), "chain");
}

export async function fetchMarketRun(chain?: ChainId): Promise<IndexRun | null> {
  if (!databaseConfigured()) return null;
  return readRun(resolveChain(chain), "market");
}

export async function persistRun(run: IndexRun, pipeline: IndexPipeline = "legacy"): Promise<void> {
  if (!databaseConfigured()) return;
  let next = { ...run, chain: resolveChain(run.chain) };
  if (pipeline === "chain" && next.blockHeight == null) {
    const existing = await fetchChainRun(next.chain);
    if (existing?.blockHeight != null) {
      next = {
        ...next,
        blockHeight: existing.blockHeight,
        ...(existing.blockSlot != null ? { blockSlot: existing.blockSlot } : {}),
        ...(existing.blockHash ? { blockHash: existing.blockHash } : {}),
      };
    }
  }
  await writeRun(next, pipeline);
}

export async function bumpRun(
  runId: string,
  counts: Partial<Pick<IndexRun, "scanned" | "listings" | "offers" | "sales" | "assets" | "metaFetched" | "historicTxs">>,
  phase?: IndexRunPhase,
  chain?: ChainId,
  pipeline: IndexPipeline = "legacy",
): Promise<void> {
  if (!databaseConfigured()) return;
  const desk = resolveChain(chain);
  await withTx(async (client) => {
    const existing = await readRun(desk, pipeline, client);
    const next: IndexRun = existing ?? {
      runId,
      chain: desk,
      phase: phase ?? "catalog",
      catalogPending: 0,
      listingPending: 0,
      salesPending: 0,
      scanned: 0,
      listings: 0,
      offers: 0,
      sales: 0,
      assets: 0,
      startedAt: Date.now(),
      updatedAt: Date.now(),
    };
    next.runId = runId;
    next.chain = desk;
    next.updatedAt = Date.now();
    if (phase) next.phase = phase;
    for (const [key, value] of Object.entries(counts)) {
      if (typeof value === "number" && value !== 0) {
        const field = key as keyof typeof counts;
        const current = next[field];
        next[field] = (typeof current === "number" ? current : 0) + value;
      }
    }
    await writeRun(next, pipeline, client);
  });
}

async function adjustPending(
  runId: string,
  field: "scanPending" | "historicPending" | "catalogPending" | "listingPending" | "salesPending",
  chain?: ChainId,
): Promise<number> {
  if (!databaseConfigured()) return -1;
  const desk = resolveChain(chain);
  return withTx(async (client) => {
    const data = await readRun(desk, "legacy", client);
    if (!data || data.runId !== runId) return -1;
    const next = (data[field] ?? 1) - 1;
    data[field] = next;
    data.updatedAt = Date.now();
    data.chain = desk;
    await writeRun(data, "legacy", client);
    return next;
  });
}

export async function finishScanAddress(runId: string, chain?: ChainId): Promise<number> {
  return adjustPending(runId, "listingPending", chain);
}

export async function finishCatalogItem(runId: string, chain?: ChainId): Promise<number> {
  return adjustPending(runId, "catalogPending", chain);
}

export async function finishSalesAddress(runId: string, chain?: ChainId): Promise<number> {
  return adjustPending(runId, "salesPending", chain);
}

export async function finishHistoricAddress(runId: string, chain?: ChainId): Promise<number> {
  return adjustPending(runId, "salesPending", chain);
}

export async function persistIndexCursor(cursor: IndexCursor, chain?: ChainId): Promise<void> {
  if (!databaseConfigured()) return;
  const desk = resolveChain(chain);
  await query(
    `INSERT INTO index_cursors (chain, body) VALUES ($1,$2::jsonb)
     ON CONFLICT (chain) DO UPDATE SET body = EXCLUDED.body`,
    [desk, JSON.stringify(jsonClone(cursor))],
  );
}

export async function fetchIndexCursor(chain?: ChainId): Promise<IndexCursor | null> {
  if (!databaseConfigured()) return null;
  const result = await query<{ body: IndexCursor }>(`SELECT body FROM index_cursors WHERE chain = $1`, [
    resolveChain(chain),
  ]);
  const stored = result.rows[0]?.body;
  if (!stored) return null;
  return {
    addressTx: stored.addressTx ?? {},
    salesSlot: stored.salesSlot,
    activityByAddress: stored.activityByAddress,
  };
}

async function fetchChainHome(chain: ChainId): Promise<HomeStats | null> {
  const result = await query<{ body: HomeRollup }>(`SELECT body FROM home_rollups WHERE scope = $1`, [chain]);
  const stored = result.rows[0]?.body;
  return stored ? stripHomeArrays(stored) : null;
}

export async function persistHome(home: HomeStats, chain?: ChainId): Promise<void> {
  if (!databaseConfigured()) return;
  const desk = resolveChain(chain);
  await query(
    `INSERT INTO home_rollups (scope, body) VALUES ($1,$2::jsonb)
     ON CONFLICT (scope) DO UPDATE SET body = EXCLUDED.body`,
    [desk, JSON.stringify(jsonClone(home))],
  );
  const parts = await Promise.all(LIVE_CHAINS.map((id) => fetchChainHome(id)));
  const merged = mergeHomeRollups(parts.filter((part): part is HomeStats => Boolean(part)));
  await query(
    `INSERT INTO home_rollups (scope, body) VALUES ('all',$1::jsonb)
     ON CONFLICT (scope) DO UPDATE SET body = EXCLUDED.body`,
    [JSON.stringify(jsonClone(merged))],
  );
}

export async function fetchHome(): Promise<HomeStats | null> {
  if (!databaseConfigured()) return null;
  const parts = await Promise.all(LIVE_CHAINS.map((chain) => fetchChainHome(chain)));
  const present = parts.filter((part): part is HomeStats => Boolean(part));
  if (present.length) return mergeHomeRollups(present);
  const result = await query<{ body: HomeRollup }>(`SELECT body FROM home_rollups WHERE scope = 'all'`);
  const stored = result.rows[0]?.body;
  return stored ? stripHomeArrays(stored) : null;
}

export async function fetchMintDiscoverState(chain: ChainId): Promise<MintDiscoverState> {
  if (!databaseConfigured()) return { phase: "native", nativeOffset: 0, plutusOffset: 0 };
  const result = await query<{ body: Record<string, unknown> }>(`SELECT body FROM mint_discover WHERE chain = $1`, [
    resolveChain(chain),
  ]);
  return mintDiscoverStateFromDoc(result.rows[0]?.body);
}

export async function persistMintDiscoverState(
  chain: ChainId,
  proposed: MintDiscoverState,
): Promise<{ applied: boolean; state: MintDiscoverState }> {
  if (!databaseConfigured()) return { applied: true, state: proposed };
  const desk = resolveChain(chain);
  return withTx(async (client) => {
    const current = await client.query<{ body: Record<string, unknown> }>(
      `SELECT body FROM mint_discover WHERE chain = $1 FOR UPDATE`,
      [desk],
    );
    const stored = mintDiscoverStateFromDoc(current.rows[0]?.body);
    const next = applyMintDiscoverProposal(stored, proposed);
    if (!next) return { applied: false, state: stored };
    const body = {
      phase: next.phase,
      nativeOffset: next.nativeOffset,
      plutusOffset: next.plutusOffset,
      nativeHighWater: next.nativeHighWater ?? 0,
      plutusHighWater: next.plutusHighWater ?? 0,
      updatedAt: Date.now(),
    };
    await query(
      `INSERT INTO mint_discover (chain, body) VALUES ($1,$2::jsonb)
       ON CONFLICT (chain) DO UPDATE SET body = EXCLUDED.body`,
      [desk, JSON.stringify(body)],
      client,
    );
    return { applied: true, state: next };
  });
}

export async function fetchBlockCursor(chain: ChainId): Promise<ReturnType<typeof blockPointFromFields>> {
  if (!databaseConfigured()) return null;
  const result = await query<{ height: number; slot: string | number; block_hash: string }>(
    `SELECT height, slot, block_hash FROM block_cursors WHERE chain = $1`,
    [resolveChain(chain)],
  );
  const row = result.rows[0];
  if (!row) return null;
  return blockPointFromFields(row.height, asNumber(row.slot), row.block_hash);
}

export async function resolveBlockCursor(chain: ChainId) {
  const cursor = await fetchBlockCursor(chain);
  const run = await fetchChainRun(chain);
  const mirror = blockPointFromFields(run?.blockHeight, run?.blockSlot, run?.blockHash);
  const point = resumeBlockPoint(cursor, mirror);
  if (point === "unreadable") throw new Error("block cursor unreadable");
  return point;
}

export async function commitBlockCursor(chain: ChainId, proposed: { height: number; slot: number; blockHash: string }) {
  if (!databaseConfigured()) return { applied: false, point: proposed };
  const desk = resolveChain(chain);
  return withTx(async (client) => {
    const cursorResult = await client.query<{ height: number; slot: string | number; block_hash: string }>(
      `SELECT height, slot, block_hash FROM block_cursors WHERE chain = $1 FOR UPDATE`,
      [desk],
    );
    const run = await readRun(desk, "chain", client);
    const cursorRow = cursorResult.rows[0];
    const cursor = cursorRow
      ? blockPointFromFields(cursorRow.height, asNumber(cursorRow.slot), cursorRow.block_hash)
      : null;
    const mirror = blockPointFromFields(run?.blockHeight, run?.blockSlot, run?.blockHash);
    const stored = resumeBlockPoint(cursor, mirror);
    if (stored === "unreadable") return { applied: false, point: BLOCK_CURSOR_ORIGIN };
    const next = applyBlockPoint(stored, proposed);
    if (!next) return { applied: false, point: stored };
    await query(
      `INSERT INTO block_cursors (chain, height, slot, block_hash, updated_at)
       VALUES ($1,$2,$3,$4,$5)
       ON CONFLICT (chain) DO UPDATE SET
         height = EXCLUDED.height, slot = EXCLUDED.slot, block_hash = EXCLUDED.block_hash, updated_at = EXCLUDED.updated_at`,
      [desk, next.height, next.slot, next.blockHash, Date.now()],
      client,
    );
    if (run) {
      await writeRun(
        { ...run, blockHeight: next.height, blockSlot: next.slot, blockHash: next.blockHash },
        "chain",
        client,
      );
    }
    return { applied: true, point: next };
  });
}

export async function claimDiscoverWork(chain: ChainId, addresses: string[], limit: number, now = Date.now()) {
  return withDiscover(chain, (map) => {
    const claimed = claimDiscover(addresses, map, now, limit);
    return { map: claimed.map, result: claimed.claimed };
  });
}

export async function beginDiscoverCursor(chain: ChainId, address: string, cursor: number, now = Date.now()) {
  return withDiscover<
    { status: "owned" | "stale" | "wait" } | { status: "heal"; cursor: number }
  >(chain, (map) => {
    const row = map[address];
    if (row?.cursor === cursor) {
      if (!shouldRenewLease(row.leaseUntil, now)) return { map, result: { status: "owned" as const } };
      return {
        map: { ...map, [address]: { ...row, leaseUntil: now + LEASE_MS } },
        result: { status: "owned" as const },
      };
    }
    if (row && row.cursor < cursor && !row.caughtUp) return { map, result: { status: "wait" as const } };
    if (row && !row.caughtUp && row.leaseUntil <= now && row.cursor > cursor) {
      return {
        map: { ...map, [address]: { ...row, leaseUntil: now + LEASE_MS } },
        result: { status: "heal" as const, cursor: row.cursor },
      };
    }
    return { map, result: { status: "stale" as const } };
  });
}

export async function advanceDiscoverCursor(
  chain: ChainId,
  addresses: string[],
  address: string,
  nextCursor: number,
  caughtUp: boolean,
  now = Date.now(),
) {
  return withDiscover(chain, (map) => {
    const applied = advanceDiscover(addresses, map, address, nextCursor, caughtUp, now);
    return { map: applied.map, result: { nextDiscover: applied.nextDiscover } };
  });
}

export async function fetchMarketWindow(chain: ChainId, address: string): Promise<MarketWindowState | null> {
  const map = await readDiscoverAddresses(chain);
  const raw = map[address]?.marketWindow;
  if (!raw || typeof raw.pending !== "number" || typeof raw.createdAfter !== "number" || typeof raw.createdBefore !== "number") {
    return null;
  }
  return raw;
}

export async function beginMarketWindow(chain: ChainId, address: string, window: MarketWindowState, now = Date.now()) {
  await withDiscover(chain, (map) => {
    const row = map[address] ?? emptyAddr();
    return { map: { ...map, [address]: { ...row, marketWindow: window, marketUpdatedAt: now } }, result: undefined };
  });
}

export async function finishMarketWindowUnit(chain: ChainId, address: string, now = Date.now()) {
  return withDiscover<{ remaining: number; window: MarketWindowState | null }>(chain, (map) => {
    const row = map[address];
    const raw = row?.marketWindow;
    if (!row || !raw || raw.pending <= 0) return { map, result: { remaining: 0, window: null } };
    const nextPending = raw.pending - 1;
    const window = { ...raw, pending: nextPending };
    if (nextPending <= 0) {
      const { marketWindow: _drop, ...rest } = row;
      return {
        map: { ...map, [address]: { ...rest, marketUpdatedAt: now } },
        result: { remaining: 0, window: { ...window, pending: 0 } },
      };
    }
    return {
      map: { ...map, [address]: { ...row, marketWindow: window, marketUpdatedAt: now } },
      result: { remaining: nextPending, window },
    };
  });
}

export async function clearMarketWindow(chain: ChainId, address: string): Promise<void> {
  await withDiscover(chain, (map) => {
    const row = map[address];
    if (!row?.marketWindow) return { map, result: undefined };
    const { marketWindow: _drop, ...rest } = row;
    return { map: { ...map, [address]: rest }, result: undefined };
  });
}

export async function touchMarketLease(chain: ChainId, address: string, now = Date.now()): Promise<void> {
  await withDiscover(chain, (map) => {
    const row = map[address];
    if (!row) return { map, result: undefined };
    return { map: { ...map, [address]: { ...row, marketLeaseUntil: now + LEASE_MS } }, result: undefined };
  });
}

export async function advanceMarketCursor(
  chain: ChainId,
  address: string,
  kind: MarketKind,
  nextCursor: number,
  caughtUp: boolean,
  now = Date.now(),
) {
  const addresses = chain === "cardano" ? marketWatchAddresses() : [];
  return withDiscover(chain, (map) => {
    const applied = advanceMarket(map, addresses, address, kind, nextCursor, caughtUp, now);
    return { map: applied.map, result: applied.next };
  });
}

export async function isMarketIndexerInProcess(chain: ChainId, addresses: string[], now = Date.now()) {
  const map = await readDiscoverAddresses(chain);
  return marketIndexerInProcess(addresses, map, now);
}

export async function isMarketIndexerAtCapacity(chain: ChainId, addresses: string[], now = Date.now()) {
  const map = await readDiscoverAddresses(chain);
  return marketIndexerAtCapacity(addresses, map, now);
}

export async function prepareMarketWork(chain: ChainId, addresses: string[], _now = Date.now()): Promise<void> {
  await withDiscover(chain, (map) => {
    let next = ensureMarketAddresses(addresses, map);
    next = restartMarketIfIdle(addresses, next);
    return { map: next, result: undefined };
  });
}

export async function detectMarketStalls(chain: ChainId, addresses: string[], now = Date.now()): Promise<MarketStallReport> {
  const report = await withDiscover(chain, (map) => {
    const released = releaseMarketStallsFromState(addresses, map, now);
    return { map: released.map, result: released.report };
  });
  if (report.released > 0) {
    console.warn(
      `[indexer] chain=${chain} releasedMarketStalls=${report.released} addresses=${report.addresses.join(",")}`,
    );
  }
  return report;
}

export async function claimMarketWork(chain: ChainId, addresses: string[], now = Date.now()) {
  return withDiscover(chain, (map) => {
    const claimed = claimMarketsParallel(addresses, map, now, MARKET_PARALLEL);
    return { map: claimed.map, result: claimed.claimed };
  });
}

export async function beginMarketCursor(chain: ChainId, address: string, kind: MarketKind, cursor: number, now = Date.now()) {
  return withDiscover<
    | { status: "owned" | "stale" | "wait" }
    | { status: "heal"; kind: MarketKind; cursor: number }
  >(chain, (map) => {
    const row = map[address];
    if (!row || row.market === "wait" || row.market === "done") return { map, result: { status: "stale" as const } };
    if (row.market === kind && row.marketCursor === cursor) {
      if (!shouldRenewLease(row.marketLeaseUntil, now)) return { map, result: { status: "owned" as const } };
      return {
        map: { ...map, [address]: { ...row, marketLeaseUntil: now + LEASE_MS } },
        result: { status: "owned" as const },
      };
    }
    if (row.market === kind && row.marketCursor < cursor) return { map, result: { status: "wait" as const } };
    if (row.marketLeaseUntil <= now) {
      return {
        map: { ...map, [address]: { ...row, marketLeaseUntil: now + LEASE_MS } },
        result: { status: "heal" as const, kind: row.market, cursor: row.marketCursor },
      };
    }
    return { map, result: { status: "stale" as const } };
  });
}

export async function policyShardsReady(chain: ChainId, now = Date.now()): Promise<PolicyShard[]> {
  const shards = await loadShards(chain);
  return POLICY_SHARDS.filter((shard) => shards[shard]!.leaseUntil <= now && shards[shard]!.idleUntil <= now);
}

export async function countLeasedPolicyShards(chain: ChainId, now = Date.now()): Promise<number> {
  const shards = await loadShards(chain);
  return shards.filter((row) => row.leaseUntil > now).length;
}

export async function canEnqueueDiscover(chain: ChainId, now = Date.now()): Promise<boolean> {
  return canEnqueueDiscoverFromState(await loadShards(chain), now);
}

export async function releaseStalledPolicyShard(chain: ChainId, shard: PolicyShard, now = Date.now()): Promise<boolean> {
  const state = (await loadShards(chain))[shard]!;
  if (!state.currentPolicy || state.leaseUntil <= now) return false;
  const held = await fetchCollection(state.currentPolicy, chain);
  if (!held) return false;
  if (held.syncStatus !== "queued" && held.syncStatus !== "processing") return false;
  const updatedAt = await fetchCollectionUpdatedAt(state.currentPolicy, chain);
  if (!updatedAt || now - updatedAt < POLICY_STALL_MS) return false;
  await releasePolicyShardLease(chain, shard);
  await clearStuckCollectionSync(state.currentPolicy, chain);
  return true;
}

export async function detectPolicyStalls(chain: ChainId, now = Date.now()): Promise<PolicyStallReport> {
  const shards = await loadShards(chain);
  let released = 0;
  let orphaned = 0;
  for (const shard of POLICY_SHARDS) {
    if (await releaseStalledPolicyShard(chain, shard, now)) released += 1;
    if (isOrphanedPolicyShard(shards[shard]!, now)) orphaned += 1;
  }
  if (orphaned > 0) {
    console.warn(
      `[indexer] chain=${chain} orphanedPolicyShards=${orphaned} (currentPolicy set, lease expired; refresh-policies will resume)`,
    );
  }
  return { released, orphaned };
}

export async function claimPolicySync(
  chain: ChainId,
  shard: PolicyShard,
  policyId: string,
  now = Date.now(),
  force = false,
): Promise<boolean> {
  return withShards(chain, (shards) => {
    const row = shards[shard]!;
    if (!force && row.leaseUntil > now && row.currentPolicy && row.currentPolicy !== policyId) {
      return { shards, result: false };
    }
    const next = shards.slice();
    next[shard] = { ...row, currentPolicy: policyId, leaseUntil: now + LEASE_MS };
    return { shards: next, result: true };
  });
}

export async function touchPolicyLease(chain: ChainId, shard: PolicyShard, policyId: string, now = Date.now()) {
  await claimPolicySync(chain, shard, policyId, now);
}

export async function finishPolicyShard(chain: ChainId, shard: PolicyShard, policyId: string): Promise<void> {
  await withShards(chain, (shards) => {
    const next = shards.slice();
    next[shard] = { ...next[shard]!, after: policyId, currentPolicy: undefined, leaseUntil: 0 };
    return { shards: next, result: undefined };
  });
}

export async function releasePolicyShardLease(chain: ChainId, shard: PolicyShard): Promise<void> {
  await withShards(chain, (shards) => {
    const next = shards.slice();
    next[shard] = { ...next[shard]!, currentPolicy: undefined, leaseUntil: 0 };
    return { shards: next, result: undefined };
  });
}

export async function idlePolicyShard(chain: ChainId, shard: PolicyShard, now = Date.now()): Promise<void> {
  const leasedCount = await countLeasedPolicyShards(chain, now);
  const idleMs = shardIdleMs(leasedCount);
  await withShards(chain, (shards) => {
    const next = shards.slice();
    next[shard] = {
      ...next[shard]!,
      after: shardScanStart(shard),
      currentPolicy: undefined,
      leaseUntil: 0,
      idleUntil: now + idleMs,
    };
    return { shards: next, result: undefined };
  });
}

export async function readPolicyShard(chain: ChainId, shard: PolicyShard): Promise<PolicyShardState> {
  const shards = await loadShards(chain);
  return shards[shard]!;
}

export async function wakePolicyShard(chain: ChainId, policyId: string, now = Date.now()): Promise<PolicyShard | null> {
  const shard = policyShard(policyId);
  return withShards(chain, (shards) => {
    const row = shards[shard]!;
    if (row.leaseUntil > now || row.idleUntil <= now) return { shards, result: null };
    const next = shards.slice();
    next[shard] = { ...row, idleUntil: 0 };
    return { shards: next, result: shard };
  });
}

export async function isChainIndexerInProcess(chain: ChainId, now = Date.now()): Promise<boolean> {
  const shards = await loadShards(resolveChain(chain));
  return shards.some((row) => row.leaseUntil > now);
}

export async function isChainIndexerBlocked(chain: ChainId, now = Date.now()): Promise<boolean> {
  const shards = await loadShards(resolveChain(chain));
  const map = await readDiscoverAddresses(chain);
  return isChainIndexerBlockedFromState(shards, Object.values(map), now);
}

export async function releaseIndexerLocks(chain: ChainId, now = Date.now()) {
  if (!databaseConfigured()) return { addresses: 0, shards: 0 };
  let addresses = 0;
  await withDiscover(chain, (map) => {
    const next: Record<string, AddrCursor> = {};
    for (const [address, row] of Object.entries(map)) {
      next[address] = { ...row, leaseUntil: 0, marketLeaseUntil: 0 };
      addresses += 1;
    }
    return { map: next, result: undefined };
  });
  let shards = 0;
  await withShards(chain, (stored) => {
    const next = stored.map((row) => {
      shards += 1;
      return { ...row, leaseUntil: 0, idleUntil: 0, currentPolicy: undefined };
    });
    return { shards: next, result: undefined };
  });
  const chainRun = await fetchChainRun(chain);
  if (chainRun) await persistRun({ ...chainRun, updatedAt: now }, "chain");
  const marketRun = await fetchMarketRun(chain);
  if (marketRun) await persistRun({ ...marketRun, updatedAt: now }, "market");
  return {
    addresses,
    shards,
    runId: chainRun?.runId ?? marketRun?.runId,
    chainRunId: chainRun?.runId,
    marketRunId: marketRun?.runId,
  };
}

export async function resetMarketIndexerState(chain: ChainId, watchAddresses: string[], now = Date.now()) {
  const desk = resolveChain(chain);
  const before = await readDiscoverAddresses(desk);
  const wasInProcess = marketIndexerInProcess(watchAddresses, before, now);
  const watch = new Set(watchAddresses);
  let addressesReset = 0;
  await withDiscover(desk, (map) => {
    const next: Record<string, AddrCursor> = { ...map };
    for (const address of new Set([...Object.keys(map), ...watchAddresses])) {
      const row = next[address] ?? emptyAddr();
      const resetWatch = watch.has(address);
      const { marketWindow: _drop, ...rowWithoutWindow } = row;
      next[address] = {
        ...rowWithoutWindow,
        leaseUntil: 0,
        marketLeaseUntil: 0,
        ...(resetWatch
          ? { market: "wait" as const, marketCursor: 1 }
          : row.market !== "wait" && row.market !== "done"
            ? { market: "wait" as const, marketCursor: 1 }
            : {}),
      };
      addressesReset += 1;
    }
    return { map: next, result: undefined };
  });
  const marketRun = await fetchMarketRun(desk);
  if (marketRun) {
    await persistRun(
      {
        ...marketRun,
        phase: "listings",
        catalogPending: 0,
        listingPending: 0,
        salesPending: 0,
        scanPending: 0,
        historicPending: 0,
        updatedAt: now,
      },
      "market",
    );
  }
  const cursor = (await fetchIndexCursor(desk)) ?? emptyIndexCursor();
  await persistIndexCursor(
    {
      ...cursor,
      salesSlot: 1,
      activityByAddress: Object.fromEntries(watchAddresses.map((address) => [address, 1])),
    },
    desk,
  );
  return {
    chain: desk,
    wasInProcess,
    marketRunId: marketRun?.runId,
    addressesReset,
    watchAddresses: watchAddresses.length,
    cursorReset: true,
  };
}

export async function resetChainIndexerState(chain: ChainId, now = Date.now()) {
  const desk = resolveChain(chain);
  const wasBlocked = await isChainIndexerBlocked(desk, now);
  const mintDiscoverState = await fetchMintDiscoverState(desk);
  let discoverLeasesCleared = 0;
  await withDiscover(desk, (map) => {
    const next: Record<string, AddrCursor> = { ...map };
    for (const [address, row] of Object.entries(map)) {
      if (row.leaseUntil > 0) discoverLeasesCleared += 1;
      next[address] = { ...row, leaseUntil: 0 };
    }
    return { map: next, result: undefined };
  });
  let shardsReset = 0;
  await withShards(desk, (stored) => {
    const next = stored.map((row) => {
      shardsReset += 1;
      return { ...row, leaseUntil: 0, idleUntil: 0, currentPolicy: undefined };
    });
    return { shards: next, result: undefined };
  });
  const chainRun = await fetchChainRun(desk);
  if (chainRun) {
    await persistRun(
      {
        ...chainRun,
        phase: "catalog",
        catalogPending: 0,
        listingPending: 0,
        salesPending: 0,
        scanPending: 0,
        historicPending: 0,
        updatedAt: now,
      },
      "chain",
    );
  }
  return { chain: desk, wasBlocked, chainRunId: chainRun?.runId, shardsReset, discoverLeasesCleared, mintDiscoverState };
}
