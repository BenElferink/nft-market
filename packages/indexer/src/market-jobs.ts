import { isOfferScriptAddress } from "@aggro/adapters";
import { readAppNetwork } from "@aggro/tx";
import type { ChainId, Listing, MarketEvent, Offer, Sale } from "@aggro/types";
import {
  classifySpend,
  listingFromUtxo,
  saleFromListing,
  scanHistoricPage,
  applyCachedMetadata,
  type BlockfrostConfig,
} from "./blockfrost.ts";
import { applyAssetCache } from "./catalog-sync.ts";
import {
  catalogCaughtUp,
  decodeListingMatch,
  kupoMatchFromSyncRef,
  syncAssetMatchRef,
  txUtxosFromMatches,
  type SyncAssetMatchRef,
} from "./catalog-sync.ts";
import { kupoConfig, marketWatchAddresses } from "./config.ts";
import {
  advanceMarketCursor,
  beginMarketCursor,
  beginMarketWindow,
  bumpRun,
  emptyIndexCursor,
  ensureCollections,
  fetchCollection,
  fetchFloorListing,
  fetchIndexCursor,
  fetchListingDocs,
  fetchListingsWithOtherRunId,
  fetchMarketRun,
  fetchMarketWindow,
  fetchOffersByPolicy,
  fetchOffersWithOtherRunId,
  fetchSalesByPolicy,
  countBlockingMarketWindowFailures,
  finishCollectionSync,
  finishMarketWindowUnit,
  persistCollectionDerived,
  recordSyncFailure,
  refreshCollectionFloors,
  persistIndexCursor,
  persistMarketEvents,
  persistSales,
  resolveSyncFailure,
  salesNotStored,
  touchMarketLease,
  type IndexRun,
  type ListingDoc,
} from "./firebase.ts";
import {
  activityTxEntityKey,
  classifySyncError,
  listingEntityKey,
  saleEntityKey,
} from "./sync-errors.ts";
import {
  fetchMatches,
  isRetryableKupoError,
  fetchSpentWindow,
  kupoSpentSupported,
  kupoTipSlot,
  matchesToUtxos,
  resolveMatchDatum,
  unitFromKupoAssetKey,
  type KupoConfig,
  type KupoMatch,
} from "./kupo.ts";
import {
  eventsFromOpen,
  eventsFromSpend,
  slotToIso,
  type SpendObservation,
  type TxOutput,
} from "./market-activity.ts";
import { emitIndexerTiming } from "./indexer-timing.ts";
import { deleteStaleListingsIfAbsent } from "./market-listings.ts";
import { deleteStaleOffersIfAbsent } from "./market-offers.ts";
import {
  MARKET_SLOT_WINDOW_MAX,
  narrowSlotWindow,
  nextMarketSlotSpan,
  FANOUT_CONCURRENCY,
  listingWindowBatchCount,
  MARKET_QUEUE_GENERATION,
  MARKET_SLOT_WINDOW,
  SCAN_LISTING_BATCH_SIZE,
  SCAN_LISTING_CONCURRENCY,
  type MarketKind,
  type MarketWindowState,
} from "./schedule.ts";

function shortMarketAddress(address: string): string {
  return `${address.slice(0, 12)}…`;
}

function emitMarketListingsWindowTiming(
  address: string,
  cursorFrom: number,
  cursorTo: number,
  matchCount: number,
  durationMs: number,
  extra?: Record<string, unknown>,
): void {
  emitIndexerTiming("market", "market-listings-window", durationMs, {
    address: shortMarketAddress(address),
    cursorFrom,
    cursorTo,
    matchCount,
    batches: listingWindowBatchCount(matchCount),
    ...extra,
  });
}

export type Enqueue = (
  job: Record<string, unknown> & { type: string },
  opts?: { idempotencyKey?: string; delaySeconds?: number },
) => Promise<void>;

export type MarketJobResult = {
  type:
    | "scan-listings"
    | "scan-listing"
    | "scan-sales"
    | "scan-sale"
    | "scan-activity"
    | "scan-activity-tx"
    | "sync-market-policy";
  runId?: string;
  scanned?: number;
  listings?: number;
  offers?: number;
  sales?: number;
  queued?: number;
  kupoFetchMs?: number;
  matchCount?: number;
  fanOutMs?: number;
  fanOutQueued?: number;
  datumMs?: number;
  persistMs?: number;
  skip?: boolean;
  remaining?: number;
  advanceMs?: number;
  caughtUp?: boolean;
};

export type MarketScanCtx = {
  chain: ChainId;
  runId: string;
  address: string;
  cronFlow?: boolean;
  policyId?: string;
  addressIndex?: number;
};

function withCronFlow<T extends Record<string, unknown> & { type: string }>(job: T, cronFlow?: boolean): T {
  if (!cronFlow) return job;
  return { ...job, cronFlow: true };
}

function generationRunId(run: IndexRun | null, generation: string): string | undefined {
  const value = run?.queueGeneration;
  const prefix = `${generation}:`;
  if (!value?.startsWith(prefix)) return undefined;
  const runId = value.slice(prefix.length);
  return runId || undefined;
}

function sameMarketRun(run: IndexRun | null, runId: string): run is IndexRun {
  return generationRunId(run, MARKET_QUEUE_GENERATION) === runId;
}

/** Cron pipeline or per-policy resync replay — both may write collection market data. */
function policyScopedMarketJob(job: { cronFlow?: boolean; policyId?: string }): boolean {
  return Boolean(job.cronFlow || job.policyId);
}

function bestBidLovelace(offers: Offer[]): string | undefined {
  let best: bigint | undefined;
  for (const offer of offers) {
    try {
      const amount = BigInt(offer.amountLovelace);
      if (best == null || amount > best) best = amount;
    } catch {
      // skip malformed rows
    }
  }
  return best?.toString();
}

function saleVolumeLovelace(sales: Sale[]): string {
  let total = 0n;
  for (const sale of sales) {
    try {
      total += BigInt(sale.priceLovelace);
    } catch {
      // skip malformed rows
    }
  }
  return total.toString();
}

async function finalizePolicyMarketSync(
  cfg: KupoConfig,
  chain: ChainId,
  policyId: string,
  runId: string,
  cronFlow?: boolean,
): Promise<void> {
  if (cronFlow) {
    const staleListings = (await fetchListingsWithOtherRunId(runId, 400, chain)).filter(
      (listing) => listing.collectionPolicyId === policyId,
    );
    if (staleListings.length) {
      await deleteStaleListingsIfAbsent(cfg, staleListings, chain);
    }
    const staleOffers = (await fetchOffersWithOtherRunId(runId, 400, chain)).filter(
      (offer) => offer.policyId === policyId,
    );
    if (staleOffers.length) {
      await deleteStaleOffersIfAbsent(cfg, staleOffers, chain);
    }
  }
  const [floor, offers, sales] = await Promise.all([
    fetchFloorListing(policyId, chain),
    fetchOffersByPolicy(policyId, 1_000, chain),
    fetchSalesByPolicy(policyId, 10_000, chain),
  ]);
  await persistCollectionDerived(
    policyId,
    {
      floorLovelace: floor?.priceLovelace,
      bestBidLovelace: bestBidLovelace(offers),
      volumeLovelace: saleVolumeLovelace(sales),
    },
    chain,
  );
  await finishCollectionSync(policyId, chain);
}

function policyMarketEvent(event: MarketEvent, policyId: string): boolean {
  if (event.policyId?.toLowerCase() === policyId) return true;
  const unit = event.unit?.toLowerCase();
  return Boolean(unit && unit.startsWith(policyId));
}

async function mapConcurrent<T>(
  items: T[],
  concurrency: number,
  fn: (item: T, index: number) => Promise<void>,
): Promise<void> {
  if (!items.length) return;
  let index = 0;
  const workers = Array.from({ length: Math.min(concurrency, items.length) }, async () => {
    for (;;) {
      const current = index;
      index += 1;
      if (current >= items.length) return;
      await fn(items[current]!, current);
    }
  });
  await Promise.all(workers);
}

async function enqueueScanListingBatch(
  ctx: MarketScanCtx,
  createdAfter: number,
  createdBefore: number,
  matches: KupoMatch[],
  batchIndex: number,
  enqueue: Enqueue,
): Promise<void> {
  const refs = matches.map(syncAssetMatchRef);
  await enqueue(
    withCronFlow(
      {
        type: "scan-listing",
        chain: ctx.chain,
        runId: ctx.runId,
        address: ctx.address,
        createdAfter,
        createdBefore,
        matches: refs,
        batchIndex,
        ...(ctx.policyId ? { policyId: ctx.policyId } : {}),
        ...(ctx.addressIndex != null ? { addressIndex: ctx.addressIndex } : {}),
      },
      ctx.cronFlow,
    ),
    {
      idempotencyKey: `list-batch:${ctx.chain}:${ctx.address}:${createdAfter}:${batchIndex}`,
    },
  );
}

async function fanOutListingBatches(
  ctx: MarketScanCtx,
  createdAfter: number,
  createdBefore: number,
  matches: KupoMatch[],
  enqueue: Enqueue,
): Promise<number> {
  const batches: KupoMatch[][] = [];
  for (let i = 0; i < matches.length; i += SCAN_LISTING_BATCH_SIZE) {
    batches.push(matches.slice(i, i + SCAN_LISTING_BATCH_SIZE));
  }
  await mapConcurrent(batches, FANOUT_CONCURRENCY, async (batch, batchIndex) => {
    await enqueueScanListingBatch(ctx, createdAfter, createdBefore, batch, batchIndex, enqueue);
  });
  return batches.length;
}

async function enqueueScanSale(
  ctx: MarketScanCtx,
  createdAfter: number,
  createdBefore: number,
  match: KupoMatch,
  enqueue: Enqueue,
): Promise<void> {
  await enqueue(
    withCronFlow(
      {
        type: "scan-sale",
        chain: ctx.chain,
        runId: ctx.runId,
        address: ctx.address,
        createdAfter,
        createdBefore,
        match: syncAssetMatchRef(match),
        ...(ctx.policyId ? { policyId: ctx.policyId } : {}),
        ...(ctx.addressIndex != null ? { addressIndex: ctx.addressIndex } : {}),
      },
      ctx.cronFlow,
    ),
    {
      idempotencyKey: `sale-utxo:${ctx.chain}:${ctx.address}:${match.transaction_id}:${match.output_index}:${createdAfter}`,
    },
  );
}

async function enqueueScanActivityTx(
  ctx: MarketScanCtx,
  createdAfter: number,
  createdBefore: number,
  spendTx: string,
  inputs: KupoMatch[],
  enqueue: Enqueue,
): Promise<void> {
  await enqueue(
    withCronFlow(
      {
        type: "scan-activity-tx",
        chain: ctx.chain,
        runId: ctx.runId,
        address: ctx.address,
        createdAfter,
        createdBefore,
        spendTx,
        inputs: inputs.map(syncAssetMatchRef),
        ...(ctx.policyId ? { policyId: ctx.policyId } : {}),
        ...(ctx.addressIndex != null ? { addressIndex: ctx.addressIndex } : {}),
      },
      ctx.cronFlow,
    ),
    { idempotencyKey: `act-tx:${ctx.chain}:${ctx.address}:${spendTx}:${createdAfter}` },
  );
}

async function fanOutListingsWindow(
  cfg: KupoConfig,
  ctx: MarketScanCtx,
  createdAfter: number,
  createdBefore: number,
  matches: KupoMatch[],
  enqueue: Enqueue,
): Promise<MarketJobResult> {
  if (matches.length === 0) {
    return advanceListingsWindow(cfg, ctx, createdAfter, createdBefore, enqueue, 0);
  }
  const batchCount = listingWindowBatchCount(matches.length);
  await beginMarketWindow(ctx.chain, ctx.address, {
    kind: "listings",
    createdAfter,
    createdBefore,
    pending: batchCount,
    startedAt: Date.now(),
    ...(ctx.policyId ? { policyId: ctx.policyId, addressIndex: ctx.addressIndex } : {}),
  });
  const fanOutStart = Date.now();
  const fanOutQueued = await fanOutListingBatches(ctx, createdAfter, createdBefore, matches, enqueue);
  return {
    type: "scan-listings",
    runId: ctx.runId,
    scanned: matches.length,
    matchCount: matches.length,
    listings: 0,
    offers: 0,
    queued: fanOutQueued,
    fanOutQueued,
    fanOutMs: Date.now() - fanOutStart,
  };
}

export async function advanceListingsWindow(
  cfg: KupoConfig,
  ctx: MarketScanCtx,
  createdAfter: number,
  createdBefore: number,
  enqueue: Enqueue,
  scanned: number,
  stats?: { listings: number; offers: number },
  kickMarketIfIdle?: (chain: ChainId, runId: string, enqueue: Enqueue, cronFlow?: boolean) => Promise<number>,
  windowStartedAt?: number,
): Promise<MarketJobResult> {
  const advanceStart = Date.now();
  const logListingsWindowTiming = () => {
    const durationMs = windowStartedAt ? Date.now() - windowStartedAt : Date.now() - advanceStart;
    emitMarketListingsWindowTiming(ctx.address, createdAfter, createdBefore, scanned, durationMs);
  };
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(createdBefore, tip);
  if (ctx.cronFlow) {
    await bumpRun(
      ctx.runId,
      {
        scanned,
        listings: stats?.listings ?? 0,
        offers: stats?.offers ?? 0,
      },
      undefined,
      ctx.chain,
      "market",
    );
  }
  if (ctx.policyId != null && ctx.addressIndex != null) {
    if (!caughtUp) {
      await enqueueMarketPolicyStep(
        ctx.chain,
        ctx.runId,
        ctx.policyId,
        { addressIndex: ctx.addressIndex, kind: "listings", cursor: createdBefore },
        enqueue,
        ctx.cronFlow,
      );
      logListingsWindowTiming();
      return {
        type: "scan-listings",
        runId: ctx.runId,
        scanned,
        queued: 1,
        advanceMs: Date.now() - advanceStart,
        caughtUp,
      };
    }
    await enqueueMarketPolicyStep(
      ctx.chain,
      ctx.runId,
      ctx.policyId,
      { addressIndex: ctx.addressIndex, kind: "sales", cursor: 1 },
      enqueue,
      ctx.cronFlow,
    );
    logListingsWindowTiming();
    return {
      type: "scan-listings",
      runId: ctx.runId,
      scanned,
      queued: 1,
      advanceMs: Date.now() - advanceStart,
      caughtUp,
    };
  }
  if (!caughtUp) {
    await enqueueMarketStep(
      ctx,
      {
        kind: "listings",
        cursor: createdBefore,
        slotSpan: nextMarketSlotSpan(createdBefore - createdAfter, scanned === 0),
      },
      enqueue,
    );
  }
  const next = await advanceMarketCursor(
    ctx.chain,
    ctx.address,
    "listings",
    caughtUp ? 1 : createdBefore,
    caughtUp,
  );
  let queued = 0;
  if (next && (caughtUp || next.address !== ctx.address)) {
    await enqueueMarketStep(ctx, next, enqueue);
    queued = 1;
  } else if (caughtUp && !next && kickMarketIfIdle) {
    queued = await kickMarketIfIdle(ctx.chain, ctx.runId, enqueue, ctx.cronFlow);
  }
  logListingsWindowTiming();
  return {
    type: "scan-listings",
    runId: ctx.runId,
    scanned,
    queued,
    advanceMs: Date.now() - advanceStart,
    caughtUp,
  };
}

async function fanOutSalesWindow(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  ctx: MarketScanCtx,
  from: number,
  to: number,
  spent: KupoMatch[],
  enqueue: Enqueue,
): Promise<MarketJobResult> {
  void bfCfg;
  if (spent.length === 0) {
    return advanceSalesWindow(cfg, bfCfg, ctx, from, to, enqueue, 0);
  }
  await beginMarketWindow(ctx.chain, ctx.address, {
    kind: "sales",
    createdAfter: from,
    createdBefore: to,
    pending: spent.length,
    ...(ctx.policyId ? { policyId: ctx.policyId, addressIndex: ctx.addressIndex } : {}),
  });
  for (const match of spent) {
    await enqueueScanSale(ctx, from, to, match, enqueue);
  }
  return { type: "scan-sales", runId: ctx.runId, scanned: spent.length, sales: 0, queued: spent.length };
}

export async function advanceSalesWindow(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  ctx: MarketScanCtx,
  from: number,
  to: number,
  enqueue: Enqueue,
  scanned: number,
  salesWritten = 0,
  kickMarketIfIdle?: (chain: ChainId, runId: string, enqueue: Enqueue, cronFlow?: boolean) => Promise<number>,
): Promise<MarketJobResult> {
  const spent = await fetchSpentWindow(cfg, ctx.address, from, to);
  await recordSpendActivity(cfg, bfCfg, spent, ctx.chain, ctx.policyId);
  const cursor = (await fetchIndexCursor(ctx.chain)) ?? emptyIndexCursor();
  let maxSlot = cursor.salesSlot ?? 0;
  for (const match of spent) {
    const slot = match.spent_at?.slot_no ?? 0;
    if (slot > maxSlot) maxSlot = slot;
  }
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(to, tip);
  if (caughtUp && ctx.cronFlow && !ctx.policyId) {
    const staleOffers = await fetchOffersWithOtherRunId(ctx.runId, 400, ctx.chain);
    if (staleOffers.length) await deleteStaleOffersIfAbsent(cfg, staleOffers, ctx.chain);
    const vanished = await fetchListingsWithOtherRunId(ctx.runId, 400, ctx.chain);
    if (vanished.length) {
      const policies = [...new Set(vanished.map((listing) => listing.collectionPolicyId))];
      await deleteStaleListingsIfAbsent(cfg, vanished, ctx.chain);
      await refreshCollectionFloors(policies, ctx.chain);
    }
  }
  if (maxSlot) {
    await persistIndexCursor({ ...cursor, salesSlot: Math.max(maxSlot, to) }, ctx.chain);
  }
  if (ctx.cronFlow) {
    await bumpRun(ctx.runId, { sales: salesWritten, scanned }, undefined, ctx.chain, "market");
  }
  if (ctx.policyId != null && ctx.addressIndex != null) {
    if (!caughtUp) {
      await enqueueMarketPolicyStep(
        ctx.chain,
        ctx.runId,
        ctx.policyId,
        { addressIndex: ctx.addressIndex, kind: "sales", cursor: to },
        enqueue,
        ctx.cronFlow,
      );
      return { type: "scan-sales", runId: ctx.runId, scanned, sales: salesWritten, queued: 1 };
    }
    await enqueueMarketPolicyStep(
      ctx.chain,
      ctx.runId,
      ctx.policyId,
      { addressIndex: ctx.addressIndex, kind: "activity", cursor: 1 },
      enqueue,
      ctx.cronFlow,
    );
    return { type: "scan-sales", runId: ctx.runId, scanned, sales: salesWritten, queued: 1 };
  }
  if (!caughtUp) {
    await enqueueMarketStep(
      ctx,
      {
        kind: "sales",
        cursor: to,
        slotSpan: nextMarketSlotSpan(to - from, scanned === 0),
      },
      enqueue,
    );
  }
  const next = await advanceMarketCursor(ctx.chain, ctx.address, "sales", caughtUp ? 1 : to, caughtUp);
  let queued = 0;
  if (next && (caughtUp || next.address !== ctx.address)) {
    await enqueueMarketStep(ctx, next, enqueue);
    queued = 1;
  } else if (caughtUp && !next && kickMarketIfIdle) {
    queued = await kickMarketIfIdle(ctx.chain, ctx.runId, enqueue, ctx.cronFlow);
  }
  return { type: "scan-sales", runId: ctx.runId, sales: salesWritten, scanned, queued };
}

async function fanOutActivityWindow(
  cfg: KupoConfig,
  ctx: MarketScanCtx,
  from: number,
  to: number,
  matches: KupoMatch[],
  enqueue: Enqueue,
): Promise<MarketJobResult> {
  const groups = new Map<string, KupoMatch[]>();
  for (const match of matches) {
    const txHash = match.spent_at?.transaction_id;
    if (!txHash) continue;
    const rows = groups.get(txHash) ?? [];
    rows.push(match);
    groups.set(txHash, rows);
  }
  const txs = [...groups.entries()];
  if (txs.length === 0) {
    return advanceActivityWindow(cfg, ctx, from, to, enqueue, 0);
  }
  await beginMarketWindow(ctx.chain, ctx.address, {
    kind: "activity",
    createdAfter: from,
    createdBefore: to,
    pending: txs.length,
    ...(ctx.policyId ? { policyId: ctx.policyId, addressIndex: ctx.addressIndex } : {}),
  });
  for (const [spendTx, inputs] of txs) {
    await enqueueScanActivityTx(ctx, from, to, spendTx, inputs, enqueue);
  }
  return { type: "scan-activity", runId: ctx.runId, scanned: matches.length, queued: txs.length };
}

export async function advanceActivityWindow(
  cfg: KupoConfig,
  ctx: MarketScanCtx,
  from: number,
  to: number,
  enqueue: Enqueue,
  scanned: number,
  kickMarketIfIdle?: (chain: ChainId, runId: string, enqueue: Enqueue, cronFlow?: boolean) => Promise<number>,
): Promise<MarketJobResult> {
  const latest = (await fetchIndexCursor(ctx.chain)) ?? emptyIndexCursor();
  await persistIndexCursor(
    {
      ...latest,
      activityByAddress: { ...latest.activityByAddress, [ctx.address]: to },
    },
    ctx.chain,
  );
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(to, tip);
  if (ctx.cronFlow) {
    await bumpRun(ctx.runId, { scanned }, undefined, ctx.chain, "market");
  }
  if (ctx.policyId != null && ctx.addressIndex != null) {
    if (!caughtUp) {
      await enqueueMarketPolicyStep(
        ctx.chain,
        ctx.runId,
        ctx.policyId,
        { addressIndex: ctx.addressIndex, kind: "activity", cursor: to },
        enqueue,
        ctx.cronFlow,
      );
      return { type: "scan-activity", runId: ctx.runId, scanned, queued: 1 };
    }
    const addresses = marketWatchAddresses();
    if (ctx.addressIndex + 1 >= addresses.length) {
      if (ctx.policyId) {
        await finalizePolicyMarketSync(cfg, ctx.chain, ctx.policyId, ctx.runId, ctx.cronFlow);
      }
      return { type: "scan-activity", runId: ctx.runId, scanned, queued: 0 };
    }
    await enqueueMarketPolicyStep(
      ctx.chain,
      ctx.runId,
      ctx.policyId,
      { addressIndex: ctx.addressIndex + 1, kind: "listings", cursor: 1 },
      enqueue,
      ctx.cronFlow,
    );
    return { type: "scan-activity", runId: ctx.runId, scanned, queued: 1 };
  }
  if (!caughtUp) {
    await enqueueMarketStep(ctx, { kind: "activity", cursor: to }, enqueue);
  }
  const next = await advanceMarketCursor(ctx.chain, ctx.address, "activity", caughtUp ? 1 : to, caughtUp);
  let queued = 0;
  if (next && (caughtUp || next.address !== ctx.address)) {
    await enqueueMarketStep(ctx, next, enqueue);
    queued = 1;
  } else if (caughtUp && !next && kickMarketIfIdle) {
    queued = await kickMarketIfIdle(ctx.chain, ctx.runId, enqueue, ctx.cronFlow);
  }
  return { type: "scan-activity", runId: ctx.runId, scanned, queued };
}

async function enqueueMarketStep(
  ctx: MarketScanCtx,
  step: { kind: MarketKind; cursor: number; slotSpan?: number },
  enqueue: Enqueue,
): Promise<void> {
  const span = step.slotSpan && step.slotSpan > 0 ? Math.min(step.slotSpan, MARKET_SLOT_WINDOW_MAX) : undefined;
  if (step.kind === "listings") {
    await enqueue(
      withCronFlow(
        {
          type: "scan-listings",
          chain: ctx.chain,
          runId: ctx.runId,
          address: ctx.address,
          createdAfter: step.cursor,
          ...(span ? { createdBefore: step.cursor + span } : {}),
        },
        ctx.cronFlow,
      ),
      { idempotencyKey: `list:${ctx.chain}:${ctx.address}:${step.cursor}:${span ?? MARKET_SLOT_WINDOW}` },
    );
    return;
  }
  if (step.kind === "sales") {
    await enqueue(
      withCronFlow(
        {
          type: "scan-sales",
          chain: ctx.chain,
          runId: ctx.runId,
          address: ctx.address,
          createdAfter: step.cursor,
          ...(span ? { createdBefore: step.cursor + span } : {}),
        },
        ctx.cronFlow,
      ),
      { idempotencyKey: `sale:${ctx.chain}:${ctx.address}:${step.cursor}:${span ?? MARKET_SLOT_WINDOW}` },
    );
    return;
  }
  await enqueue(
    withCronFlow(
      {
        type: "scan-activity",
        chain: ctx.chain,
        runId: ctx.runId,
        address: ctx.address,
        spentAfter: step.cursor,
      },
      ctx.cronFlow,
    ),
    { idempotencyKey: `act:${ctx.chain}:${ctx.address}:${step.cursor}` },
  );
}

async function enqueueMarketPolicyStep(
  chain: ChainId,
  runId: string,
  policyId: string,
  step: { addressIndex: number; kind: MarketKind; cursor: number },
  enqueue: Enqueue,
  cronFlow?: boolean,
): Promise<void> {
  await enqueue(
    withCronFlow(
      {
        type: "sync-market-policy",
        chain,
        runId,
        policyId,
        addressIndex: step.addressIndex,
        kind: step.kind,
        cursor: step.cursor,
      },
      cronFlow,
    ),
    { idempotencyKey: `mkt-pol:${chain}:${policyId}:${step.addressIndex}:${step.kind}:${step.cursor}` },
  );
}

async function decorateEvents(events: MarketEvent[], chain: ChainId): Promise<MarketEvent[]> {
  const { fetchAssetMetas } = await import("./firebase.ts");
  const units = [...new Set(events.flatMap((event) => (event.unit ? [event.unit] : [])))];
  const metas = await fetchAssetMetas(units, chain);
  return events.map((event) => {
    if (!event.unit) return { ...event, chain };
    const meta = metas.get(event.unit.toLowerCase());
    const name =
      meta?.name && (!event.name || event.name === event.unit.slice(-12)) ? meta.name : event.name;
    const image = event.image || meta?.image || undefined;
    return { ...event, chain, ...(name ? { name } : {}), ...(image ? { image } : {}) };
  });
}

async function persistDecoded(
  runId: string,
  chain: ChainId,
  listings: Listing[],
  offers: Offer[],
): Promise<void> {
  const {
    fetchAssetMetas,
    listingDocFrom,
    persistListings,
    persistOffers,
    refreshCollectionFloors: refreshFloors,
  } = await import("./firebase.ts");
  const { needsAssetMetadata: needsMeta } = await import("./metadata.ts");
  const metas = await fetchAssetMetas(listings.map((listing) => listing.asset.unit), chain);
  const previous = await fetchListingDocs(listings.map((listing) => listing.id));
  const docs: ListingDoc[] = listings.map((listing) => {
    const prev = previous.get(listing.id);
    const cached = metas.get(listing.asset.unit.toLowerCase());
    const merged = applyCachedMetadata({ ...listing, chain }, prev, cached);
    const withTime = {
      ...merged,
      chain,
      listedAt: prev?.listedAt ?? merged.listedAt,
    };
    const doc = listingDocFrom(withTime, runId, needsMeta(withTime) && !cached);
    if (!doc.listedAt && prev?.listedAtMs) return { ...doc, listedAtMs: prev.listedAtMs };
    return doc;
  });
  await persistListings(docs);
  await persistOffers(offers.map((offer) => ({ ...offer, chain })), runId);
  const stubs = [
    ...listings.map((listing) => ({ policyId: listing.collectionPolicyId, chain, listing })),
    ...offers.map((offer) => ({ policyId: offer.policyId, chain })),
  ];
  for (let i = 0; i < stubs.length; i += 80) {
    await ensureCollections(stubs.slice(i, i + 80));
  }
  const policies = [...new Set(listings.map((listing) => listing.collectionPolicyId))];
  await refreshFloors(policies, chain);
}

function txOutput(match: KupoMatch): TxOutput {
  let lovelace = 0n;
  try {
    lovelace = BigInt(String(match.value.coins ?? 0));
  } catch {
    lovelace = 0n;
  }
  return {
    address: match.address,
    lovelace,
    units: Object.keys(match.value.assets ?? {}).map((key) => unitFromKupoAssetKey(key)),
  };
}

async function spendObservation(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  txHash: string,
  inputs: KupoMatch[],
  cache: Map<string, string | null>,
  network: ReturnType<typeof readAppNetwork>,
): Promise<SpendObservation | null> {
  const spentAt = slotToIso(inputs[0]?.spent_at?.slot_no, network);
  if (!spentAt) return null;
  const page = await fetchMatches(cfg, txHash, {});
  const spentListings: SpendObservation["spentListings"] = [];
  const spentOffers: SpendObservation["spentOffers"] = [];
  for (const match of inputs) {
    const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
    const decoded = decodeListingMatch(match, match.address, datum);
    const postedAt = slotToIso(match.created_at?.slot_no, network);
    if (decoded.listing) spentListings.push({ ...decoded.listing, postedAt });
    if (decoded.offer?.policyId) spentOffers.push({ ...decoded.offer, postedAt });
  }
  const createdListings: Listing[] = [];
  const createdOffers: Offer[] = [];
  const outputs: TxOutput[] = [];
  for (const match of page.matches) {
    outputs.push(txOutput(match));
    const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
    const decoded = decodeListingMatch(match, match.address, datum);
    if (decoded.listing) createdListings.push(decoded.listing);
    if (decoded.offer?.policyId) createdOffers.push(decoded.offer);
  }
  return {
    txHash,
    spentAt,
    watch: new Set(marketWatchAddresses()),
    spentListings,
    spentOffers,
    createdListings,
    createdOffers,
    outputs,
  };
}

async function recordSpendActivity(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  matches: KupoMatch[],
  chain: ChainId,
  policyId?: string,
): Promise<void> {
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const groups = new Map<string, KupoMatch[]>();
  for (const match of matches) {
    const txHash = match.spent_at?.transaction_id;
    if (!txHash) continue;
    const rows = groups.get(txHash) ?? [];
    rows.push(match);
    groups.set(txHash, rows);
  }
  const cache = new Map<string, string | null>();
  const events: MarketEvent[] = [];
  for (const [txHash, inputs] of groups) {
    const observation = await spendObservation(cfg, bfCfg, txHash, inputs, cache, network);
    if (!observation) continue;
    const decoded = eventsFromSpend(observation);
    events.push(...(policyId ? decoded.filter((event) => policyMarketEvent(event, policyId)) : decoded));
  }
  const decorated = await decorateEvents(events, chain);
  if (decorated.length) await persistMarketEvents(decorated);
}

async function recoverMarketWindow(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  ctx: MarketScanCtx,
  window: MarketWindowState,
  enqueue: Enqueue,
  kind: "listings" | "sales" | "activity",
): Promise<MarketJobResult> {
  if (kind === "listings") {
    const kupoStart = Date.now();
    const page = await fetchMatches(cfg, ctx.address, {
      unspent: true,
      createdAfter: window.createdAfter,
      createdBefore: window.createdBefore,
    });
    const batchCount = listingWindowBatchCount(page.matches.length);
    await beginMarketWindow(ctx.chain, ctx.address, {
      ...window,
      pending: batchCount,
      startedAt: window.startedAt ?? Date.now(),
    });
    const fanOutStart = Date.now();
    const fanOutQueued = await fanOutListingBatches(
      ctx,
      window.createdAfter,
      window.createdBefore,
      page.matches,
      enqueue,
    );
    return {
      type: "scan-listings",
      runId: ctx.runId,
      scanned: page.matches.length,
      matchCount: page.matches.length,
      queued: fanOutQueued,
      fanOutQueued,
      kupoFetchMs: Date.now() - kupoStart,
      fanOutMs: Date.now() - fanOutStart,
    };
  }
  const spent = await fetchSpentWindow(cfg, ctx.address, window.createdAfter, window.createdBefore);
  if (kind === "sales") {
    await beginMarketWindow(ctx.chain, ctx.address, { ...window, pending: spent.length });
    for (const match of spent) {
      await enqueueScanSale(ctx, window.createdAfter, window.createdBefore, match, enqueue);
    }
    return { type: "scan-sales", runId: ctx.runId, scanned: spent.length, queued: spent.length };
  }
  const groups = new Map<string, KupoMatch[]>();
  for (const match of spent) {
    const txHash = match.spent_at?.transaction_id;
    if (!txHash) continue;
    const rows = groups.get(txHash) ?? [];
    rows.push(match);
    groups.set(txHash, rows);
  }
  const txs = [...groups.entries()];
  await beginMarketWindow(ctx.chain, ctx.address, { ...window, pending: txs.length });
  for (const [spendTx, inputs] of txs) {
    await enqueueScanActivityTx(ctx, window.createdAfter, window.createdBefore, spendTx, inputs, enqueue);
  }
  return { type: "scan-activity", runId: ctx.runId, scanned: spent.length, queued: txs.length };
}

type ScanListingsJob = {
  type: "scan-listings";
  chain: ChainId;
  runId: string;
  address: string;
  createdAfter?: number;
  createdBefore?: number;
  cronFlow?: boolean;
};

type ScanListingJob = {
  type: "scan-listing";
  chain: ChainId;
  runId: string;
  address: string;
  createdAfter: number;
  createdBefore: number;
  match?: SyncAssetMatchRef;
  matches?: SyncAssetMatchRef[];
  batchIndex?: number;
  policyId?: string;
  addressIndex?: number;
  gapFill?: boolean;
  cronFlow?: boolean;
};

function scanListingRefs(job: ScanListingJob): SyncAssetMatchRef[] {
  if (job.matches?.length) return job.matches;
  if (job.match) return [job.match];
  return [];
}

async function finishListingWindowIfReady(
  cfg: KupoConfig,
  ctx: MarketScanCtx,
  job: Pick<ScanListingJob, "chain" | "address" | "gapFill">,
  enqueue: Enqueue,
  refsLength: number,
  stats: { listings: number; offers: number },
  kickMarketIfIdle?: (chain: ChainId, runId: string, enqueue: Enqueue, cronFlow?: boolean) => Promise<number>,
  windowStartedAt?: number,
): Promise<{ remaining: number; advanceQueued: number }> {
  if (job.gapFill) return { remaining: 0, advanceQueued: 0 };
  const { remaining, window } = await finishMarketWindowUnit(job.chain, job.address);
  if (remaining !== 0 || !window) return { remaining, advanceQueued: 0 };
  const blocking = await countBlockingMarketWindowFailures(job.chain, job.address, window);
  if (blocking > 0) {
    console.warn(
      `[market] ${blocking} retryable market failures block advance for ${job.address} window ${window.createdAfter}-${window.createdBefore}`,
    );
    return { remaining: 0, advanceQueued: 0 };
  }
  await advanceListingsWindow(
    cfg,
    ctx,
    window.createdAfter,
    window.createdBefore,
    enqueue,
    refsLength,
    stats,
    kickMarketIfIdle,
    windowStartedAt ?? window.startedAt,
  );
  return { remaining: 0, advanceQueued: 1 };
}

type ScanSalesJob = {
  type: "scan-sales";
  chain: ChainId;
  runId: string;
  address: string;
  createdAfter?: number;
  createdBefore?: number;
  cronFlow?: boolean;
};

type ScanSaleJob = {
  type: "scan-sale";
  chain: ChainId;
  runId: string;
  address: string;
  createdAfter: number;
  createdBefore: number;
  match: SyncAssetMatchRef;
  policyId?: string;
  addressIndex?: number;
  gapFill?: boolean;
  cronFlow?: boolean;
};

type ScanActivityJob = {
  type: "scan-activity";
  chain: ChainId;
  runId: string;
  address: string;
  spentAfter?: number;
  cronFlow?: boolean;
};

type ScanActivityTxJob = {
  type: "scan-activity-tx";
  chain: ChainId;
  runId: string;
  address: string;
  createdAfter: number;
  createdBefore: number;
  spendTx: string;
  inputs: SyncAssetMatchRef[];
  policyId?: string;
  addressIndex?: number;
  gapFill?: boolean;
  cronFlow?: boolean;
};

type SyncMarketPolicyJob = {
  type: "sync-market-policy";
  chain: ChainId;
  runId: string;
  policyId: string;
  addressIndex?: number;
  kind?: MarketKind;
  cursor?: number;
  cronFlow?: boolean;
};

export async function runScanListings(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: ScanListingsJob,
  enqueue: Enqueue,
): Promise<MarketJobResult> {
  void bfCfg;
  if (!job.cronFlow) return { type: "scan-listings", runId: job.runId };
  const run = await fetchMarketRun(job.chain);
  if (!sameMarketRun(run, job.runId)) return { type: "scan-listings", runId: job.runId };
  const createdAfter = job.createdAfter ?? 1;
  const claim = await beginMarketCursor(job.chain, job.address, "listings", createdAfter);
  if (claim.status === "heal") {
    await enqueueMarketStep(
      { chain: job.chain, runId: job.runId, address: job.address, cronFlow: job.cronFlow },
      { kind: claim.kind, cursor: claim.cursor },
      enqueue,
    );
    return { type: "scan-listings", runId: job.runId, queued: 1 };
  }
  if (claim.status === "wait") return { type: "scan-listings", runId: job.runId, queued: 0 };
  if (claim.status !== "owned") return { type: "scan-listings", runId: job.runId };
  const openWindow = await fetchMarketWindow(job.chain, job.address);
  if (openWindow?.kind === "listings" && openWindow.pending > 0) {
    return recoverMarketWindow(cfg, bfCfg, {
      chain: job.chain,
      runId: job.runId,
      address: job.address,
      cronFlow: job.cronFlow,
    }, openWindow, enqueue, "listings");
  }
  const windowEnd = job.createdBefore ?? createdAfter + MARKET_SLOT_WINDOW;
  const kupoStart = Date.now();
  let page: Awaited<ReturnType<typeof fetchMatches>>;
  try {
    page = await fetchMatches(cfg, job.address, {
      unspent: true,
      createdAfter,
      createdBefore: windowEnd,
    });
  } catch (error) {
    const narrower = isRetryableKupoError(error) ? narrowSlotWindow(createdAfter, windowEnd) : null;
    if (narrower) {
      const [from, to] = narrower;
      await enqueue(
        withCronFlow(
          {
            type: "scan-listings",
            chain: job.chain,
            runId: job.runId,
            address: job.address,
            createdAfter: from,
            createdBefore: to,
          },
          job.cronFlow,
        ),
        { idempotencyKey: `listings:${job.chain}:${job.address}:${from}:${to}` },
      );
      return { type: "scan-listings", runId: job.runId, queued: 1 };
    }
    throw error;
  }
  const kupoFetchMs = Date.now() - kupoStart;
  const result = await fanOutListingsWindow(
    cfg,
    { chain: job.chain, runId: job.runId, address: job.address, cronFlow: job.cronFlow },
    createdAfter,
    windowEnd,
    page.matches,
    enqueue,
  );
  return { ...result, kupoFetchMs, matchCount: page.matches.length };
}

export async function runScanListing(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: ScanListingJob,
  enqueue: Enqueue,
  kickMarketIfIdle?: (chain: ChainId, runId: string, enqueue: Enqueue, cronFlow?: boolean) => Promise<number>,
): Promise<MarketJobResult> {
  if (!policyScopedMarketJob(job)) return { type: "scan-listing", runId: job.runId };
  const refs = scanListingRefs(job);
  if (!refs.length) return { type: "scan-listing", runId: job.runId, skip: true };
  const run = await fetchMarketRun(job.chain);
  if (!sameMarketRun(run, job.runId)) return { type: "scan-listing", runId: job.runId };
  if (job.cronFlow) await touchMarketLease(job.chain, job.address);
  const ctx: MarketScanCtx = {
    chain: job.chain,
    runId: job.runId,
    address: job.address,
    cronFlow: job.cronFlow,
    policyId: job.policyId,
    addressIndex: job.addressIndex,
  };
  const matches = refs.map((ref) => {
    const match = kupoMatchFromSyncRef(ref);
    match.address = job.address;
    return match;
  });
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const windowCtx = { createdAfter: job.createdAfter, createdBefore: job.createdBefore };
  const failureBase = {
    chain: job.chain,
    pipeline: "market" as const,
    runId: job.runId,
    venueAddress: job.address,
    window: windowCtx,
    ...(job.policyId ? { policyId: job.policyId } : {}),
  };
  const datumStart = Date.now();
  let utxos: Awaited<ReturnType<typeof matchesToUtxos>>;
  try {
    utxos = await matchesToUtxos(cfg, matches, bfCfg, SCAN_LISTING_CONCURRENCY);
  } catch (error) {
    const classified = classifySyncError(error);
    for (const ref of refs) {
      await recordSyncFailure({
        ...failureBase,
        entityType: "listing",
        entityKey: listingEntityKey(kupoMatchFromSyncRef(ref)),
        reason: "datum_resolution_failed",
        retryable: classified.retryable,
        message: classified.message,
        matchRef: ref,
      });
    }
    const { remaining, advanceQueued } = await finishListingWindowIfReady(
      cfg,
      ctx,
      job,
      enqueue,
      refs.length,
      { listings: 0, offers: 0 },
      kickMarketIfIdle,
    );
    return {
      type: "scan-listing",
      runId: job.runId,
      queued: advanceQueued,
      datumMs: Date.now() - datumStart,
      remaining,
    };
  }
  const datumMs = Date.now() - datumStart;

  const listings: Listing[] = [];
  const offers: Offer[] = [];
  for (let i = 0; i < matches.length; i++) {
    const utxo = utxos[i];
    const ref = refs[i]!;
    const entityKey = listingEntityKey(kupoMatchFromSyncRef(ref));
    if (!utxo) {
      await recordSyncFailure({
        ...failureBase,
        entityType: "listing",
        entityKey,
        reason: "datum_resolution_failed",
        retryable: true,
        message: "Datum resolution returned no UTXO",
        matchRef: ref,
      });
      continue;
    }
    let decoded: ReturnType<typeof listingFromUtxo>;
    try {
      decoded = listingFromUtxo(utxo, job.address);
    } catch (error) {
      const classified = classifySyncError(error);
      await recordSyncFailure({
        ...failureBase,
        entityType: "listing",
        entityKey,
        reason: "decode_failed",
        retryable: classified.retryable,
        message: classified.message,
        matchRef: ref,
      });
      continue;
    }
    if (!decoded.listing && !decoded.offer && isOfferScriptAddress(job.address)) {
      await recordSyncFailure({
        ...failureBase,
        entityType: "offer",
        entityKey,
        reason: "decode_failed",
        retryable: true,
        message: "Offer script UTXO decoded empty",
        matchRef: ref,
      });
      continue;
    }
    const listedAt = slotToIso(ref.slot, network);
    if (decoded.listing) {
      if (!job.policyId || decoded.listing.collectionPolicyId === job.policyId) {
        listings.push({
          ...decoded.listing,
          chain: job.chain,
          ...(listedAt ? { listedAt } : {}),
        });
      }
    }
    if (decoded.offer?.policyId && (!job.policyId || decoded.offer.policyId === job.policyId)) {
      offers.push({ ...decoded.offer, chain: job.chain });
    }
  }

  const existing = listings.length
    ? await fetchListingDocs(listings.map((row) => row.id), job.chain)
    : new Map();
  const freshListings = listings.filter((row) => existing.get(row.id)?.runId !== job.runId);
  let persistMs = 0;
  if (freshListings.length || offers.length) {
    const persistStart = Date.now();
    let listingsPersisted = false;
    try {
      const { fetchAssetMetas } = await import("./firebase.ts");
      const metas = await fetchAssetMetas(freshListings.map((listing) => listing.asset.unit), job.chain);
      const withMeta = freshListings.map((listing) =>
        applyAssetCache(listing, metas.get(listing.asset.unit.toLowerCase())),
      );
      if (withMeta.length) {
        await persistDecoded(job.runId, job.chain, withMeta, []);
        listingsPersisted = true;
      }
      for (const listing of listings) {
        await resolveSyncFailure(
          job.chain,
          "market",
          "listing",
          listingEntityKey({
            transaction_id: listing.utxo.txHash,
            output_index: listing.utxo.index,
          }),
        );
      }
      if (offers.length) {
        await persistDecoded(job.runId, job.chain, [], offers);
        for (const offer of offers) {
          await resolveSyncFailure(job.chain, "market", "offer", offer.id);
        }
      }
      const opened = eventsFromOpen({
        listings: withMeta,
        offers,
        postedAt: (utxo) =>
          withMeta.find(
            (listing) => listing.utxo.txHash === utxo.txHash && listing.utxo.index === utxo.index,
          )?.listedAt,
      }).filter((event) => !job.policyId || policyMarketEvent(event, job.policyId));
      const openedEvents = await decorateEvents(opened, job.chain);
      if (openedEvents.length) await persistMarketEvents(openedEvents);
    } catch (error) {
      const classified = classifySyncError(error);
      if (!listingsPersisted) {
        for (const listing of freshListings) {
          await recordSyncFailure({
            ...failureBase,
            entityType: "listing",
            entityKey: listingEntityKey({
              transaction_id: listing.utxo.txHash,
              output_index: listing.utxo.index,
            }),
            reason: classified.reason === "persist_failed" ? "persist_failed" : "decode_failed",
            message: classified.message,
            matchRef: refs.find(
              (ref) =>
                ref.transactionId === listing.utxo.txHash && ref.outputIndex === listing.utxo.index,
            ),
          });
        }
      }
      for (const offer of offers) {
        await recordSyncFailure({
          ...failureBase,
          entityType: "offer",
          entityKey: offer.id,
          reason: "persist_failed",
          message: classified.message,
          matchRef: refs.find(
            (ref) => offer.utxo.txHash === ref.transactionId && offer.utxo.index === ref.outputIndex,
          ),
        });
      }
    }
    persistMs = Date.now() - persistStart;
  }

  const { remaining, advanceQueued } = await finishListingWindowIfReady(
    cfg,
    ctx,
    job,
    enqueue,
    refs.length,
    { listings: freshListings.length, offers: offers.length },
    kickMarketIfIdle,
  );
  return {
    type: "scan-listing",
    runId: job.runId,
    listings: freshListings.length,
    offers: offers.length,
    queued: advanceQueued,
    datumMs,
    persistMs,
    skip: freshListings.length === 0 && offers.length === 0,
    remaining,
  };
}

export async function runScanSalesBlockfrost(
  bfCfg: BlockfrostConfig,
  job: ScanSalesJob,
  enqueue: Enqueue,
): Promise<MarketJobResult> {
  if (!job.cronFlow) return { type: "scan-sales", runId: job.runId };
  const watch = new Set(marketWatchAddresses());
  const cursor = (await fetchIndexCursor(job.chain)) ?? emptyIndexCursor();
  const page = await scanHistoricPage(bfCfg, job.address, watch, cursor, 25);
  const sales = page.sales.map((sale) => ({ ...sale, chain: job.chain }));
  const fresh = await salesNotStored(sales);
  if (fresh.length) {
    await persistSales(fresh);
    for (const sale of fresh) {
      const existing = await fetchCollection(sale.collectionPolicyId, job.chain);
      const current = BigInt(existing?.volumeLovelace ?? "0");
      await persistCollectionDerived(sale.collectionPolicyId, {
        volumeLovelace: (current + BigInt(sale.priceLovelace)).toString(),
      }, job.chain);
    }
    await ensureCollections(fresh.map((sale) => ({ policyId: sale.collectionPolicyId, chain: job.chain, sale })));
  }
  await persistIndexCursor(cursor, job.chain);
  const caughtUp = page.complete;
  if (caughtUp && job.cronFlow) {
    const staleOffers = await fetchOffersWithOtherRunId(job.runId, 400, job.chain);
    const kupo = kupoConfig();
    if (staleOffers.length && kupo) {
      await deleteStaleOffersIfAbsent(kupo, staleOffers, job.chain);
    }
    const vanished = await fetchListingsWithOtherRunId(job.runId, 400, job.chain);
    if (vanished.length && kupo) {
      const policies = [...new Set(vanished.map((listing) => listing.collectionPolicyId))];
      await deleteStaleListingsIfAbsent(kupo, vanished, job.chain);
      await refreshCollectionFloors(policies, job.chain);
    }
  }
  await bumpRun(job.runId, { sales: fresh.length, scanned: page.txs }, undefined, job.chain, "market");
  const cursorSlot = job.createdAfter ?? 1;
  if (!caughtUp) {
    await enqueueMarketStep(
      { chain: job.chain, runId: job.runId, address: job.address, cronFlow: job.cronFlow },
      { kind: "sales", cursor: cursorSlot },
      enqueue,
    );
  }
  const next = await advanceMarketCursor(job.chain, job.address, "sales", cursorSlot, caughtUp);
  if (next && (caughtUp || next.address !== job.address)) {
    await enqueueMarketStep(
      { chain: job.chain, runId: job.runId, address: job.address, cronFlow: job.cronFlow },
      next,
      enqueue,
    );
  }
  return {
    type: "scan-sales",
    runId: job.runId,
    sales: fresh.length,
    scanned: page.txs,
    queued: (caughtUp ? 0 : 1) + (next ? 1 : 0),
  };
}

export async function runScanSales(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: ScanSalesJob,
  enqueue: Enqueue,
): Promise<MarketJobResult> {
  if (!job.cronFlow) return { type: "scan-sales", runId: job.runId };
  const run = await fetchMarketRun(job.chain);
  if (!sameMarketRun(run, job.runId)) return { type: "scan-sales", runId: job.runId };
  const createdAfter = job.createdAfter ?? 1;
  const claim = await beginMarketCursor(job.chain, job.address, "sales", createdAfter);
  if (claim.status === "heal") {
    await enqueueMarketStep(
      { chain: job.chain, runId: job.runId, address: job.address, cronFlow: job.cronFlow },
      { kind: claim.kind, cursor: claim.cursor },
      enqueue,
    );
    return { type: "scan-sales", runId: job.runId, queued: 1 };
  }
  if (claim.status === "wait") return { type: "scan-sales", runId: job.runId, queued: 0 };
  if (claim.status !== "owned") return { type: "scan-sales", runId: job.runId };
  if (!(await kupoSpentSupported(cfg))) {
    if (!bfCfg) return { type: "scan-sales", runId: job.runId };
    return runScanSalesBlockfrost(bfCfg, job, enqueue);
  }
  const openWindow = await fetchMarketWindow(job.chain, job.address);
  if (openWindow?.kind === "sales" && openWindow.pending > 0) {
    return recoverMarketWindow(cfg, bfCfg, {
      chain: job.chain,
      runId: job.runId,
      address: job.address,
      cronFlow: job.cronFlow,
    }, openWindow, enqueue, "sales");
  }
  const from = Math.max(1, createdAfter);
  const to = job.createdBefore ?? from + MARKET_SLOT_WINDOW;
  const spent = await fetchSpentWindow(cfg, job.address, from, to);
  return fanOutSalesWindow(
    cfg,
    bfCfg,
    { chain: job.chain, runId: job.runId, address: job.address, cronFlow: job.cronFlow },
    from,
    to,
    spent,
    enqueue,
  );
}

export async function runScanSale(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: ScanSaleJob,
  enqueue: Enqueue,
  kickMarketIfIdle?: (chain: ChainId, runId: string, enqueue: Enqueue, cronFlow?: boolean) => Promise<number>,
): Promise<MarketJobResult> {
  if (!policyScopedMarketJob(job)) return { type: "scan-sale", runId: job.runId };
  const run = await fetchMarketRun(job.chain);
  if (!sameMarketRun(run, job.runId)) return { type: "scan-sale", runId: job.runId };
  if (job.cronFlow) await touchMarketLease(job.chain, job.address);
  const ctx: MarketScanCtx = {
    chain: job.chain,
    runId: job.runId,
    address: job.address,
    cronFlow: job.cronFlow,
    policyId: job.policyId,
    addressIndex: job.addressIndex,
  };
  const match = kupoMatchFromSyncRef(job.match);
  match.address = job.address;
  const entityKey = saleEntityKey(match);
  const failureBase = {
    chain: job.chain,
    pipeline: "market" as const,
    entityType: "sale" as const,
    entityKey,
    runId: job.runId,
    venueAddress: job.address,
    window: { createdAfter: job.createdAfter, createdBefore: job.createdBefore },
    matchRef: job.match,
    ...(job.policyId ? { policyId: job.policyId } : {}),
  };
  const cache = new Map<string, string | null>();
  const watch = new Set(marketWatchAddresses());
  let salesWritten = 0;
  const spendTx = match.spent_at?.transaction_id;
  try {
    const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
    const decoded = decodeListingMatch(match, job.address, datum);
    if (decoded.listing && spendTx) {
      if (!job.policyId || decoded.listing.collectionPolicyId === job.policyId) {
        const outputs = await fetchMatches(cfg, spendTx, {});
        const classified = classifySpend(txUtxosFromMatches(outputs.matches, match), watch, decoded.listing);
        if (classified === "sale") {
          const sale: Sale = {
            ...saleFromListing(decoded.listing, spendTx, new Date().toISOString()),
            chain: job.chain,
          };
          const fresh = await salesNotStored([sale]);
          if (fresh.length) {
            await persistSales(fresh);
            const existing = await fetchCollection(sale.collectionPolicyId, job.chain);
            const current = BigInt(existing?.volumeLovelace ?? "0");
            await persistCollectionDerived(sale.collectionPolicyId, {
              volumeLovelace: (current + BigInt(sale.priceLovelace)).toString(),
            }, job.chain);
            await ensureCollections([{ policyId: sale.collectionPolicyId, chain: job.chain, sale }]);
            salesWritten = 1;
          }
          await resolveSyncFailure(job.chain, "market", "sale", entityKey);
        }
      }
    }
  } catch (error) {
    const classified = classifySyncError(error);
    await recordSyncFailure({
      ...failureBase,
      reason: classified.reason === "persist_failed" ? "persist_failed" : "decode_failed",
      retryable: classified.retryable,
      message: classified.message,
    });
  }
  let advanceQueued = 0;
  if (!job.gapFill) {
    const { remaining, window } = await finishMarketWindowUnit(job.chain, job.address);
    if (remaining === 0 && window) {
      const blocking = await countBlockingMarketWindowFailures(job.chain, job.address, window);
      if (blocking > 0) {
        console.warn(
          `[market] ${blocking} retryable sale failures block advance for ${job.address} window ${window.createdAfter}-${window.createdBefore}`,
        );
        return { type: "scan-sale", runId: job.runId, sales: salesWritten, queued: 0 };
      }
      await advanceSalesWindow(
        cfg,
        bfCfg,
        ctx,
        window.createdAfter,
        window.createdBefore,
        enqueue,
        window.pending,
        salesWritten,
        kickMarketIfIdle,
      );
      advanceQueued = 1;
    }
  }
  return { type: "scan-sale", runId: job.runId, sales: salesWritten, queued: advanceQueued };
}

export async function runScanActivity(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: ScanActivityJob,
  enqueue: Enqueue,
  kickMarketIfIdle: (chain: ChainId, runId: string, enqueue: Enqueue, cronFlow?: boolean) => Promise<number>,
): Promise<MarketJobResult> {
  if (!job.cronFlow) return { type: "scan-activity", runId: job.runId };
  const run = await fetchMarketRun(job.chain);
  if (!sameMarketRun(run, job.runId)) return { type: "scan-activity", runId: job.runId };
  const spentAfter = job.spentAfter ?? 1;
  const claim = await beginMarketCursor(job.chain, job.address, "activity", spentAfter);
  if (claim.status === "heal") {
    await enqueueMarketStep(
      { chain: job.chain, runId: job.runId, address: job.address, cronFlow: job.cronFlow },
      { kind: claim.kind, cursor: claim.cursor },
      enqueue,
    );
    return { type: "scan-activity", runId: job.runId, queued: 1 };
  }
  if (claim.status === "wait") return { type: "scan-activity", runId: job.runId, queued: 0 };
  if (claim.status !== "owned") return { type: "scan-activity", runId: job.runId };
  if (!(await kupoSpentSupported(cfg))) {
    const next = await advanceMarketCursor(job.chain, job.address, "activity", 1, true);
    let queued = 0;
    if (next) {
      await enqueueMarketStep({ chain: job.chain, runId: job.runId, address: job.address, cronFlow: job.cronFlow }, next, enqueue);
      queued = 1;
    } else {
      queued = await kickMarketIfIdle(job.chain, job.runId, enqueue, job.cronFlow);
    }
    return { type: "scan-activity", runId: job.runId, scanned: 0, queued };
  }
  const openWindow = await fetchMarketWindow(job.chain, job.address);
  if (openWindow?.kind === "activity" && openWindow.pending > 0) {
    return recoverMarketWindow(cfg, bfCfg, {
      chain: job.chain,
      runId: job.runId,
      address: job.address,
      cronFlow: job.cronFlow,
    }, openWindow, enqueue, "activity");
  }
  const cursor = (await fetchIndexCursor(job.chain)) ?? emptyIndexCursor();
  const from = spentAfter > 1 ? spentAfter : Math.max(1, cursor.activityByAddress?.[job.address] ?? 1);
  const to = from + MARKET_SLOT_WINDOW;
  const matches = await fetchSpentWindow(cfg, job.address, from, to);
  return fanOutActivityWindow(
    cfg,
    { chain: job.chain, runId: job.runId, address: job.address, cronFlow: job.cronFlow },
    from,
    to,
    matches,
    enqueue,
  );
}

export async function runScanActivityTx(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: ScanActivityTxJob,
  enqueue: Enqueue,
  kickMarketIfIdle: (chain: ChainId, runId: string, enqueue: Enqueue, cronFlow?: boolean) => Promise<number>,
): Promise<MarketJobResult> {
  if (!policyScopedMarketJob(job)) return { type: "scan-activity-tx", runId: job.runId };
  const run = await fetchMarketRun(job.chain);
  if (!sameMarketRun(run, job.runId)) return { type: "scan-activity-tx", runId: job.runId };
  if (job.cronFlow) await touchMarketLease(job.chain, job.address);
  const ctx: MarketScanCtx = {
    chain: job.chain,
    runId: job.runId,
    address: job.address,
    cronFlow: job.cronFlow,
    policyId: job.policyId,
    addressIndex: job.addressIndex,
  };
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const cache = new Map<string, string | null>();
  const inputs = job.inputs.map((ref) => {
    const match = kupoMatchFromSyncRef(ref);
    match.address = job.address;
    return match;
  });
  const entityKey = activityTxEntityKey(job.spendTx);
  const failureBase = {
    chain: job.chain,
    pipeline: "market" as const,
    entityType: "activity_tx" as const,
    entityKey,
    runId: job.runId,
    venueAddress: job.address,
    window: { createdAfter: job.createdAfter, createdBefore: job.createdBefore },
    spendTx: job.spendTx,
    matchRefs: job.inputs,
    ...(job.policyId ? { policyId: job.policyId } : {}),
  };
  try {
    const observation = await spendObservation(cfg, bfCfg, job.spendTx, inputs, cache, network);
    if (observation) {
      const events = eventsFromSpend(observation).filter(
        (event) => !job.policyId || policyMarketEvent(event, job.policyId),
      );
      const decorated = await decorateEvents(events, job.chain);
      if (decorated.length) {
        await persistMarketEvents(decorated);
        await resolveSyncFailure(job.chain, "market", "activity_tx", entityKey);
      } else {
        await recordSyncFailure({
          ...failureBase,
          reason: "activity_decode_failed",
          retryable: true,
          message: "Spend observation produced no activity events",
        });
      }
    } else {
      await recordSyncFailure({
        ...failureBase,
        reason: "activity_decode_failed",
        retryable: true,
        message: "Spend observation returned no events",
      });
    }
  } catch (error) {
    const classified = classifySyncError(error);
    await recordSyncFailure({
      ...failureBase,
      reason: "activity_decode_failed",
      retryable: classified.retryable,
      message: classified.message,
    });
  }
  let advanceQueued = 0;
  if (!job.gapFill) {
    const { remaining, window } = await finishMarketWindowUnit(job.chain, job.address);
    if (remaining === 0 && window) {
      const blocking = await countBlockingMarketWindowFailures(job.chain, job.address, window);
      if (blocking > 0) {
        console.warn(
          `[market] ${blocking} retryable activity failures block advance for ${job.address} window ${window.createdAfter}-${window.createdBefore}`,
        );
        return { type: "scan-activity-tx", runId: job.runId, queued: 0 };
      }
      await advanceActivityWindow(
        cfg,
        ctx,
        window.createdAfter,
        window.createdBefore,
        enqueue,
        window.pending,
        kickMarketIfIdle,
      );
      advanceQueued = 1;
    }
  }
  return { type: "scan-activity-tx", runId: job.runId, queued: advanceQueued };
}

export async function runSyncMarketPolicyListings(
  cfg: KupoConfig,
  job: SyncMarketPolicyJob,
  address: string,
  cursor: number,
  enqueue: Enqueue,
): Promise<MarketJobResult> {
  const createdBefore = cursor + MARKET_SLOT_WINDOW;
  const page = await fetchMatches(cfg, address, {
    unspent: true,
    createdAfter: cursor,
    createdBefore,
  });
  return fanOutListingsWindow(
    cfg,
    {
      chain: job.chain,
      runId: job.runId,
      address,
      cronFlow: job.cronFlow,
      policyId: job.policyId,
      addressIndex: job.addressIndex ?? 0,
    },
    cursor,
    createdBefore,
    page.matches,
    enqueue,
  );
}

export async function runSyncMarketPolicySales(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: SyncMarketPolicyJob,
  address: string,
  cursor: number,
  enqueue: Enqueue,
): Promise<MarketJobResult> {
  const to = cursor + MARKET_SLOT_WINDOW;
  const spent = await fetchSpentWindow(cfg, address, cursor, to);
  const policySpent = spent.filter((match) => {
    const units = Object.keys(match.value.assets ?? {}).map((key) => unitFromKupoAssetKey(key));
    return units.some((unit) => unit.toLowerCase().startsWith(job.policyId));
  });
  return fanOutSalesWindow(
    cfg,
    bfCfg,
    {
      chain: job.chain,
      runId: job.runId,
      address,
      cronFlow: job.cronFlow,
      policyId: job.policyId,
      addressIndex: job.addressIndex ?? 0,
    },
    cursor,
    to,
    policySpent.length ? policySpent : spent,
    enqueue,
  );
}

export async function runSyncMarketPolicyActivity(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: SyncMarketPolicyJob,
  address: string,
  cursor: number,
  enqueue: Enqueue,
): Promise<MarketJobResult> {
  const to = cursor + MARKET_SLOT_WINDOW;
  const matches = await fetchSpentWindow(cfg, address, cursor, to);
  const policyMatches = matches.filter((match) => {
    const units = Object.keys(match.value.assets ?? {}).map((key) => unitFromKupoAssetKey(key));
    return units.some((unit) => unit.toLowerCase().startsWith(job.policyId));
  });
  return fanOutActivityWindow(
    cfg,
    {
      chain: job.chain,
      runId: job.runId,
      address,
      cronFlow: job.cronFlow,
      policyId: job.policyId,
      addressIndex: job.addressIndex ?? 0,
    },
    cursor,
    to,
    policyMatches.length ? policyMatches : matches,
    enqueue,
  );
}
