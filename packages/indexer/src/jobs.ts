import { readAppNetwork } from "@aggro/tx";
import { CIP67_LABEL, cip67Label, type ChainId, type Listing, type MarketEvent, type Offer, type Sale } from "@aggro/types";
import { DEFAULT_CHAIN, parseChainParam, resolveChain, splitCardanoUnit } from "@aggro/types";
import { chainIndexerReady, readyIndexerChains } from "./chain-index.ts";
import {
  applyCachedMetadata,
  classifySpend,
  listingFromUtxo,
  saleFromListing,
  scanHistoricPage,
  type BlockfrostConfig,
} from "./blockfrost.ts";
import {
  applyAssetCache,
  assetDocComplete,
  catalogCaughtUp,
  collectionStandardFromUnits,
  decodeListingMatch,
  identityCount,
  metadataFromKupoDatum,
  txUtxosFromMatches,
} from "./catalog-sync.ts";
import { marketWatchAddresses, indexerConfig, kupoConfig } from "./config.ts";
import { derivedCollectionMedia, derivedCollectionTitle, namesForCollectionTitle } from "./collections.ts";
import {
  advanceMarketCursor,
  beginMarketCursor,
  bumpRun,
  claimMarketWork,
  claimPolicySync,
  countDocs,
  deleteListings,
  deleteOffers,
  emptyIndexCursor,
  ensureCollections,
  fetchAssetMetas,
  fetchChainRun,
  fetchCollection,
  fetchCollectionPage,
  fetchCollectionsByIds,
  fetchFloorListing,
  fetchOffersByPolicy,
  fetchHome,
  fetchSalesByPolicy,
  finishCollectionSync,
  markCollectionSyncProcessing,
  fetchIndexCursor,
  fetchListingDocs,
  fetchListingsWithOtherRunId,
  fetchMarketRun,
  fetchMintDiscoverOffset,
  fetchOffersWithOtherRunId,
  fetchPolicyAssetRows,
  finishPolicyShard,
  isChainIndexerInProcess,
  releasePolicyShardLease,
  firebaseConfigured,
  idlePolicyShard,
  listingDocFrom,
  persistAssetMeta,
  persistCollectionDerived,
  persistIndexCursor,
  persistListings,
  persistMarketEvents,
  persistMintDiscoverOffset,
  persistOffers,
  persistRun,
  persistSales,
  policyShardsReady,
  prepareMarketWork,
  readPolicyShard,
  salesNotStored,
  touchPolicyLease,
  wakePolicyShard,
  type IndexPipeline,
  type IndexRun,
  type ListingDoc,
} from "./firebase.ts";
import {
  fetchKoiosAssetListPage,
  MINT_DISCOVER_PAGE,
  policiesFromAssetList,
} from "./mint-discover.ts";
import { refreshHomeForChain } from "./refresh-home.ts";
import { fetchKoiosMetadata, fetchPolicyLocks } from "./koios.ts";
import { needsAssetMetadata } from "./metadata.ts";
import { preferMetadata } from "./tx-metadata.ts";
import {
  fetchMatches,
  fetchSpentWindow,
  kupoPolicyPattern,
  kupoSpentSupported,
  kupoTipSlot,
  matchesToUtxos,
  resolveMatchDatum,
  unitsFromMatches,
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
import {
  CHAIN_QUEUE_GENERATION,
  FILL_DELAY_SECONDS,
  MARKET_FILL_DELAY_SECONDS,
  MARKET_QUEUE_GENERATION,
  MARKET_SLOT_WINDOW,
  POLICY_SEEK_PAGE,
  POLICY_SLOT_WINDOW,
  pickPolicy,
  policyShard,
  shardScanStart,
  type MarketKind,
  type PolicyShard,
} from "./schedule.ts";

export const INDEXER_TOPIC = "indexer";

/** Vercel cron/queues run the Kupo catalog. False = enabled. */
export const INDEXER_HALTED = false;

export type IndexerJob =
  | { type: "chain-start"; chain?: ChainId; cronFlow?: boolean }
  | { type: "market-start"; chain?: ChainId; cronFlow?: boolean }
  | { type: "discover-mints"; chain: ChainId; runId: string; offset?: number; cronFlow?: boolean }
  | {
      type: "refresh-policies";
      chain: ChainId;
      runId: string;
      afterPolicyId?: string;
      shard?: PolicyShard;
      cronFlow?: boolean;
    }
  | {
      type: "sync-policy";
      chain: ChainId;
      runId: string;
      policyId: string;
      createdAfter?: number;
      shard?: PolicyShard;
      forceRefresh?: boolean;
      /** UI resync: chain policy walk then per-policy market replay. */
      resyncMarket?: boolean;
      cronFlow?: boolean;
    }
  | {
      type: "sync-market-policy";
      chain: ChainId;
      runId: string;
      policyId: string;
      addressIndex?: number;
      kind?: MarketKind;
      cursor?: number;
      cronFlow?: boolean;
    }
  | { type: "scan-listings"; chain: ChainId; runId: string; address: string; createdAfter?: number; cronFlow?: boolean }
  | { type: "scan-sales"; chain: ChainId; runId: string; address: string; createdAfter?: number; cronFlow?: boolean }
  | { type: "scan-activity"; chain: ChainId; runId: string; address: string; spentAfter?: number; cronFlow?: boolean }
  | { type: "rollup"; chain: ChainId; runId: string; cronFlow?: boolean };

/** Stamp and propagate cron origin on every job a pipeline enqueues. */
function withCronFlow<T extends IndexerJob>(job: T, cronFlow?: boolean): T {
  if (!cronFlow) return job;
  return { ...job, cronFlow: true };
}

export type Enqueue = (
  job: IndexerJob,
  opts?: { idempotencyKey?: string; delaySeconds?: number },
) => Promise<void>;

export type IndexerJobResult = {
  type: IndexerJob["type"] | "skipped";
  runId?: string;
  scanned?: number;
  listings?: number;
  offers?: number;
  sales?: number;
  assets?: number;
  queued?: number;
  offerTvlLovelace?: string;
  volume24hLovelace?: string;
};

function optionalSlot(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? value : undefined;
}

function parseShard(value: unknown): PolicyShard | undefined {
  return value === 0 || value === 1 ? value : undefined;
}

function parseOffset(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : undefined;
}

function generationRunId(run: IndexRun | null, generation: string): string | undefined {
  const value = run?.queueGeneration;
  const prefix = `${generation}:`;
  if (!value?.startsWith(prefix)) return undefined;
  const runId = value.slice(prefix.length);
  return runId || undefined;
}

function sameRun(run: IndexRun | null, runId: string, pipeline: IndexPipeline): run is IndexRun {
  const generation = pipeline === "market" ? MARKET_QUEUE_GENERATION : CHAIN_QUEUE_GENERATION;
  return generationRunId(run, generation) === runId;
}

function jobChain(job: IndexerJob): ChainId {
  if ("chain" in job && job.chain) return resolveChain(job.chain);
  return DEFAULT_CHAIN;
}

function parseJobChain(row: { chain?: unknown }): ChainId {
  return parseChainParam(typeof row.chain === "string" ? row.chain : undefined) ?? DEFAULT_CHAIN;
}

export function parseIndexerJob(input: unknown): IndexerJob | null {
  if (!input || typeof input !== "object") return null;
  const row = input as {
    type?: unknown;
    chain?: unknown;
    runId?: unknown;
    address?: unknown;
    policyId?: unknown;
    afterPolicyId?: unknown;
    createdAfter?: unknown;
    spentAfter?: unknown;
    page?: unknown;
    offset?: unknown;
    shard?: unknown;
    forceRefresh?: unknown;
    resyncMarket?: unknown;
    cronFlow?: unknown;
    kind?: unknown;
    addressIndex?: unknown;
    cursor?: unknown;
  };
  const cronFlow = row.cronFlow === true ? ({ cronFlow: true } as const) : {};
  if (row.type === "start" || row.type === "chain-start") {
    const chain = parseChainParam(typeof row.chain === "string" ? row.chain : undefined);
    return chain ? { type: "chain-start", chain, ...cronFlow } : { type: "chain-start", ...cronFlow };
  }
  if (row.type === "market-start") {
    const chain = parseChainParam(typeof row.chain === "string" ? row.chain : undefined);
    return chain ? { type: "market-start", chain, ...cronFlow } : { type: "market-start", ...cronFlow };
  }
  if (typeof row.runId !== "string" || !row.runId) return null;
  const chain = parseJobChain(row);
  if (row.type === "refresh-policies") {
    const shard = parseShard(row.shard);
    return {
      type: "refresh-policies",
      chain,
      runId: row.runId,
      ...(typeof row.afterPolicyId === "string" ? { afterPolicyId: row.afterPolicyId } : {}),
      ...(shard != null ? { shard } : {}),
      ...cronFlow,
    };
  }
  if (row.type === "rollup") return { type: "rollup", chain, runId: row.runId, ...cronFlow };
  if (row.type === "sync-policy" && typeof row.policyId === "string" && row.policyId) {
    return {
      type: "sync-policy",
      chain,
      runId: row.runId,
      policyId: row.policyId.toLowerCase(),
      ...(optionalSlot(row.createdAfter) != null ? { createdAfter: optionalSlot(row.createdAfter) } : {}),
      ...(parseShard(row.shard) != null ? { shard: parseShard(row.shard) } : {}),
      ...(row.forceRefresh === true ? { forceRefresh: true } : {}),
      ...(row.resyncMarket === true ? { resyncMarket: true } : {}),
      ...cronFlow,
    };
  }
  if (row.type === "sync-market-policy" && typeof row.policyId === "string" && row.policyId) {
    const rawKind = (row as { kind?: unknown }).kind;
    const kind: MarketKind =
      rawKind === "sales" ? "sales" : rawKind === "activity" ? "activity" : "listings";
    const addressIndex = optionalSlot((row as { addressIndex?: unknown }).addressIndex);
    const cursor = optionalSlot((row as { cursor?: unknown }).cursor);
    return {
      type: "sync-market-policy",
      chain,
      runId: row.runId,
      policyId: row.policyId.toLowerCase(),
      ...(addressIndex != null ? { addressIndex } : {}),
      kind,
      ...(cursor != null ? { cursor } : {}),
      ...cronFlow,
    };
  }
  if (row.type === "discover-mints" || row.type === "discover-address") {
    const offset = parseOffset(row.offset) ?? parseOffset(row.page) ?? 0;
    return { type: "discover-mints", chain, runId: row.runId, offset, ...cronFlow };
  }
  if (typeof row.address !== "string" || !row.address) return null;
  const createdAfter = optionalSlot(row.createdAfter);
  if (row.type === "scan-listings") {
    return {
      type: "scan-listings",
      chain,
      runId: row.runId,
      address: row.address,
      ...(createdAfter != null ? { createdAfter } : {}),
      ...cronFlow,
    };
  }
  if (row.type === "scan-sales") {
    return {
      type: "scan-sales",
      chain,
      runId: row.runId,
      address: row.address,
      ...(createdAfter != null ? { createdAfter } : {}),
      ...cronFlow,
    };
  }
  if (row.type === "scan-activity") {
    const spentAfter = optionalSlot(row.spentAfter);
    return {
      type: "scan-activity",
      chain,
      runId: row.runId,
      address: row.address,
      ...(spentAfter != null ? { spentAfter } : {}),
      ...cronFlow,
    };
  }
  if (row.type === "scan-address") {
    return {
      type: "scan-listings",
      chain,
      runId: row.runId,
      address: row.address,
      ...(createdAfter != null ? { createdAfter } : {}),
      ...cronFlow,
    };
  }
  return null;
}

export async function processIndexerJob(job: IndexerJob, enqueue: Enqueue): Promise<IndexerJobResult> {
  if (!firebaseConfigured()) return { type: "skipped" };
  if (job.type === "chain-start") {
    return startChainPipeline(enqueue, job.chain, job.cronFlow);
  }
  if (job.type === "market-start") {
    return startMarketPipeline(enqueue, job.chain, job.cronFlow);
  }
  if (job.type === "discover-mints") {
    return discoverMints(job, enqueue);
  }
  const chain = jobChain(job);
  if (!chainIndexerReady(chain)) return { type: "skipped" };
  const cfg = kupoConfig();
  const bfCfg = indexerConfig();
  if (chain === "cardano" && !cfg) return { type: "skipped" };
  switch (job.type) {
    case "refresh-policies":
      return refreshPolicies(cfg!, job, enqueue);
    case "sync-policy":
      return syncPolicy(cfg!, bfCfg, job, enqueue);
    case "sync-market-policy":
      return syncMarketPolicy(cfg!, bfCfg, job, enqueue);
    case "scan-listings":
      return scanListings(cfg!, bfCfg, job, enqueue);
    case "scan-sales":
      return scanSales(cfg!, bfCfg, job, enqueue);
    case "scan-activity":
      return scanActivity(cfg!, bfCfg, job, enqueue);
    case "rollup":
      return rollup(job);
  }
}

async function startChainPipeline(
  enqueue: Enqueue,
  chain?: ChainId,
  cronFlow?: boolean,
): Promise<IndexerJobResult> {
  const desks = chain ? [resolveChain(chain)] : readyIndexerChains();
  let queued = 0;
  let runId: string | undefined;
  for (const desk of desks) {
    const result = await startChainRun(desk, enqueue, cronFlow);
    queued += result.queued ?? 0;
    runId = result.runId ?? runId;
  }
  return { type: "chain-start", runId, queued };
}

async function startMarketPipeline(
  enqueue: Enqueue,
  chain?: ChainId,
  cronFlow?: boolean,
): Promise<IndexerJobResult> {
  const desks = chain ? [resolveChain(chain)] : readyIndexerChains();
  let queued = 0;
  let runId: string | undefined;
  for (const desk of desks) {
    const result = await startMarketRun(desk, enqueue, cronFlow);
    queued += result.queued ?? 0;
    runId = result.runId ?? runId;
  }
  return { type: "market-start", runId, queued };
}

async function startChainRun(
  chain: ChainId,
  enqueue: Enqueue,
  cronFlow?: boolean,
): Promise<IndexerJobResult> {
  if (!chainIndexerReady(chain)) return { type: "chain-start", queued: 0 };
  if (chain !== "cardano") return { type: "chain-start", queued: 0 };
  const now = Date.now();
  if (cronFlow && (await isChainIndexerInProcess(chain, now))) {
    return { type: "chain-start", queued: 0 };
  }
  const current = await fetchChainRun(chain);
  const bound = generationRunId(current, CHAIN_QUEUE_GENERATION);
  const runId = bound ?? `${chain}-chain-${Date.now()}`;
  if (cronFlow) {
    if (!bound) {
      await persistRun(
        {
          runId,
          chain,
          phase: "catalog",
          catalogPending: 0,
          listingPending: 0,
          salesPending: 0,
          scanned: 0,
          listings: 0,
          offers: 0,
          sales: 0,
          assets: 0,
          startedAt: now,
          updatedAt: now,
          queueGeneration: `${CHAIN_QUEUE_GENERATION}:${runId}`,
        },
        "chain",
      );
    } else {
      await bumpRun(runId, {}, undefined, chain, "chain");
    }
  }
  let queued = 0;
  const mintOffset = await fetchMintDiscoverOffset(chain);
  await enqueueDiscoverMints(chain, runId, mintOffset, enqueue, cronFlow);
  queued += 1;
  const bucket = Math.floor(now / (FILL_DELAY_SECONDS * 1000));
  for (const shard of await policyShardsReady(chain, now)) {
    await enqueuePolicySeek(chain, runId, shard, enqueue, `b${bucket}`, undefined, cronFlow);
    queued += 1;
  }
  await enqueue(
    withCronFlow({ type: "chain-start", chain }, cronFlow),
    { idempotencyKey: `chain-start:${chain}:${bucket + 1}`, delaySeconds: FILL_DELAY_SECONDS },
  );
  return { type: "chain-start", runId, queued: queued + 1 };
}

async function startMarketRun(
  chain: ChainId,
  enqueue: Enqueue,
  cronFlow?: boolean,
): Promise<IndexerJobResult> {
  if (!chainIndexerReady(chain)) return { type: "market-start", queued: 0 };
  const addresses = chain === "cardano" ? marketWatchAddresses() : [];
  if (!addresses.length) return { type: "market-start", queued: 0 };
  const current = await fetchMarketRun(chain);
  const now = Date.now();
  const bound = generationRunId(current, MARKET_QUEUE_GENERATION);
  const runId = bound ?? `${chain}-market-${Date.now()}`;
  if (cronFlow) {
    if (!bound) {
      await persistRun(
        {
          runId,
          chain,
          phase: "listings",
          catalogPending: 0,
          listingPending: 0,
          salesPending: 0,
          scanned: 0,
          listings: current?.listings ?? 0,
          offers: current?.offers ?? 0,
          sales: current?.sales ?? 0,
          assets: 0,
          startedAt: now,
          updatedAt: now,
          queueGeneration: `${MARKET_QUEUE_GENERATION}:${runId}`,
        },
        "market",
      );
    } else {
      await bumpRun(runId, {}, undefined, chain, "market");
    }
    await prepareMarketWork(chain, addresses, now);
  }
  let queued = 0;
  const market = cronFlow ? await claimMarketWork(chain, addresses, now) : null;
  if (market) {
    await enqueueMarket(chain, runId, market, enqueue, cronFlow);
    queued += 1;
  }
  const bucket = Math.floor(now / (MARKET_FILL_DELAY_SECONDS * 1000));
  await enqueue(
    withCronFlow({ type: "market-start", chain }, cronFlow),
    {
      idempotencyKey: `market-start:${chain}:${bucket + 1}`,
      delaySeconds: MARKET_FILL_DELAY_SECONDS,
    },
  );
  await enqueue(
    withCronFlow({ type: "rollup", chain, runId }, cronFlow),
    { idempotencyKey: `rollup:${chain}:${Math.floor(now / 3_600_000)}` },
  );
  return { type: "market-start", runId, queued: queued + 2 };
}

async function enqueueDiscoverMints(
  chain: ChainId,
  runId: string,
  offset: number,
  enqueue: Enqueue,
  cronFlow?: boolean,
): Promise<void> {
  await enqueue(
    withCronFlow({ type: "discover-mints", chain, runId, offset }, cronFlow),
    { idempotencyKey: `mint:${chain}:${offset}` },
  );
}

async function enqueuePolicySeek(
  chain: ChainId,
  runId: string,
  shard: PolicyShard,
  enqueue: Enqueue,
  key: string,
  afterPolicyId?: string,
  cronFlow?: boolean,
): Promise<void> {
  await enqueue(
    withCronFlow(
      {
        type: "refresh-policies",
        chain,
        runId,
        shard,
        ...(afterPolicyId ? { afterPolicyId } : {}),
      },
      cronFlow,
    ),
    { idempotencyKey: `seek:${chain}:${shard}:${key}` },
  );
}

/** When every venue address finished a cycle, restart listings at tip immediately. */
async function kickMarketIfIdle(
  chain: ChainId,
  runId: string,
  enqueue: Enqueue,
  cronFlow?: boolean,
): Promise<boolean> {
  if (!cronFlow) return false;
  const addresses = chain === "cardano" ? marketWatchAddresses() : [];
  if (!addresses.length) return false;
  const now = Date.now();
  await prepareMarketWork(chain, addresses, now);
  const market = await claimMarketWork(chain, addresses, now);
  if (!market) return false;
  await enqueueMarket(chain, runId, market, enqueue, cronFlow);
  return true;
}

async function enqueueMarket(
  chain: ChainId,
  runId: string,
  step: { address: string; kind: MarketKind; cursor: number },
  enqueue: Enqueue,
  cronFlow?: boolean,
): Promise<void> {
  if (step.kind === "listings") {
    await enqueue(
      withCronFlow(
        { type: "scan-listings", chain, runId, address: step.address, createdAfter: step.cursor },
        cronFlow,
      ),
      { idempotencyKey: `list:${chain}:${step.address}:${step.cursor}` },
    );
    return;
  }
  if (step.kind === "sales") {
    await enqueue(
      withCronFlow(
        { type: "scan-sales", chain, runId, address: step.address, createdAfter: step.cursor },
        cronFlow,
      ),
      { idempotencyKey: `sale:${chain}:${step.address}:${step.cursor}` },
    );
    return;
  }
  await enqueue(
    withCronFlow(
      { type: "scan-activity", chain, runId, address: step.address, spentAfter: step.cursor },
      cronFlow,
    ),
    { idempotencyKey: `act:${chain}:${step.address}:${step.cursor}` },
  );
}

async function handoffPolicy(
  chain: ChainId,
  runId: string,
  policyId: string,
  enqueue: Enqueue,
  opts?: { resyncMarket?: boolean; cronFlow?: boolean },
): Promise<void> {
  const shard = policyShard(policyId);
  if (opts?.resyncMarket) {
    await releasePolicyShardLease(chain, shard);
    const marketRun = await fetchMarketRun(chain);
    if (marketRun?.runId) {
      await enqueue(
        {
          type: "sync-market-policy",
          chain,
          runId: marketRun.runId,
          policyId,
        },
        { idempotencyKey: `mkt-pol:${chain}:${policyId}:${Date.now()}` },
      );
      return;
    }
    await finishCollectionSync(policyId, chain);
    return;
  }
  if (opts?.cronFlow) {
    await finishPolicyShard(chain, shard, policyId);
  } else {
    await releasePolicyShardLease(chain, shard);
  }
  await finishCollectionSync(policyId, chain);
  if (opts?.cronFlow) {
    await enqueuePolicySeek(chain, runId, shard, enqueue, policyId, policyId, opts.cronFlow);
  }
}

async function discoverMints(
  job: Extract<IndexerJob, { type: "discover-mints" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchChainRun(chain);
  if (!sameRun(run, job.runId, "chain")) return { type: "discover-mints", runId: job.runId };
  const offset = job.offset ?? 0;
  const page = await fetchKoiosAssetListPage(offset);
  const policies = policiesFromAssetList(page);
  let queued = 0;
  if (policies.length) {
    const known = await fetchCollectionsByIds(policies, chain);
    const byPolicy = new Map(known.map((row) => [row.policyId, row]));
    const stubs = policies
      .filter((policyId) => !byPolicy.has(policyId))
      .map((policyId) => ({ policyId, chain }));
    if (stubs.length) await ensureCollections(stubs);
    const wake = policies.find((policyId) => byPolicy.get(policyId)?.assetsComplete !== true);
    if (wake && job.cronFlow) {
      const shard = await wakePolicyShard(chain, wake);
      if (shard != null) {
        await enqueuePolicySeek(chain, job.runId, shard, enqueue, `wake:${offset}`, undefined, job.cronFlow);
        queued += 1;
      }
    }
  }
  if (job.cronFlow) {
    await bumpRun(job.runId, { scanned: page.length }, undefined, chain, "chain");
    const nextOffset = page.length === 0 ? 0 : offset + page.length;
    await persistMintDiscoverOffset(chain, nextOffset);
    if (page.length >= MINT_DISCOVER_PAGE) {
      await enqueueDiscoverMints(chain, job.runId, nextOffset, enqueue, job.cronFlow);
      queued += 1;
    }
  }
  return { type: "discover-mints", runId: job.runId, scanned: page.length, queued };
}

async function refreshPolicies(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "refresh-policies" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  if (!job.cronFlow) return { type: "refresh-policies", runId: job.runId, queued: 0 };
  const chain = job.chain;
  const run = await fetchChainRun(chain);
  if (!sameRun(run, job.runId, "chain")) return { type: "refresh-policies", runId: job.runId };
  const shard = job.shard ?? 0;
  const now = Date.now();
  const state = await readPolicyShard(chain, shard);
  if (state.currentPolicy && state.leaseUntil > now) {
    const held = await fetchCollection(state.currentPolicy, chain);
    if (held?.syncStatus === "queued" || held?.syncStatus === "processing") {
      return { type: "refresh-policies", runId: job.runId, queued: 0 };
    }
    const heldCursor = held?.catalogCursorSlot;
    const heldAfter = heldCursor && heldCursor > 0 ? heldCursor : undefined;
    await enqueue(
      withCronFlow(
        {
          type: "sync-policy",
          chain,
          runId: job.runId,
          policyId: state.currentPolicy,
          shard,
          ...(heldAfter ? { createdAfter: heldAfter } : {}),
        },
        job.cronFlow,
      ),
      { idempotencyKey: `pol:${chain}:${state.currentPolicy}:${heldAfter ?? 0}` },
    );
    return { type: "refresh-policies", runId: job.runId, queued: 1 };
  }
  if (state.idleUntil > now) return { type: "refresh-policies", runId: job.runId, queued: 0 };
  const tip = await kupoTipSlot(cfg);
  let after = job.afterPolicyId ?? state.after ?? shardScanStart(shard);
  for (let pageNo = 0; pageNo < 8; pageNo += 1) {
    const page = await fetchCollectionPage(after, POLICY_SEEK_PAGE, chain);
    const pick = pickPolicy(
      shard,
      page.map((collection) => ({
        policyId: collection.policyId,
        assetsComplete: collection.assetsComplete,
        policyLocked: collection.policyLocked,
        catalogCursorSlot: collection.catalogCursorSlot,
        syncStatus: collection.syncStatus,
      })),
      POLICY_SEEK_PAGE,
      tip,
    );
    if ("policyId" in pick) {
      const row = page.find((collection) => collection.policyId === pick.policyId);
      const cursor = row?.catalogCursorSlot;
      const createdAfter = cursor && cursor > 0 ? cursor : undefined;
      if (job.cronFlow) {
        const claimed = await claimPolicySync(chain, shard, pick.policyId, now);
        if (!claimed) return { type: "refresh-policies", runId: job.runId, queued: 0 };
      }
      await enqueue(
        withCronFlow(
          {
            type: "sync-policy",
            chain,
            runId: job.runId,
            policyId: pick.policyId,
            shard,
            ...(createdAfter ? { createdAfter } : {}),
          },
          job.cronFlow,
        ),
        { idempotencyKey: `pol:${chain}:${pick.policyId}:${createdAfter ?? 0}` },
      );
      return { type: "refresh-policies", runId: job.runId, queued: 1 };
    }
    if ("seekAfter" in pick) {
      after = pick.seekAfter;
      continue;
    }
    if (job.cronFlow) await idlePolicyShard(chain, shard, now);
    return { type: "refresh-policies", runId: job.runId, queued: 0 };
  }
  await enqueuePolicySeek(chain, job.runId, shard, enqueue, after ?? "page", after, job.cronFlow);
  return { type: "refresh-policies", runId: job.runId, queued: 1 };
}

async function syncPolicy(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: Extract<IndexerJob, { type: "sync-policy" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchChainRun(chain);
  if (!sameRun(run, job.runId, "chain")) return { type: "sync-policy", runId: job.runId };
  const shard = job.shard ?? policyShard(job.policyId);
  await touchPolicyLease(chain, shard, job.policyId);
  const existing = await fetchCollection(job.policyId, chain);
  if (existing?.syncStatus === "queued") {
    await markCollectionSyncProcessing(job.policyId, chain);
  }
  const createdAfter = job.createdAfter ?? existing?.catalogCursorSlot ?? 0;
  const createdBefore = createdAfter + POLICY_SLOT_WINDOW;
  const etag = job.forceRefresh ? undefined : createdAfter === 0 ? existing?.catalogEtag : undefined;
  const page = await fetchMatches(
    cfg,
    kupoPolicyPattern(job.policyId),
    {
      unspent: true,
      createdAfter: createdAfter || undefined,
      createdBefore,
    },
    etag,
  );
  if (page.notModified) {
    if (existing?.assetsComplete === true) {
      const tip = await kupoTipSlot(cfg);
      await refreshStoredCollection(
        cfg,
        job.policyId,
        chain,
        { assetsComplete: true, catalogEtag: page.etag, catalogCursorSlot: tip },
        true,
      );
      await handoffPolicy(chain, job.runId, job.policyId, enqueue, {
        resyncMarket: job.resyncMarket,
        cronFlow: job.cronFlow,
      });
      return { type: "sync-policy", runId: job.runId, assets: 0, queued: 1 };
    }
    const tip = await kupoTipSlot(cfg);
    const cursor = existing?.catalogCursorSlot ?? createdAfter;
    const nextAfter = catalogCaughtUp(cursor, tip) ? cursor : cursor + POLICY_SLOT_WINDOW;
    await enqueue(
      withCronFlow(
        {
          type: "sync-policy",
          chain,
          runId: job.runId,
          policyId: job.policyId,
          shard,
          createdAfter: Math.max(createdAfter, cursor),
          forceRefresh: true,
          ...(job.resyncMarket ? { resyncMarket: true } : {}),
        },
        job.cronFlow,
      ),
      { idempotencyKey: `pol:${chain}:${job.policyId}:refresh:${nextAfter}` },
    );
    return { type: "sync-policy", runId: job.runId, assets: 0, queued: 1 };
  }
  const units = unitsFromMatches(page.matches, job.policyId);
  const metas = await fetchAssetMetas(units, chain);
  const pendingUnits = units.filter((unit) => !metas.get(unit.toLowerCase())?.complete);
  const cache = new Map<string, string | null>();
  const drafts: Array<{ unit: string; meta: ReturnType<typeof metadataFromKupoDatum>; slot?: number }> = [];
  for (const unit of pendingUnits) {
    const match =
      page.matches.find((row) =>
        Object.keys(row.value.assets ?? {}).some(
          (key) => unitFromKupoAssetKey(key).toLowerCase() === unit,
        ),
      ) ?? page.matches[0];
    const datum = match ? await resolveMatchDatum(cfg, match, cache, bfCfg) : null;
    const meta = metadataFromKupoDatum(datum);
    const sibling = await cip68SiblingMeta(unit, page.matches, cache, cfg, bfCfg);
    drafts.push({
      unit,
      meta: preferMetadata(meta, sibling),
      slot: match?.created_at?.slot_no,
    });
  }
  const missing = drafts.filter((row) => needsAssetMetadata(row.meta)).map((row) => row.unit);
  const koios = missing.length ? await fetchKoiosMetadata(missing) : new Map();
  let written = 0;
  for (const draft of drafts) {
    const lookedUp = koios.get(draft.unit.toLowerCase());
    const merged = lookedUp ? preferMetadata(draft.meta, lookedUp.meta) : draft.meta;
    const parts = splitCardanoUnit(draft.unit);
    await persistAssetMeta(draft.unit, {
      ...merged,
      chain,
      policyId: job.policyId,
      assetName: parts.assetName,
      complete: assetDocComplete(merged) || Boolean(lookedUp),
      createdAtSlot: draft.slot,
    });
    written += 1;
  }
  const latestMetas = await fetchAssetMetas(units, chain);
  const pendingLeft = units.filter((unit) => !latestMetas.get(unit.toLowerCase())?.complete);
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(createdBefore, tip);
  if (pendingLeft.length > 0) {
    await refreshStoredCollection(cfg, job.policyId, chain, {
      catalogCursorSlot: createdAfter,
      catalogEtag: page.etag,
    });
    await enqueue(
      withCronFlow(
        {
          type: "sync-policy",
          chain,
          runId: job.runId,
          policyId: job.policyId,
          shard,
          createdAfter,
          forceRefresh: true,
          ...(job.resyncMarket ? { resyncMarket: true } : {}),
        },
        job.cronFlow,
      ),
      { idempotencyKey: `pol:${chain}:${job.policyId}:${createdAfter}:pending:${pendingLeft[0]}` },
    );
    if (job.cronFlow) {
      await bumpRun(job.runId, { assets: written }, undefined, chain, "chain");
    }
    return { type: "sync-policy", runId: job.runId, assets: written, queued: 1 };
  }
  if (!caughtUp) {
    await refreshStoredCollection(cfg, job.policyId, chain, {
      catalogCursorSlot: createdBefore,
      catalogEtag: page.etag,
    });
    await enqueue(
      withCronFlow(
        {
          type: "sync-policy",
          chain,
          runId: job.runId,
          policyId: job.policyId,
          shard,
          createdAfter: createdBefore,
          ...(job.resyncMarket ? { resyncMarket: true } : {}),
        },
        job.cronFlow,
      ),
      { idempotencyKey: `pol:${chain}:${job.policyId}:${createdBefore}` },
    );
    if (job.cronFlow) {
      await bumpRun(job.runId, { assets: written }, undefined, chain, "chain");
    }
    return { type: "sync-policy", runId: job.runId, assets: written, queued: 1 };
  }
  await refreshStoredCollection(
    cfg,
    job.policyId,
    chain,
    {
      assetsComplete: true,
      catalogEtag: page.etag,
      catalogCursorSlot: createdBefore,
    },
    true,
  );
  if (job.cronFlow) {
    await bumpRun(job.runId, { assets: written }, undefined, chain, "chain");
  }
  await handoffPolicy(chain, job.runId, job.policyId, enqueue, {
    resyncMarket: job.resyncMarket,
    cronFlow: job.cronFlow,
  });
  return { type: "sync-policy", runId: job.runId, assets: written, queued: 1 };
}

function policyMarketEvent(event: MarketEvent, policyId: string): boolean {
  if (event.policyId?.toLowerCase() === policyId) return true;
  const unit = event.unit?.toLowerCase();
  return Boolean(unit && unit.startsWith(policyId));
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
      await deleteListings(staleListings.map((listing) => listing.id), chain);
    }
    const staleOffers = (await fetchOffersWithOtherRunId(runId, 400, chain)).filter(
      (offer) => offer.policyId === policyId,
    );
    if (staleOffers.length) {
      await deleteOffers(staleOffers.map((offer) => offer.id), chain);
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

async function syncMarketPolicy(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: Extract<IndexerJob, { type: "sync-market-policy" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const policyId = job.policyId;
  const run = await fetchMarketRun(chain);
  if (!sameRun(run, job.runId, "market")) return { type: "sync-market-policy", runId: job.runId };
  const addresses = marketWatchAddresses();
  const addressIndex = job.addressIndex ?? 0;
  const kind = job.kind ?? "listings";
  const cursor = job.cursor ?? 1;
  if (addressIndex >= addresses.length) {
    await finalizePolicyMarketSync(chain, policyId, job.runId, job.cronFlow);
    return { type: "sync-market-policy", runId: job.runId, queued: 0 };
  }
  const address = addresses[addressIndex]!;
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  let scanned = 0;
  let queued = 0;

  if (kind === "listings") {
    const createdBefore = cursor + MARKET_SLOT_WINDOW;
    const page = await fetchMatches(cfg, address, {
      unspent: true,
      createdAfter: cursor,
      createdBefore,
    });
    const matches = page.matches;
    scanned = matches.length;
    const utxos = await matchesToUtxos(cfg, matches, bfCfg);
    const listings: Listing[] = [];
    const offers: Offer[] = [];
    for (let i = 0; i < utxos.length; i += 1) {
      const utxo = utxos[i]!;
      const match = matches[i];
      const decoded = listingFromUtxo(utxo, address);
      const listedAt = slotToIso(match?.created_at?.slot_no, network);
      if (decoded.listing && decoded.listing.collectionPolicyId === policyId) {
        listings.push({
          ...decoded.listing,
          chain,
          ...(listedAt ? { listedAt } : {}),
        });
      }
      if (decoded.offer?.policyId === policyId) {
        offers.push({ ...decoded.offer, chain });
      }
    }
    const metas = await fetchAssetMetas(listings.map((listing) => listing.asset.unit), chain);
    const withMeta = listings.map((listing) =>
      applyAssetCache(listing, metas.get(listing.asset.unit.toLowerCase())),
    );
    await persistDecoded(job.runId, chain, withMeta, offers);
    const opened = eventsFromOpen({
      listings: withMeta,
      offers,
      postedAt: (utxo) => {
        const match = matches.find(
          (row) => row.transaction_id === utxo.txHash && row.output_index === utxo.index,
        );
        return slotToIso(match?.created_at?.slot_no, network);
      },
    }).filter((event) => policyMarketEvent(event, policyId));
    const openedEvents = await decorateEvents(opened, chain);
    if (openedEvents.length) await persistMarketEvents(openedEvents);
    const tip = await kupoTipSlot(cfg);
    const caughtUp = catalogCaughtUp(createdBefore, tip);
    if (!caughtUp) {
      await enqueueMarketPolicyStep(chain, job.runId, policyId, { addressIndex, kind, cursor: createdBefore }, enqueue, job.cronFlow);
      queued = 1;
    } else {
      await enqueueMarketPolicyStep(chain, job.runId, policyId, { addressIndex, kind: "sales", cursor: 1 }, enqueue, job.cronFlow);
      queued = 1;
    }
    return { type: "sync-market-policy", runId: job.runId, scanned, listings: listings.length, offers: offers.length, queued };
  }

  if (kind === "sales") {
    const to = cursor + MARKET_SLOT_WINDOW;
    const spent = await fetchSpentWindow(cfg, address, cursor, to);
    scanned = spent.length;
    const watch = new Set(marketWatchAddresses());
    const sales: Sale[] = [];
    const cache = new Map<string, string | null>();
    for (const match of spent) {
      const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
      const decoded = decodeListingMatch(match, address, datum);
      if (!decoded.listing || decoded.listing.collectionPolicyId !== policyId) continue;
      const spendTx = match.spent_at?.transaction_id;
      if (!spendTx) continue;
      const outputs = await fetchMatches(cfg, spendTx, {});
      const classified = classifySpend(txUtxosFromMatches(outputs.matches, match), watch, decoded.listing);
      if (classified !== "sale") continue;
      sales.push({ ...saleFromListing(decoded.listing, spendTx, new Date().toISOString()), chain });
    }
    const fresh = await salesNotStored(sales);
    if (fresh.length) {
      await persistSales(fresh);
      const existing = await fetchCollection(policyId, chain);
      const current = BigInt(existing?.volumeLovelace ?? "0");
      let added = 0n;
      for (const sale of fresh) {
        added += BigInt(sale.priceLovelace);
      }
      await persistCollectionDerived(policyId, {
        volumeLovelace: (current + added).toString(),
      }, chain);
    }
    const policySpent = spent.filter((match) => {
      const units = Object.keys(match.value.assets ?? {}).map((key) => unitFromKupoAssetKey(key));
      return units.some((unit) => unit.toLowerCase().startsWith(policyId));
    });
    if (policySpent.length) await recordPolicySpendActivity(cfg, bfCfg, policySpent, chain, policyId);
    const tip = await kupoTipSlot(cfg);
    const caughtUp = catalogCaughtUp(to, tip);
    if (!caughtUp) {
      await enqueueMarketPolicyStep(chain, job.runId, policyId, { addressIndex, kind, cursor: to }, enqueue, job.cronFlow);
      queued = 1;
    } else {
      await enqueueMarketPolicyStep(chain, job.runId, policyId, { addressIndex, kind: "activity", cursor: 1 }, enqueue, job.cronFlow);
      queued = 1;
    }
    return { type: "sync-market-policy", runId: job.runId, scanned, sales: fresh.length, queued };
  }

  const to = cursor + MARKET_SLOT_WINDOW;
  const matches = await fetchSpentWindow(cfg, address, cursor, to);
  scanned = matches.length;
  const policyMatches = matches.filter((match) => {
    const units = Object.keys(match.value.assets ?? {}).map((key) => unitFromKupoAssetKey(key));
    return units.some((unit) => unit.toLowerCase().startsWith(policyId));
  });
  if (policyMatches.length) await recordPolicySpendActivity(cfg, bfCfg, policyMatches, chain, policyId);
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(to, tip);
  if (!caughtUp) {
    await enqueueMarketPolicyStep(chain, job.runId, policyId, { addressIndex, kind: "activity", cursor: to }, enqueue, job.cronFlow);
    queued = 1;
  } else if (addressIndex + 1 >= addresses.length) {
    await finalizePolicyMarketSync(chain, policyId, job.runId, job.cronFlow);
  } else {
    await enqueueMarketPolicyStep(
      chain,
      job.runId,
      policyId,
      { addressIndex: addressIndex + 1, kind: "listings", cursor: 1 },
      enqueue,
      job.cronFlow,
    );
    queued = 1;
  }
  return { type: "sync-market-policy", runId: job.runId, scanned, queued };
}

async function recordPolicySpendActivity(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  matches: KupoMatch[],
  chain: ChainId,
  policyId: string,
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
    events.push(...eventsFromSpend(observation).filter((event) => policyMarketEvent(event, policyId)));
  }
  const decorated = await decorateEvents(events, chain);
  if (decorated.length) await persistMarketEvents(decorated);
}

async function refreshStoredCollection(
  cfg: KupoConfig,
  policyId: string,
  chain: ChainId,
  extra: { assetsComplete?: boolean; catalogEtag?: string; catalogCursorSlot?: number } = {},
  lookupLock = false,
): Promise<void> {
  const existing = await fetchCollection(policyId, chain);
  const rows = await fetchPolicyAssetRows(policyId, chain);
  if (!existing || rows.length === 0) {
    await persistCollectionDerived(
      policyId,
      {
        ...extra,
        ...(rows.length === 0 && extra.assetsComplete ? { assetCount: 0, onChainAssetCount: 0 } : {}),
      },
      chain,
    );
    return;
  }
  const units = rows.map((row) => `${policyId}${row.assetName}`);
  let policyLocked = existing.policyLocked;
  if (lookupLock && policyLocked !== true) {
    const tip = await kupoTipSlot(cfg);
    const locked = (await fetchPolicyLocks([policyId], tip)).get(policyId.toLowerCase());
    if (locked != null) policyLocked = locked;
  }
  const title = derivedCollectionTitle(existing, namesForCollectionTitle(rows));
  const media = derivedCollectionMedia(
    existing,
    rows.map((row) => ({
      unit: row.unit || `${policyId}${row.assetName}`,
      image: row.image,
      assetName: row.assetName,
      createdAtSlot: row.createdAtSlot,
      fetchedAt: row.fetchedAt,
    })),
  );
  await persistCollectionDerived(
    policyId,
    {
      ...extra,
      assetCount: identityCount(units),
      onChainAssetCount: rows.length,
      metadataStandard: collectionStandardFromUnits(units),
      ...(policyLocked != null ? { policyLocked } : {}),
      ...(title && title !== existing.title ? { title } : {}),
      ...(media ?? {}),
    },
    chain,
  );
}

async function cip68SiblingMeta(
  unit: string,
  matches: KupoMatchLike[],
  cache: Map<string, string | null>,
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
): Promise<ReturnType<typeof metadataFromKupoDatum>> {
  const name = unit.slice(56);
  if (cip67Label(name) !== 222) return {};
  const refName = `${CIP67_LABEL.referenceNft}${name.slice(8)}`;
  const match = matches.find((row) =>
    Object.keys(row.value.assets ?? {}).some((key) =>
      unitFromKupoAssetKey(key).toLowerCase().endsWith(refName),
    ),
  );
  if (!match) return {};
  const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
  return metadataFromKupoDatum(datum);
}

type KupoMatchLike = Parameters<typeof resolveMatchDatum>[1];

async function persistDecoded(runId: string, chain: ChainId, listings: Listing[], offers: Offer[]): Promise<void> {
  const metas = await fetchAssetMetas(listings.map((listing) => listing.asset.unit), chain);
  const previous = await fetchListingDocs(listings.map((listing) => listing.id), chain);
  const docs: ListingDoc[] = listings.map((listing) => {
    const prev = previous.get(listing.id);
    const cached = metas.get(listing.asset.unit.toLowerCase());
    const merged = applyCachedMetadata({ ...listing, chain }, prev, cached);
    const withTime = {
      ...merged,
      chain,
      listedAt: prev?.listedAt ?? merged.listedAt,
    };
    const doc = listingDocFrom(withTime, runId, needsAssetMetadata(withTime) && !cached);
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
  const seen = new Set<string>();
  for (const listing of listings) {
    if (seen.has(listing.collectionPolicyId)) continue;
    seen.add(listing.collectionPolicyId);
    const floor = await fetchFloorListing(listing.collectionPolicyId, chain);
    if (floor) {
      await persistCollectionDerived(listing.collectionPolicyId, {
        floorLovelace: floor.priceLovelace,
      }, chain);
    }
  }
}

async function writeHome(chain: ChainId): Promise<void> {
  await refreshHomeForChain(chain);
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

async function decorateEvents(events: MarketEvent[], chain: ChainId): Promise<MarketEvent[]> {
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
    events.push(...eventsFromSpend(observation));
  }
  const decorated = await decorateEvents(events, chain);
  if (decorated.length) await persistMarketEvents(decorated);
}

async function scanListings(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: Extract<IndexerJob, { type: "scan-listings" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  if (!job.cronFlow) return { type: "scan-listings", runId: job.runId };
  const chain = job.chain;
  const run = await fetchMarketRun(chain);
  if (!sameRun(run, job.runId, "market")) return { type: "scan-listings", runId: job.runId };
  const createdAfter = job.createdAfter ?? 1;
  const claim = await beginMarketCursor(chain, job.address, "listings", createdAfter);
  if (claim.status === "heal") {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: claim.kind, cursor: claim.cursor }, enqueue, job.cronFlow);
    return { type: "scan-listings", runId: job.runId, queued: 1 };
  }
  if (claim.status === "wait") throw new Error(`listings cursor for ${job.address} is not at ${createdAfter} yet`);
  if (claim.status !== "owned") return { type: "scan-listings", runId: job.runId };
  const createdBefore = createdAfter + MARKET_SLOT_WINDOW;
  const page = await fetchMatches(cfg, job.address, {
    unspent: true,
    createdAfter,
    createdBefore,
  });
  const matches = page.matches;
  const utxos = await matchesToUtxos(cfg, matches, bfCfg);
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const listings: Listing[] = [];
  const offers: Offer[] = [];
  for (let i = 0; i < utxos.length; i += 1) {
    const utxo = utxos[i]!;
    const match = matches[i];
    const decoded = listingFromUtxo(utxo, job.address);
    const listedAt = slotToIso(match?.created_at?.slot_no, network);
    if (decoded.listing) {
      listings.push({
        ...decoded.listing,
        chain,
        ...(listedAt ? { listedAt } : {}),
      });
    }
    if (decoded.offer?.policyId) offers.push({ ...decoded.offer, chain });
  }
  const metas = await fetchAssetMetas(listings.map((listing) => listing.asset.unit), chain);
  const withMeta = listings.map((listing) =>
    applyAssetCache(listing, metas.get(listing.asset.unit.toLowerCase())),
  );
  await persistDecoded(job.runId, chain, withMeta, offers);
  const opened = eventsFromOpen({
    listings: withMeta,
    offers,
    postedAt: (utxo) => {
      const match = matches.find(
        (row) => row.transaction_id === utxo.txHash && row.output_index === utxo.index,
      );
      return slotToIso(match?.created_at?.slot_no, network);
    },
  });
  const openedEvents = await decorateEvents(opened, chain);
  if (openedEvents.length) await persistMarketEvents(openedEvents);
  await bumpRun(job.runId, {
    scanned: matches.length,
    listings: listings.length,
    offers: offers.length,
  }, undefined, chain, "market");
  if (listings.length || offers.length) await writeHome(chain);
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(createdBefore, tip);
  if (!caughtUp) {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: "listings", cursor: createdBefore }, enqueue, job.cronFlow);
  }
  const next = await advanceMarketCursor(chain, job.address, "listings", caughtUp ? 1 : createdBefore, caughtUp);
  if (next && (caughtUp || next.address !== job.address)) await enqueueMarket(chain, job.runId, next, enqueue, job.cronFlow);
  return {
    type: "scan-listings",
    runId: job.runId,
    scanned: matches.length,
    listings: listings.length,
    offers: offers.length,
    queued: next ? 1 : 0,
  };
}

async function scanSalesBlockfrost(
  bfCfg: BlockfrostConfig,
  chain: ChainId,
  job: Extract<IndexerJob, { type: "scan-sales" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  if (!job.cronFlow) return { type: "scan-sales", runId: job.runId };
  const watch = new Set(marketWatchAddresses());
  const cursor = (await fetchIndexCursor(chain)) ?? emptyIndexCursor();
  const page = await scanHistoricPage(bfCfg, job.address, watch, cursor, 25);
  const sales = page.sales.map((sale) => ({ ...sale, chain }));
  const fresh = await salesNotStored(sales);
  if (fresh.length) {
    await persistSales(fresh);
    for (const sale of fresh) {
      const existing = await fetchCollection(sale.collectionPolicyId, chain);
      const current = BigInt(existing?.volumeLovelace ?? "0");
      await persistCollectionDerived(sale.collectionPolicyId, {
        volumeLovelace: (current + BigInt(sale.priceLovelace)).toString(),
      }, chain);
    }
    await ensureCollections(fresh.map((sale) => ({ policyId: sale.collectionPolicyId, chain, sale })));
  }
  await persistIndexCursor(cursor, chain);
  const caughtUp = page.complete;
  if (caughtUp) {
    const staleOffers = await fetchOffersWithOtherRunId(job.runId, 400, chain);
    if (staleOffers.length) await deleteOffers(staleOffers.map((offer) => offer.id), chain);
    const vanished = await fetchListingsWithOtherRunId(job.runId, 400, chain);
    if (vanished.length) await deleteListings(vanished.map((listing) => listing.id), chain);
  }
  await bumpRun(job.runId, { sales: fresh.length, scanned: page.txs }, undefined, chain, "market");
  const cursorSlot = job.createdAfter ?? 1;
  if (!caughtUp) {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: "sales", cursor: cursorSlot }, enqueue, job.cronFlow);
  }
  const next = await advanceMarketCursor(chain, job.address, "sales", cursorSlot, caughtUp);
  if (next && (caughtUp || next.address !== job.address)) await enqueueMarket(chain, job.runId, next, enqueue, job.cronFlow);
  return {
    type: "scan-sales",
    runId: job.runId,
    sales: fresh.length,
    scanned: page.txs,
    queued: (caughtUp ? 0 : 1) + (next ? 1 : 0),
  };
}

async function scanSales(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: Extract<IndexerJob, { type: "scan-sales" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  if (!job.cronFlow) return { type: "scan-sales", runId: job.runId };
  const chain = job.chain;
  const run = await fetchMarketRun(chain);
  if (!sameRun(run, job.runId, "market")) return { type: "scan-sales", runId: job.runId };
  const createdAfter = job.createdAfter ?? 1;
  const claim = await beginMarketCursor(chain, job.address, "sales", createdAfter);
  if (claim.status === "heal") {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: claim.kind, cursor: claim.cursor }, enqueue, job.cronFlow);
    return { type: "scan-sales", runId: job.runId, queued: 1 };
  }
  if (claim.status === "wait") throw new Error(`sales cursor for ${job.address} is not at ${createdAfter} yet`);
  if (claim.status !== "owned") return { type: "scan-sales", runId: job.runId };
  if (!(await kupoSpentSupported(cfg))) {
    if (!bfCfg) return { type: "scan-sales", runId: job.runId };
    return scanSalesBlockfrost(bfCfg, chain, job, enqueue);
  }
  const cursor = (await fetchIndexCursor(chain)) ?? emptyIndexCursor();
  const from = createdAfter > 1 ? createdAfter : Math.max(1, cursor.salesSlot ?? 1);
  const to = from + MARKET_SLOT_WINDOW;
  const spent = await fetchSpentWindow(cfg, job.address, from, to);
  const watch = new Set(marketWatchAddresses());
  const sales: Sale[] = [];
  let maxSlot = cursor.salesSlot ?? 0;
  const cache = new Map<string, string | null>();
  for (const match of spent) {
    const slot = match.spent_at?.slot_no ?? 0;
    if (slot > maxSlot) maxSlot = slot;
    const spendTx = match.spent_at?.transaction_id;
    const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
    const decoded = decodeListingMatch(match, job.address, datum);
    if (!decoded.listing) continue;
    if (!spendTx) continue;
    const outputs = await fetchMatches(cfg, spendTx, {});
    const classified = classifySpend(txUtxosFromMatches(outputs.matches, match), watch, decoded.listing);
    if (classified !== "sale") continue;
    const soldAt = new Date().toISOString();
    sales.push({ ...saleFromListing(decoded.listing, spendTx, soldAt), chain });
  }
  const fresh = await salesNotStored(sales);
  if (fresh.length) {
    await persistSales(fresh);
    for (const sale of fresh) {
      const existing = await fetchCollection(sale.collectionPolicyId, chain);
      const current = BigInt(existing?.volumeLovelace ?? "0");
      await persistCollectionDerived(sale.collectionPolicyId, {
        volumeLovelace: (current + BigInt(sale.priceLovelace)).toString(),
      }, chain);
    }
    await ensureCollections(fresh.map((sale) => ({ policyId: sale.collectionPolicyId, chain, sale })));
  }
  await recordSpendActivity(cfg, bfCfg, spent, chain);
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(to, tip);
  if (caughtUp) {
    const staleOffers = await fetchOffersWithOtherRunId(job.runId, 400, chain);
    if (staleOffers.length) await deleteOffers(staleOffers.map((offer) => offer.id), chain);
    const vanished = await fetchListingsWithOtherRunId(job.runId, 400, chain);
    if (vanished.length) await deleteListings(vanished.map((listing) => listing.id), chain);
  }
  if (maxSlot) await persistIndexCursor({ ...cursor, salesSlot: Math.max(maxSlot, to) }, chain);
  await bumpRun(job.runId, { sales: fresh.length, scanned: spent.length }, undefined, chain, "market");
  if (!caughtUp) {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: "sales", cursor: to }, enqueue, job.cronFlow);
  }
  const next = await advanceMarketCursor(chain, job.address, "sales", caughtUp ? 1 : to, caughtUp);
  if (next && (caughtUp || next.address !== job.address)) await enqueueMarket(chain, job.runId, next, enqueue, job.cronFlow);
  return { type: "scan-sales", runId: job.runId, sales: fresh.length, scanned: spent.length, queued: next ? 1 : 0 };
}

async function scanActivity(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: Extract<IndexerJob, { type: "scan-activity" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  if (!job.cronFlow) return { type: "scan-activity", runId: job.runId };
  const chain = job.chain;
  const run = await fetchMarketRun(chain);
  if (!sameRun(run, job.runId, "market")) return { type: "scan-activity", runId: job.runId };
  const spentAfter = job.spentAfter ?? 1;
  const claim = await beginMarketCursor(chain, job.address, "activity", spentAfter);
  if (claim.status === "heal") {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: claim.kind, cursor: claim.cursor }, enqueue, job.cronFlow);
    return { type: "scan-activity", runId: job.runId, queued: 1 };
  }
  if (claim.status === "wait") throw new Error(`activity cursor for ${job.address} is not at ${spentAfter} yet`);
  if (claim.status !== "owned") return { type: "scan-activity", runId: job.runId };
  if (!(await kupoSpentSupported(cfg))) {
    const next = await advanceMarketCursor(chain, job.address, "activity", 1, true);
    let queued = 0;
    if (next) {
      await enqueueMarket(chain, job.runId, next, enqueue, job.cronFlow);
      queued = 1;
    } else {
      queued = (await kickMarketIfIdle(chain, job.runId, enqueue, job.cronFlow)) ? 1 : 0;
    }
    return { type: "scan-activity", runId: job.runId, scanned: 0, queued };
  }
  const cursor = (await fetchIndexCursor(chain)) ?? emptyIndexCursor();
  const from = spentAfter > 1 ? spentAfter : Math.max(1, cursor.activityByAddress?.[job.address] ?? 1);
  const to = from + MARKET_SLOT_WINDOW;
  const matches = await fetchSpentWindow(cfg, job.address, from, to);
  await recordSpendActivity(cfg, bfCfg, matches, chain);
  const latest = (await fetchIndexCursor(chain)) ?? cursor;
  await persistIndexCursor(
    {
      ...latest,
      activityByAddress: { ...latest.activityByAddress, [job.address]: to },
    },
    chain,
  );
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(to, tip);
  if (!caughtUp) {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: "activity", cursor: to }, enqueue, job.cronFlow);
  }
  const next = await advanceMarketCursor(chain, job.address, "activity", caughtUp ? 1 : to, caughtUp);
  let queued = 0;
  if (next && (caughtUp || next.address !== job.address)) {
    await enqueueMarket(chain, job.runId, next, enqueue, job.cronFlow);
    queued = 1;
  } else if (caughtUp && !next) {
    queued = (await kickMarketIfIdle(chain, job.runId, enqueue, job.cronFlow)) ? 1 : 0;
  }
  return { type: "scan-activity", runId: job.runId, scanned: matches.length, queued };
}

async function rollup(job: Extract<IndexerJob, { type: "rollup" }>): Promise<IndexerJobResult> {
  if (!job.cronFlow) return { type: "rollup", runId: job.runId };
  const chain = job.chain;
  const run = await fetchMarketRun(chain);
  if (!sameRun(run, job.runId, "market")) return { type: "rollup", runId: job.runId };
  await bumpRun(job.runId, {}, undefined, chain, "market");
  await writeHome(chain);
  const [home, listings, sales] = await Promise.all([
    fetchHome(),
    countDocs("listings", chain),
    countDocs("sales", chain),
  ]);
  return {
    type: "rollup",
    runId: job.runId,
    listings,
    offers: home?.offerCount ?? 0,
    sales,
    offerTvlLovelace: home?.offerTvlLovelace,
    volume24hLovelace: home?.volume24hLovelace,
  };
}

export type IndexOnceResult = {
  scanned: number;
  listings: number;
  offers: number;
  sales: number;
  assets: number;
  complete: boolean;
};

export async function indexOnce(): Promise<IndexOnceResult> {
  const queue: IndexerJob[] = [{ type: "chain-start" }, { type: "market-start" }];
  const totals = { scanned: 0, listings: 0, offers: 0, sales: 0, assets: 0, complete: false };
  const seen = new Set<string>();
  while (queue.length) {
    const job = queue.shift()!;
    const key = JSON.stringify(job);
    if (seen.has(key)) continue;
    seen.add(key);
    const result = await processIndexerJob(job, async (next) => {
      queue.push(next);
    });
    totals.scanned += result.scanned ?? 0;
    totals.listings += result.listings ?? 0;
    totals.offers += result.offers ?? 0;
    totals.sales += result.sales ?? 0;
    totals.assets += result.assets ?? 0;
    if (result.type === "rollup") totals.complete = true;
    if (result.type === "skipped") break;
  }
  const home = await fetchHome();
  return {
    ...totals,
    offers: home?.offerCount ?? totals.offers,
  };
}
