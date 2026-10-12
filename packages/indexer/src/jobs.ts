import { readAppNetwork } from "@aggro/tx";
import { cip67Label, type ChainId, type Listing, type MarketEvent, type Offer } from "@aggro/types";
import {
  countCatalogNfts,
  DEFAULT_CHAIN,
  parseChainParam,
  resolveChain,
  splitCardanoUnit,
} from "@aggro/types";
import { chainIndexerReady, readyIndexerChains } from "./chain-index.ts";
import {
  applyCachedMetadata,
  classifySpend,
  fetchBlockfrostPolicyAssets,
  listingFromUtxo,
  saleFromListing,
  scanHistoricPage,
  type BlockfrostConfig,
} from "./blockfrost.ts";
import {
  applyAssetCache,
  assetDocComplete,
  catalogCaughtUp,
  policyStoredAssetsComplete,
  collectionStandardFromUnits,
  decodeListingMatch,
  findCip68ReferenceMatch,
  findMatchForUnit,
  identityCount,
  kupoMatchFromSyncRef,
  metadataFromKupoDatum,
  syncAssetMatchRef,
  txUtxosFromMatches,
  type SyncAssetMatchRef,
} from "./catalog-sync.ts";
import { marketWatchAddresses, indexerConfig, kupoConfig } from "./config.ts";
import { derivedCollectionMedia, derivedCollectionTitle, namesForCollectionTitle } from "./collections.ts";
import {
  beginCatalogAssetWindow,
  bumpRun,
  claimMarketWork,
  claimPolicySync,
  clearCatalogAssetWindow,
  countDocs,
  countLeasedPolicyShards,
  commitBlockCursor,
  deleteListings,
  detectMarketStalls,
  detectPolicyStalls,
  emptyIndexCursor,
  ensureCollections,
  fetchAssetMetas,
  fetchChainRun,
  fetchCatalogWindow,
  fetchCollection,
  fetchCollectionsNeedingSync,
  fetchFloorListing,
  sumCollectionVolume,
  fetchOffersByPolicy,
  fetchHome,
  fetchMarketActivityStamps,
  finishCatalogAssetUnit,
  finishCollectionSync,
  countRetryableFailuresForPolicy,
  fetchRetryableFailures,
  fetchSyncFailuresByKeys,
  isMarketIndexerAtCapacity,
  isMarketIndexerInProcess,
  markCollectionSyncProcessing,
  fetchIndexCursor,
  fetchListingDocs,
  fetchListingsWithOtherRunId,
  fetchMarketRun,
  finishPolicyEpoch,
  fetchOffersWithOtherRunId,
  fetchPolicyAssetRows,
  finishPolicyShard,
  notePolicyMintHandoff,
  recordSyncFailure,
  releasePolicyShardLease,
  resolveSyncFailure,
  setCatalogGapParked,
  databaseConfigured,
  idlePolicyShard,
  listingDocFrom,
  persistAssetMeta,
  persistCollectionDerived,
  persistIndexCursor,
  persistListings,
  persistMarketEvents,
  persistOffers,
  persistRun,
  persistSales,
  resolveBlockCursor,
  policyShardsReady,
  prepareMarketWork,
  readPolicyShard,
  readDiscoverAddresses,
  salesNotStored,
  touchPolicyLease,
  type IndexPipeline,
  type IndexRun,
  type ListingDoc,
} from "./db/index.ts";
import {
  CHAIN_RETRY_FAILURES_CAP,
  classifySyncError,
  policyWindowEntityKey,
  RETRY_SYNC_ASSET_WINDOW,
  SYNC_FAILURE_MAX_ATTEMPTS,
  syncErrorHint,
} from "./sync-errors.ts";
import {
  blockDiscoverBackpressured,
  BLOCK_DISCOVER_BUDGET_MS,
  groupHandoffByPolicy,
  shouldSelfChainBlockDiscovery,
  unitsNeedingSync,
  walkBlockDiscovery,
  type ChainBlock,
  type MintUnit,
} from "./block-discover.ts";
import { connectChainSync, ogmiosConfig } from "./ogmios-chain.ts";
import type { MintDiscoverPhase } from "./mint-discover.ts";
import { refreshHomeForChain } from "./refresh-home.ts";
import { fetchKoiosMetadata, fetchPolicyLocks } from "./koios.ts";
import { needsAssetMetadata } from "./metadata.ts";
import { preferMetadata } from "./tx-metadata.ts";
import {
  fetchMatches,
  fetchSpentWindow,
  isRetryableKupoError,
  kupoAssetKey,
  kupoPolicyPattern,
  kupoSpentSupported,
  kupoTipSlot,
  matchesToUtxos,
  quantityFromMatch,
  resolveMatchDatum,
  unitsFromMatches,
  unitFromKupoAssetKey,
  type KupoConfig,
  type KupoMatch,
} from "./kupo.ts";
import {
  runScanActivity,
  runScanActivityTx,
  runScanListing,
  runScanListings,
  runScanSale,
  runScanSales,
  runSyncMarketPolicyActivity,
  runSyncMarketPolicyListings,
  runSyncMarketPolicySales,
} from "./market-jobs.ts";
import {
  eventsFromOpen,
  eventsFromSpend,
  slotToIso,
  type SpendObservation,
  type TxOutput,
} from "./market-activity.ts";
import {
  CHAIN_QUEUE_GENERATION,
  FILL_DELAY_MS,
  fillerDelayMs,
  narrowSlotWindow,
  MARKET_QUEUE_GENERATION,
  MARKET_SLOT_WINDOW,
  marketStableTip,
  POLICY_SEEK_PAGE,
  POLICY_SHARD_COUNT,
  POLICY_SLOT_WINDOW,
  needsPolicySync,
  pickPolicy,
  policyShard,
  shardScanStart,
  type MarketKind,
  type PolicyShard,
} from "./schedule.ts";

const SYNC_ASSET_BATCH_SIZE = 12;

function envInt(name: string, fallback: number): number {
  const raw = process.env[name];
  if (raw == null || raw === "") return fallback;
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

const SYNC_ASSET_CONCURRENCY = envInt("SYNC_ASSET_CONCURRENCY", 4);

type SyncAssetItem = {
  unit: string;
  /** Omitted when the policy-page match set missed this unit — sync-asset fetches per-unit. */
  match?: SyncAssetMatchRef;
  siblingMatch?: SyncAssetMatchRef;
  /** On-chain quantity from the Kupo output that minted or holds this asset. */
  quantity?: string;
};

export const INDEXER_TOPIC = "indexer";

export type IndexerJob =
  | { type: "chain-start"; chain?: ChainId; cronFlow?: boolean }
  | { type: "market-start"; chain?: ChainId; cronFlow?: boolean }
  | {
      type: "discover-mints";
      chain: ChainId;
      runId: string;
      phase?: MintDiscoverPhase;
      nativeOffset?: number;
      plutusOffset?: number;
      nativeHighWater?: number;
      plutusHighWater?: number;
      /** Legacy asset_list offset — treated as nativeOffset when phase is absent. */
      offset?: number;
      cronFlow?: boolean;
    }
  | {
      type: "discover-blocks";
      chain: ChainId;
      runId: string;
      /** Last committed height when this message was enqueued. `-1` starts at genesis. */
      fromHeight: number;
      cronFlow?: boolean;
    }
  | {
      type: "finish-policy";
      chain: ChainId;
      runId: string;
      policyId: string;
      epoch: number;
      cronFlow?: boolean;
    }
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
      createdBefore?: number;
      shard?: PolicyShard;
      forceRefresh?: boolean;
      /** UI resync: chain policy walk then per-policy market replay. */
      resyncMarket?: boolean;
      cronFlow?: boolean;
    }
  | {
      type: "sync-asset";
      chain: ChainId;
      runId: string;
      policyId: string;
      createdAfter: number;
      createdBefore: number;
      /** Legacy single-asset message shape. */
      unit?: string;
      match?: SyncAssetMatchRef;
      siblingMatch?: SyncAssetMatchRef;
      /** Batched asset sync (preferred). */
      items?: SyncAssetItem[];
      shard?: PolicyShard;
      resyncMarket?: boolean;
      /** Gap-fill retry — skip catalogWindow pending accounting. */
      gapFill?: boolean;
      /** Block discovery handoff. Does not take a policy-shard lease. */
      blockHandoff?: boolean;
      /** Set on the last batch for a block so finish-policy can run after it succeeds. */
      finishEpoch?: number;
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
  | {
      type: "scan-listings";
      chain: ChainId;
      runId: string;
      address: string;
      createdAfter?: number;
      createdBefore?: number;
      cronFlow?: boolean;
    }
  | {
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
    }
  | {
      type: "scan-sales";
      chain: ChainId;
      runId: string;
      address: string;
      createdAfter?: number;
      createdBefore?: number;
      cronFlow?: boolean;
    }
  | {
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
    }
  | { type: "scan-activity"; chain: ChainId; runId: string; address: string; spentAfter?: number; cronFlow?: boolean }
  | {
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
    }
  | { type: "rollup"; chain: ChainId; runId: string; cronFlow?: boolean }
  | { type: "sync-retry-failures"; chain: ChainId; runId: string; cronFlow?: boolean }
  | { type: "market-retry-failures"; chain: ChainId; runId: string; cronFlow?: boolean };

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

function optionalSlot(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? value : undefined;
}

function parseShard(value: unknown): PolicyShard | undefined {
  return value === 0 || value === 1 || value === 2 || value === 3 ? value : undefined;
}

function parseSyncAssetItems(value: unknown): SyncAssetItem[] | undefined {
  if (!Array.isArray(value)) return undefined;
  const items: SyncAssetItem[] = [];
  for (const row of value) {
    if (!row || typeof row !== "object") continue;
    const entry = row as { unit?: unknown; match?: unknown; siblingMatch?: unknown; quantity?: unknown };
    if (typeof entry.unit !== "string" || !entry.unit) continue;
    const match = parseSyncAssetMatchRef(entry.match);
    const siblingMatch = parseSyncAssetMatchRef(entry.siblingMatch);
    const quantity = typeof entry.quantity === "string" && entry.quantity ? entry.quantity : undefined;
    items.push({
      unit: entry.unit.toLowerCase(),
      ...(match ? { match } : {}),
      ...(siblingMatch ? { siblingMatch } : {}),
      ...(quantity ? { quantity } : {}),
    });
  }
  return items.length ? items : undefined;
}

function parseOffset(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : undefined;
}

function parseBlockHeight(value: unknown): number | undefined {
  return typeof value === "number" && Number.isInteger(value) && value >= -1 ? value : undefined;
}

function parseSyncAssetMatchRef(value: unknown): SyncAssetMatchRef | undefined {
  if (!value || typeof value !== "object") return undefined;
  const row = value as {
    transactionId?: unknown;
    outputIndex?: unknown;
    slot?: unknown;
    datumHash?: unknown;
    datum?: unknown;
    datumType?: unknown;
  };
  if (typeof row.transactionId !== "string" || !row.transactionId) return undefined;
  if (typeof row.outputIndex !== "number" || !Number.isFinite(row.outputIndex)) return undefined;
  return {
    transactionId: row.transactionId,
    outputIndex: row.outputIndex,
    ...(optionalSlot(row.slot) != null ? { slot: optionalSlot(row.slot) } : {}),
    ...(row.datumHash === null || typeof row.datumHash === "string" ? { datumHash: row.datumHash } : {}),
    ...(typeof row.datum === "string" ? { datum: row.datum } : {}),
    ...(row.datumType === "inline" || row.datumType === "hash" ? { datumType: row.datumType } : {}),
  };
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
    phase?: unknown;
    nativeOffset?: unknown;
    plutusOffset?: unknown;
    nativeHighWater?: unknown;
    plutusHighWater?: unknown;
    shard?: unknown;
    forceRefresh?: unknown;
    resyncMarket?: unknown;
    cronFlow?: unknown;
    kind?: unknown;
    addressIndex?: unknown;
    cursor?: unknown;
    unit?: unknown;
    createdBefore?: unknown;
    match?: unknown;
    matches?: unknown;
    batchIndex?: unknown;
    siblingMatch?: unknown;
    spendTx?: unknown;
    inputs?: unknown;
    gapFill?: unknown;
    fromHeight?: unknown;
    epoch?: unknown;
    blockHandoff?: unknown;
    finishEpoch?: unknown;
  };
  const cronFlow = row.cronFlow === true ? ({ cronFlow: true } as const) : {};
  const gapFill = row.gapFill === true ? ({ gapFill: true } as const) : {};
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
  if (row.type === "sync-retry-failures") {
    return { type: "sync-retry-failures", chain, runId: row.runId, ...cronFlow };
  }
  if (row.type === "discover-blocks") {
    const fromHeight = parseBlockHeight(row.fromHeight);
    if (fromHeight == null) return null;
    return { type: "discover-blocks", chain, runId: row.runId, fromHeight, ...cronFlow };
  }
  if (row.type === "finish-policy" && typeof row.policyId === "string" && row.policyId) {
    const epoch = parseBlockHeight(row.epoch);
    if (epoch == null || epoch < 1) return null;
    return {
      type: "finish-policy",
      chain,
      runId: row.runId,
      policyId: row.policyId.toLowerCase(),
      epoch,
      ...cronFlow,
    };
  }
  if (row.type === "market-retry-failures") {
    return { type: "market-retry-failures", chain, runId: row.runId, ...cronFlow };
  }
  if (row.type === "sync-policy" && typeof row.policyId === "string" && row.policyId) {
    return {
      type: "sync-policy",
      chain,
      runId: row.runId,
      policyId: row.policyId.toLowerCase(),
      ...(optionalSlot(row.createdAfter) != null ? { createdAfter: optionalSlot(row.createdAfter) } : {}),
      ...(optionalSlot(row.createdBefore) != null ? { createdBefore: optionalSlot(row.createdBefore) } : {}),
      ...(parseShard(row.shard) != null ? { shard: parseShard(row.shard) } : {}),
      ...(row.forceRefresh === true ? { forceRefresh: true } : {}),
      ...(row.resyncMarket === true ? { resyncMarket: true } : {}),
      ...cronFlow,
    };
  }
  if (row.type === "sync-asset" && typeof row.policyId === "string" && row.policyId) {
    const createdAfter = optionalSlot(row.createdAfter);
    const createdBefore = optionalSlot(row.createdBefore);
    if (createdAfter == null || createdBefore == null) return null;
    const items = parseSyncAssetItems((row as { items?: unknown }).items);
    if (items?.length) {
      return {
        type: "sync-asset",
        chain,
        runId: row.runId,
        policyId: row.policyId.toLowerCase(),
        createdAfter,
        createdBefore,
        items,
        ...(parseShard(row.shard) != null ? { shard: parseShard(row.shard) } : {}),
        ...(row.resyncMarket === true ? { resyncMarket: true } : {}),
        ...(row.blockHandoff === true ? { blockHandoff: true } : {}),
        ...(typeof row.finishEpoch === "number" && Number.isInteger(row.finishEpoch) && row.finishEpoch >= 1
          ? { finishEpoch: row.finishEpoch }
          : {}),
        ...gapFill,
        ...cronFlow,
      };
    }
    if (typeof row.unit !== "string" || !row.unit) return null;
    const match = parseSyncAssetMatchRef(row.match);
    if (!match) return null;
    const siblingMatch = parseSyncAssetMatchRef(row.siblingMatch);
    return {
      type: "sync-asset",
      chain,
      runId: row.runId,
      policyId: row.policyId.toLowerCase(),
      createdAfter,
      createdBefore,
      unit: row.unit.toLowerCase(),
      match,
      ...(siblingMatch ? { siblingMatch } : {}),
      ...(parseShard(row.shard) != null ? { shard: parseShard(row.shard) } : {}),
      ...(row.resyncMarket === true ? { resyncMarket: true } : {}),
      ...gapFill,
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
    const phase =
      row.phase === "native" || row.phase === "plutus" ? row.phase : undefined;
    const nativeOffset = parseOffset(row.nativeOffset);
    const plutusOffset = parseOffset(row.plutusOffset);
    const nativeHighWater = parseOffset(row.nativeHighWater);
    const plutusHighWater = parseOffset(row.plutusHighWater);
    const legacyOffset = parseOffset(row.offset) ?? parseOffset(row.page);
    return {
      type: "discover-mints",
      chain,
      runId: row.runId,
      ...(phase ? { phase } : {}),
      ...(nativeOffset != null ? { nativeOffset } : {}),
      ...(plutusOffset != null ? { plutusOffset } : {}),
      ...(nativeHighWater != null ? { nativeHighWater } : {}),
      ...(plutusHighWater != null ? { plutusHighWater } : {}),
      ...(legacyOffset != null && phase == null && nativeOffset == null ? { offset: legacyOffset } : {}),
      ...cronFlow,
    };
  }
  if (row.type === "scan-listing" && typeof row.address === "string" && row.address) {
    const createdAfter = optionalSlot(row.createdAfter);
    const createdBefore = optionalSlot(row.createdBefore);
    if (createdAfter == null || createdBefore == null) return null;
    const batchMatches = Array.isArray(row.matches)
      ? row.matches.map(parseSyncAssetMatchRef).filter((ref): ref is SyncAssetMatchRef => ref != null)
      : undefined;
    const match = parseSyncAssetMatchRef(row.match);
    if (!batchMatches?.length && !match) return null;
    const addressIndex = optionalSlot(row.addressIndex);
    const batchIndex = optionalSlot(row.batchIndex);
    return {
      type: "scan-listing",
      chain,
      runId: row.runId,
      address: row.address,
      createdAfter,
      createdBefore,
      ...(batchMatches?.length ? { matches: batchMatches } : { match: match! }),
      ...(batchIndex != null ? { batchIndex } : {}),
      ...(typeof row.policyId === "string" ? { policyId: row.policyId.toLowerCase() } : {}),
      ...(addressIndex != null ? { addressIndex } : {}),
      ...gapFill,
      ...cronFlow,
    };
  }
  if (row.type === "scan-sale" && typeof row.address === "string" && row.address) {
    const match = parseSyncAssetMatchRef(row.match);
    const createdAfter = optionalSlot(row.createdAfter);
    const createdBefore = optionalSlot(row.createdBefore);
    if (!match || createdAfter == null || createdBefore == null) return null;
    const addressIndex = optionalSlot(row.addressIndex);
    return {
      type: "scan-sale",
      chain,
      runId: row.runId,
      address: row.address,
      createdAfter,
      createdBefore,
      match,
      ...(typeof row.policyId === "string" ? { policyId: row.policyId.toLowerCase() } : {}),
      ...(addressIndex != null ? { addressIndex } : {}),
      ...gapFill,
      ...cronFlow,
    };
  }
  if (row.type === "scan-activity-tx" && typeof row.address === "string" && row.address) {
    const createdAfter = optionalSlot(row.createdAfter);
    const createdBefore = optionalSlot(row.createdBefore);
    if (typeof row.spendTx !== "string" || !row.spendTx || createdAfter == null || createdBefore == null) return null;
    const inputs = Array.isArray(row.inputs)
      ? row.inputs.map(parseSyncAssetMatchRef).filter((ref): ref is SyncAssetMatchRef => ref != null)
      : [];
    if (!inputs.length) return null;
    const addressIndex = optionalSlot(row.addressIndex);
    return {
      type: "scan-activity-tx",
      chain,
      runId: row.runId,
      address: row.address,
      createdAfter,
      createdBefore,
      spendTx: row.spendTx,
      inputs,
      ...(typeof row.policyId === "string" ? { policyId: row.policyId.toLowerCase() } : {}),
      ...(addressIndex != null ? { addressIndex } : {}),
      ...gapFill,
      ...cronFlow,
    };
  }
  if (typeof row.address !== "string" || !row.address) return null;
  const createdAfter = optionalSlot(row.createdAfter);
  const createdBefore = optionalSlot(row.createdBefore);
  if (row.type === "scan-listings") {
    return {
      type: "scan-listings",
      chain,
      runId: row.runId,
      address: row.address,
      ...(createdAfter != null ? { createdAfter } : {}),
      ...(createdBefore != null ? { createdBefore } : {}),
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
      ...(createdBefore != null ? { createdBefore } : {}),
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
  if (!databaseConfigured()) return { type: "skipped" };
  if (job.type === "chain-start") {
    return startChainPipeline(enqueue, job.chain, job.cronFlow);
  }
  if (job.type === "market-start") {
    return startMarketPipeline(enqueue, job.chain, job.cronFlow);
  }
  if (job.type === "discover-mints") {
    return discoverMints(job);
  }
  if (job.type === "discover-blocks") {
    return discoverBlocks(job, enqueue);
  }
  if (job.type === "finish-policy") {
    return finishPolicy(job);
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
    case "sync-asset":
      return syncAsset(cfg!, bfCfg, job, enqueue);
    case "sync-market-policy":
      return syncMarketPolicy(cfg!, bfCfg, job, enqueue);
    case "scan-listings":
      return runScanListings(cfg!, bfCfg, job, enqueue as Parameters<typeof runScanListings>[3]);
    case "scan-listing":
      return runScanListing(cfg!, bfCfg, job, enqueue as Parameters<typeof runScanListing>[3], kickMarketIfIdle);
    case "scan-sales":
      return runScanSales(cfg!, bfCfg, job, enqueue as Parameters<typeof runScanSales>[3]);
    case "scan-sale":
      return runScanSale(cfg!, bfCfg, job, enqueue as Parameters<typeof runScanSale>[3], kickMarketIfIdle);
    case "scan-activity":
      return runScanActivity(cfg!, bfCfg, job, enqueue as Parameters<typeof runScanActivity>[3], kickMarketIfIdle);
    case "scan-activity-tx":
      return runScanActivityTx(cfg!, bfCfg, job, enqueue as Parameters<typeof runScanActivityTx>[3], kickMarketIfIdle);
    case "rollup":
      return rollup(job);
    case "sync-retry-failures":
      return runSyncRetryFailures(job, enqueue);
    case "market-retry-failures":
      return runMarketRetryFailures(job, enqueue);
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
    }
  }
  let queued = 0;
  await detectPolicyStalls(chain, now);
  const leased = await countLeasedPolicyShards(chain, now);
  const failures = await fetchRetryableFailures(chain, "chain", POLICY_SHARD_COUNT + 1, {
    entityType: "asset",
  });
  const blocked = blockDiscoverBackpressured({
    retryableFailures: failures.length,
    leasedShards: leased,
    shardCap: POLICY_SHARD_COUNT,
  });
  const bucket = Math.floor(now / FILL_DELAY_MS);
  if (!blocked) {
    const point = await resolveBlockCursor(chain);
    await enqueueDiscoverBlocks(
      chain,
      runId,
      point.height,
      enqueue,
      cronFlow,
      `blocks:${chain}:${point.height}:${bucket}`,
    );
    queued += 1;
  }
  const readyShards = await policyShardsReady(chain, now);
  if (cronFlow && readyShards.length) {
    await enqueue(
      withCronFlow({ type: "sync-retry-failures", chain, runId }, cronFlow),
      { idempotencyKey: `chain-retry:${chain}:${bucket}` },
    );
    queued += 1;
  }
  const chainBusy = blocked || leased > 0;
  const chainDelay = fillerDelayMs(chainBusy);
  const chainBucket = Math.floor(now / chainDelay);
  await enqueue(
    withCronFlow({ type: "chain-start", chain }, cronFlow),
    {
      idempotencyKey: `chain-start:${chain}:${chainBusy ? "live" : "idle"}:${chainBucket + 1}`,
      delaySeconds: chainDelay / 1000,
    },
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
  const now = Date.now();
  const current = await fetchMarketRun(chain);
  // Heal before the capacity return so this same start can claim the freed venues.
  if (cronFlow) await detectMarketStalls(chain, addresses, now);
  if (cronFlow && (await isMarketIndexerAtCapacity(chain, addresses, now))) {
    const skipRunId = generationRunId(current, MARKET_QUEUE_GENERATION) ?? current?.runId;
    const bucket = Math.floor(now / FILL_DELAY_MS);
    await enqueue(
      withCronFlow({ type: "market-start", chain }, cronFlow),
      {
        idempotencyKey: `market-start:${chain}:${bucket + 1}`,
        delaySeconds: FILL_DELAY_MS / 1000,
      },
    );
    if (skipRunId) {
      await enqueue(
        withCronFlow({ type: "rollup", chain, runId: skipRunId }, cronFlow),
        { idempotencyKey: `rollup:${chain}:${Math.floor(now / 3_600_000)}` },
      );
    }
    return { type: "market-start", runId: skipRunId, queued: skipRunId ? 2 : 1 };
  }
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
    }
    await prepareMarketWork(chain, addresses, now);
  }
  let queued = 0;
  const stableTip = cronFlow ? await currentMarketStableTip() : 0;
  const markets = cronFlow ? await claimMarketWork(chain, addresses, stableTip, now) : [];
  for (const market of markets) {
    await enqueueMarket(chain, runId, market, enqueue, cronFlow);
    queued += 1;
  }
  if (cronFlow && !(await isMarketIndexerAtCapacity(chain, addresses, now))) {
    await enqueue(
      withCronFlow({ type: "market-retry-failures", chain, runId }, cronFlow),
      { idempotencyKey: `market-retry:${chain}:${Math.floor(now / FILL_DELAY_MS)}` },
    );
    queued += 1;
  }
  const marketBusy = markets.length > 0 || (await isMarketIndexerInProcess(chain, addresses, now));
  const marketDelay = fillerDelayMs(marketBusy);
  const marketBucket = Math.floor(now / marketDelay);
  await enqueue(
    withCronFlow({ type: "market-start", chain }, cronFlow),
    {
      idempotencyKey: `market-start:${chain}:${marketBusy ? "live" : "idle"}:${marketBucket + 1}`,
      delaySeconds: marketDelay / 1000,
    },
  );
  await enqueue(
    withCronFlow({ type: "rollup", chain, runId }, cronFlow),
    { idempotencyKey: `rollup:${chain}:${Math.floor(now / 3_600_000)}` },
  );
  return { type: "market-start", runId, queued: queued + 2 };
}

async function enqueueDiscoverBlocks(
  chain: ChainId,
  runId: string,
  fromHeight: number,
  enqueue: Enqueue,
  cronFlow: boolean | undefined,
  idempotencyKey: string,
): Promise<void> {
  await enqueue(
    withCronFlow({ type: "discover-blocks", chain, runId, fromHeight }, cronFlow),
    { idempotencyKey },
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

/** After a stream catches up, fill any free parallel slot from the stored cursors. */
async function kickMarketIfIdle(
  chain: ChainId,
  runId: string,
  enqueue: Enqueue,
  cronFlow?: boolean,
): Promise<number> {
  if (!cronFlow) return 0;
  const addresses = chain === "cardano" ? marketWatchAddresses() : [];
  if (!addresses.length) return 0;
  const now = Date.now();
  await prepareMarketWork(chain, addresses, now);
  await detectMarketStalls(chain, addresses, now);
  const markets = await claimMarketWork(chain, addresses, await currentMarketStableTip(), now);
  if (!markets.length) return 0;
  for (const market of markets) {
    await enqueueMarket(chain, runId, market, enqueue, cronFlow);
  }
  return markets.length;
}

async function currentMarketStableTip(): Promise<number> {
  const cfg = kupoConfig();
  if (!cfg) return 0;
  try {
    return marketStableTip(await kupoTipSlot(cfg));
  } catch (error) {
    console.warn(`[market] tip unavailable: ${error instanceof Error ? error.message : "unknown"}`);
    return 0;
  }
}

async function enqueueMarket(
  chain: ChainId,
  runId: string,
  step: { address: string; stream: "created" | "spent"; cursor: number },
  enqueue: Enqueue,
  cronFlow?: boolean,
): Promise<void> {
  if (step.stream === "created") {
    await enqueue(
      withCronFlow(
        { type: "scan-listings", chain, runId, address: step.address, createdAfter: step.cursor },
        cronFlow,
      ),
      { idempotencyKey: `list:${chain}:${step.address}:${step.cursor}` },
    );
    return;
  }
  await enqueue(
    withCronFlow(
      { type: "scan-sales", chain, runId, address: step.address, createdAfter: step.cursor },
      cronFlow,
    ),
    { idempotencyKey: `sale:${chain}:${step.address}:${step.cursor}` },
  );
}

async function ensureMarketRunForResync(chain: ChainId): Promise<string> {
  const current = await fetchMarketRun(chain);
  const bound = generationRunId(current, MARKET_QUEUE_GENERATION) ?? current?.runId;
  if (bound) return bound;
  const now = Date.now();
  const runId = `${chain}-resync-market-${now}`;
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
  return runId;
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
    const marketRunId = await ensureMarketRunForResync(chain);
    await enqueue(
      {
        type: "sync-market-policy",
        chain,
        runId: marketRunId,
        policyId,
      },
      { idempotencyKey: `mkt-pol:${chain}:${policyId}:${Date.now()}` },
    );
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
): Promise<IndexerJobResult> {
  return { type: "discover-mints", runId: job.runId, queued: 0 };
}

async function finishPolicy(
  job: Extract<IndexerJob, { type: "finish-policy" }>,
): Promise<IndexerJobResult> {
  const outcome = await finishPolicyEpoch(job.policyId, job.chain, job.epoch);
  return { type: "finish-policy", runId: job.runId, queued: outcome === "finished" ? 1 : 0 };
}

async function discoverBlocks(
  job: Extract<IndexerJob, { type: "discover-blocks" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchChainRun(chain);
  if (!sameRun(run, job.runId, "chain")) return { type: "discover-blocks", runId: job.runId, queued: 0 };
  const ogmios = ogmiosConfig();
  if (!ogmios) {
    console.warn("[indexer] OGMIOS_URL missing; block height unchanged");
    return { type: "discover-blocks", runId: job.runId, queued: 0 };
  }
  const stored = await resolveBlockCursor(chain);
  const leased = await countLeasedPolicyShards(chain);
  const failures = await fetchRetryableFailures(chain, "chain", POLICY_SHARD_COUNT + 1, { entityType: "asset" });
  const session = await connectChainSync(ogmios, stored);
  if (!("next" in session)) {
    if (session.reason === "error") throw new Error(session.message);
    console.warn(`[indexer] block discovery stopped: ${session.message}`);
    return { type: "discover-blocks", runId: job.runId, queued: 0 };
  }
  const started = Date.now();
  let walked;
  try {
    walked = await walkBlockDiscovery({
      stored,
      fromHeight: job.fromHeight,
      tipSlot: session.tip.slot,
      now: () => Date.now(),
      deadline: started + BLOCK_DISCOVER_BUDGET_MS,
      backpressured: blockDiscoverBackpressured({
        retryableFailures: failures.length,
        leasedShards: leased,
        shardCap: POLICY_SHARD_COUNT,
      }),
      pull: () => session.next(),
      handoff: (block, units) => handoffBlockMints(chain, job.runId, block, units, enqueue, job.cronFlow),
      commit: async (point) => (await commitBlockCursor(chain, point)).applied,
    });
  } finally {
    session.close();
  }
  if (job.cronFlow && walked.committed.length) {
    await bumpRun(job.runId, { scanned: walked.committed.length }, undefined, chain, "chain");
  }
  const nextHeight = walked.committed.at(-1)?.height ?? stored.height;
  if (shouldSelfChainBlockDiscovery(walked.stop, walked.committed.length)) {
    await enqueueDiscoverBlocks(
      chain,
      job.runId,
      nextHeight,
      enqueue,
      job.cronFlow,
      `blocks:${chain}:${nextHeight}:retry:${walked.committed.length}:${walked.stop}`,
    );
    return { type: "discover-blocks", runId: job.runId, scanned: walked.committed.length, queued: 1 };
  }
  if ((walked.stop === "parse" || walked.stop === "enqueue") && walked.committed.length === 0) {
    throw new Error(`block discovery ${walked.stop}`);
  }
  if (walked.stop !== "tip" && walked.stop !== "stale" && walked.stop !== "backpressure") {
    console.warn(`[indexer] block discovery stopped at ${stored.height}: ${walked.stop}`);
  }
  return {
    type: "discover-blocks",
    runId: job.runId,
    scanned: walked.committed.length,
    queued: 0,
    caughtUp: walked.stop === "tip",
  };
}

async function handoffBlockMints(
  chain: ChainId,
  runId: string,
  block: ChainBlock,
  units: MintUnit[],
  enqueue: Enqueue,
  cronFlow?: boolean,
): Promise<number> {
  if (!units.length) return 0;
  const existing = await fetchAssetMetas(units.map((unit) => unit.unit), chain);
  const needed = unitsNeedingSync(
    units,
    new Map(
      [...existing.entries()].map(([unit, meta]) => [
        unit,
        { complete: meta.complete, createdAtSlot: meta.createdAtSlot },
      ]),
    ),
    block.slot,
  );
  if (!needed.length) return 0;
  const policies = [...new Set(needed.map((unit) => unit.policyId))];
  await ensureCollections(policies.map((policyId) => ({ policyId, chain })));
  let queued = 0;
  for (const group of groupHandoffByPolicy(needed, SYNC_ASSET_BATCH_SIZE)) {
    const epoch = await notePolicyMintHandoff(group.policyId, chain);
    if (epoch == null) throw new Error(`policy epoch ${group.policyId}`);
    for (let index = 0; index < group.batches.length; index += 1) {
      const batch = group.batches[index]!;
      const last = index === group.batches.length - 1;
      await enqueue(
        withCronFlow(
          {
            type: "sync-asset",
            chain,
            runId,
            policyId: group.policyId,
            shard: policyShard(group.policyId),
            createdAfter: RETRY_SYNC_ASSET_WINDOW.createdAfter,
            createdBefore: RETRY_SYNC_ASSET_WINDOW.createdBefore,
            items: batch.map((unit) => ({ unit: unit.unit })),
            gapFill: true,
            blockHandoff: true,
            ...(last ? { finishEpoch: epoch } : {}),
          },
          cronFlow,
        ),
        { idempotencyKey: `asset:${chain}:${batch[0]!.unit}:${block.height}:${index}:${epoch}` },
      );
      queued += batch.length;
    }
  }
  return queued;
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
  await detectPolicyStalls(chain, now);
  const state = await readPolicyShard(chain, shard);
  if (state.currentPolicy) {
    const held = await fetchCollection(state.currentPolicy, chain);
    const tip = await kupoTipSlot(cfg);
    const resumeChain =
      held &&
        needsPolicySync(
        {
          assetsComplete: held.assetsComplete,
          policyLocked: held.policyLocked,
          catalogCursorSlot: held.catalogCursorSlot,
          syncStatus: held.syncStatus,
          catalogRetryableErrors: held.catalogRetryableErrors,
          catalogGapParked: held.catalogGapParked,
        },
        tip,
      );
    if (!resumeChain) {
      await finishPolicyShard(chain, shard, state.currentPolicy);
    } else {
      const heldCursor = held.catalogCursorSlot;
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
  }
  if (state.idleUntil > now) return { type: "refresh-policies", runId: job.runId, queued: 0 };
  const tip = await kupoTipSlot(cfg);
  let after = job.afterPolicyId ?? state.after ?? shardScanStart(shard);
  for (let pageNo = 0; pageNo < 8; pageNo += 1) {
    const page = await fetchCollectionsNeedingSync(after, POLICY_SEEK_PAGE, chain);
    const pick = pickPolicy(
      shard,
      page.map((collection) => ({
        policyId: collection.policyId,
        assetsComplete: collection.assetsComplete,
        policyLocked: collection.policyLocked,
        catalogCursorSlot: collection.catalogCursorSlot,
        syncStatus: collection.syncStatus,
        catalogRetryableErrors: collection.catalogRetryableErrors,
        catalogGapParked: collection.catalogGapParked,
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

type PolicyCatalogJob = {
  chain: ChainId;
  runId: string;
  policyId: string;
  shard: PolicyShard;
  resyncMarket?: boolean;
  cronFlow?: boolean;
};

function buildSyncAssetItems(units: string[], matches: KupoMatch[]): SyncAssetItem[] {
  const items: SyncAssetItem[] = [];
  for (const unit of units) {
    const match = findMatchForUnit(unit, matches);
    const sibling = match ? findCip68ReferenceMatch(unit, matches) : undefined;
    const quantity = match ? quantityFromMatch(unit, match) : undefined;
    items.push({
      unit,
      ...(match ? { match: syncAssetMatchRef(match) } : {}),
      ...(sibling ? { siblingMatch: syncAssetMatchRef(sibling) } : {}),
      ...(quantity ? { quantity } : {}),
    });
  }
  return items;
}

async function enqueueSyncAssets(
  ctx: PolicyCatalogJob & { createdAfter: number; createdBefore: number },
  items: SyncAssetItem[],
  enqueue: Enqueue,
  gapFill = false,
): Promise<number> {
  let queued = 0;
  for (let i = 0; i < items.length; i += SYNC_ASSET_BATCH_SIZE) {
    const batch = items.slice(i, i + SYNC_ASSET_BATCH_SIZE);
    const batchIndex = i / SYNC_ASSET_BATCH_SIZE;
    await enqueue(
      withCronFlow(
        {
          type: "sync-asset",
          chain: ctx.chain,
          runId: ctx.runId,
          policyId: ctx.policyId,
          shard: ctx.shard,
          createdAfter: ctx.createdAfter,
          createdBefore: ctx.createdBefore,
          items: batch,
          ...(gapFill ? { gapFill: true } : {}),
          ...(ctx.resyncMarket ? { resyncMarket: true } : {}),
        },
        ctx.cronFlow,
      ),
      {
        idempotencyKey: `asset:${ctx.chain}:${ctx.policyId}:${ctx.createdAfter}:${ctx.createdBefore}:${batchIndex}`,
      },
    );
    queued += 1;
  }
  return queued;
}

function isPermanentNoQuantityFailure(failure: { retryable: boolean; reason: string }): boolean {
  return !failure.retryable && failure.reason === "kupo_no_quantity";
}

async function filterPendingCatalogUnits(
  chain: ChainId,
  units: string[],
): Promise<string[]> {
  if (!units.length) return units;
  const failures = await fetchSyncFailuresByKeys(chain, "chain", "asset", units);
  return units.filter((unit) => {
    const failure = failures.get(unit.toLowerCase());
    if (!failure) return true;
    if (isPermanentNoQuantityFailure(failure)) return false;
    if (failure.retryable && failure.attempts >= SYNC_FAILURE_MAX_ATTEMPTS) return false;
    return true;
  });
}

async function policyCatalogStoredComplete(
  policyId: string,
  chain: ChainId,
  onChainAssetCount?: number,
): Promise<boolean> {
  const rows = await fetchPolicyAssetRows(policyId, chain);
  return policyStoredAssetsComplete(rows, onChainAssetCount);
}

async function parkPolicyWindow(
  bfCfg: BlockfrostConfig | null,
  ctx: PolicyCatalogJob,
  createdAfter: number,
  windowEnd: number,
  entityKey: string,
  message: string,
  resumePage: number,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const { chain, policyId, shard, runId } = ctx;
  await recordSyncFailure({
    chain,
    pipeline: "chain",
    entityType: "policy_window",
    entityKey,
    reason: "policy_window_parked",
    message,
    policyId,
    runId,
    window: { createdAfter, createdBefore: windowEnd },
    resumePage,
  });
  await setCatalogGapParked(policyId, chain, true);
  let queued = 0;
  if (bfCfg && resumePage <= 5) {
    try {
      const assets = await fetchBlockfrostPolicyAssets(bfCfg, policyId, resumePage);
      const units = assets.map((row) => row.unit);
      const metas = await fetchAssetMetas(units, chain);
      const pending = units.filter((unit) => !metas.get(unit)?.complete);
      if (pending.length) {
        queued += await enqueueSyncAssets(
          { ...ctx, createdAfter, createdBefore: windowEnd },
          pending.map((unit) => {
            const quantity = assets.find((row) => row.unit === unit)?.quantity;
            return { unit, ...(quantity ? { quantity } : {}) };
          }),
          enqueue,
          true,
        );
      }
    } catch (error) {
      console.warn(
        `[indexer] chain=${chain} parked blockfrost policy=${policyId.slice(0, 8)} page=${resumePage}`,
        error,
      );
    }
  }
  if (ctx.cronFlow) {
    await releasePolicyShardLease(chain, shard);
    await enqueuePolicySeek(chain, runId, shard, enqueue, `park:${policyId}`, undefined, ctx.cronFlow);
    queued += 1;
  }
  console.warn(
    `[indexer] chain=${chain} parkPolicyWindow policy=${policyId.slice(0, 8)} ${createdAfter}-${windowEnd} (cursor unchanged)`,
  );
  return { type: "sync-policy", runId, assets: 0, queued };
}

async function fanOutPolicyWindow(
  cfg: KupoConfig,
  ctx: PolicyCatalogJob,
  createdAfter: number,
  createdBefore: number,
  page: { matches: KupoMatch[]; etag?: string },
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const { chain, policyId } = ctx;
  const units = unitsFromMatches(page.matches, policyId);
  const metas = await fetchAssetMetas(units, chain);
  const pendingUnits = await filterPendingCatalogUnits(
    chain,
    units.filter((unit) => !metas.get(unit.toLowerCase())?.complete),
  );
  if (pendingUnits.length === 0) {
    return advancePolicyCatalog(cfg, ctx, createdAfter, createdBefore, page.etag, enqueue);
  }
  await refreshStoredCollection(cfg, policyId, chain, {
    catalogCursorSlot: createdAfter,
    catalogEtag: page.etag,
  });
  const items = buildSyncAssetItems(pendingUnits, page.matches);
  await beginCatalogAssetWindow(policyId, chain, {
    createdAfter,
    createdBefore,
    pending: items.length,
    ...(page.etag ? { etag: page.etag } : {}),
  });
  const queued = await enqueueSyncAssets({ ...ctx, createdAfter, createdBefore }, items, enqueue);
  return { type: "sync-policy", runId: ctx.runId, assets: 0, queued };
}

async function advancePolicyCatalog(
  cfg: KupoConfig,
  ctx: PolicyCatalogJob,
  createdAfter: number,
  createdBefore: number,
  etag: string | undefined,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const { chain, policyId, shard, runId } = ctx;
  const page = await fetchMatches(cfg, kupoPolicyPattern(policyId), {
    unspent: true,
    createdAfter: createdAfter || undefined,
    createdBefore,
  });
  const units = unitsFromMatches(page.matches, policyId);
  const latestMetas = await fetchAssetMetas(units, chain);
  const pendingLeft = await filterPendingCatalogUnits(
    chain,
    units.filter((unit) => !latestMetas.get(unit.toLowerCase())?.complete),
  );
  const windowEtag = etag ?? page.etag;
  if (pendingLeft.length > 0) {
    await clearCatalogAssetWindow(policyId, chain);
    return fanOutPolicyWindow(cfg, ctx, createdAfter, createdBefore, { matches: page.matches, etag: windowEtag }, enqueue);
  }
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(createdBefore, tip);
  if (!caughtUp) {
    await refreshStoredCollection(cfg, policyId, chain, {
      catalogCursorSlot: createdBefore,
      catalogEtag: windowEtag,
    });
    await enqueue(
      withCronFlow(
        {
          type: "sync-policy",
          chain,
          runId,
          policyId,
          shard,
          createdAfter: createdBefore,
          ...(ctx.resyncMarket ? { resyncMarket: true } : {}),
        },
        ctx.cronFlow,
      ),
      { idempotencyKey: `pol:${chain}:${policyId}:${createdBefore}` },
    );
    return { type: "sync-policy", runId, assets: 0, queued: 1 };
  }
  const retryableErrors = await countRetryableFailuresForPolicy(policyId, chain);
  const storedComplete = await policyCatalogStoredComplete(policyId, chain);
  await refreshStoredCollection(
    cfg,
    policyId,
    chain,
    {
      assetsComplete: retryableErrors === 0 && storedComplete,
      catalogEtag: windowEtag,
      catalogCursorSlot: createdBefore,
    },
    true,
  );
  if (retryableErrors === 0 && storedComplete) {
    await handoffPolicy(chain, runId, policyId, enqueue, {
      resyncMarket: ctx.resyncMarket,
      cronFlow: ctx.cronFlow,
    });
    return { type: "sync-policy", runId, assets: 0, queued: 1 };
  }
  return { type: "sync-policy", runId, assets: 0, queued: 0 };
}

async function recoverCatalogAssetWindow(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: Extract<IndexerJob, { type: "sync-policy" }>,
  ctx: PolicyCatalogJob,
  window: NonNullable<Awaited<ReturnType<typeof fetchCatalogWindow>>>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  void bfCfg;
  const page = await fetchMatches(cfg, kupoPolicyPattern(job.policyId), {
    unspent: true,
    createdAfter: window.createdAfter || undefined,
    createdBefore: window.createdBefore,
  });
  const units = unitsFromMatches(page.matches, job.policyId);
  const metas = await fetchAssetMetas(units, job.chain);
  const pendingUnits = await filterPendingCatalogUnits(
    job.chain,
    units.filter((unit) => !metas.get(unit.toLowerCase())?.complete),
  );
  if (pendingUnits.length === 0) {
    await clearCatalogAssetWindow(job.policyId, job.chain);
    return advancePolicyCatalog(
      cfg,
      ctx,
      window.createdAfter,
      window.createdBefore,
      window.etag ?? page.etag,
      enqueue,
    );
  }
  const items = buildSyncAssetItems(pendingUnits, page.matches);
  await beginCatalogAssetWindow(job.policyId, job.chain, {
    createdAfter: window.createdAfter,
    createdBefore: window.createdBefore,
    pending: items.length,
    ...(window.etag ?? page.etag ? { etag: window.etag ?? page.etag } : {}),
  });
  const queued = await enqueueSyncAssets(
    { ...ctx, createdAfter: window.createdAfter, createdBefore: window.createdBefore },
    items,
    enqueue,
  );
  return { type: "sync-policy", runId: job.runId, assets: 0, queued };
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
  const ctx: PolicyCatalogJob = {
    chain,
    runId: job.runId,
    policyId: job.policyId,
    shard,
    resyncMarket: job.resyncMarket,
    cronFlow: job.cronFlow,
  };
  await touchPolicyLease(chain, shard, job.policyId);
  const existing = await fetchCollection(job.policyId, chain);
  if (
    job.cronFlow &&
    !job.forceRefresh &&
    existing?.assetsComplete === true &&
    existing.policyLocked === true &&
    (existing.catalogRetryableErrors ?? 0) === 0
  ) {
    const lockedRetryable = await countRetryableFailuresForPolicy(job.policyId, chain);
    if (lockedRetryable === 0) {
      await handoffPolicy(chain, job.runId, job.policyId, enqueue, { cronFlow: job.cronFlow });
      return { type: "sync-policy", runId: job.runId, assets: 0, queued: 0 };
    }
  }
  if (existing?.syncStatus === "queued") {
    await markCollectionSyncProcessing(job.policyId, chain);
  }
  const openWindow = await fetchCatalogWindow(job.policyId, chain);
  if (openWindow && openWindow.pending > 0) {
    return recoverCatalogAssetWindow(cfg, bfCfg, job, ctx, openWindow, enqueue);
  }
  const createdAfter = job.createdAfter ?? existing?.catalogCursorSlot ?? 0;
  const windowEnd = job.createdBefore ?? createdAfter + POLICY_SLOT_WINDOW;
  const etag = job.forceRefresh ? undefined : createdAfter === 0 ? existing?.catalogEtag : undefined;
  let page: Awaited<ReturnType<typeof fetchMatches>>;
  try {
    page = await fetchMatches(
      cfg,
      kupoPolicyPattern(job.policyId),
      {
        unspent: true,
        createdAfter: createdAfter || undefined,
        createdBefore: windowEnd,
      },
      etag,
    );
  } catch (error) {
    const narrower = isRetryableKupoError(error) ? narrowSlotWindow(createdAfter, windowEnd) : null;
    if (narrower) {
      const [from, to] = narrower;
      await resolveSyncFailure(chain, "chain", "policy_window", policyWindowEntityKey(job.policyId, createdAfter, windowEnd), job.policyId);
      await enqueue(
        withCronFlow(
          {
            type: "sync-policy",
            chain,
            runId: job.runId,
            policyId: job.policyId,
            shard,
            createdAfter: from,
            createdBefore: to,
            ...(job.resyncMarket ? { resyncMarket: true } : {}),
          },
          job.cronFlow,
        ),
        { idempotencyKey: `pol:${chain}:${job.policyId}:${from}:${to}` },
      );
      return { type: "sync-policy", runId: job.runId, assets: 0, queued: 1 };
    }
    const entityKey = policyWindowEntityKey(job.policyId, createdAfter, windowEnd);
    const prior = await fetchSyncFailuresByKeys(chain, "chain", "policy_window", [entityKey]);
    const priorRow = prior.get(entityKey.toLowerCase());
    const priorAttempts = priorRow?.attempts ?? 0;
    const classified = classifySyncError(error);
    if (isRetryableKupoError(error) && (priorAttempts + 1 >= SYNC_FAILURE_MAX_ATTEMPTS || priorRow?.reason === "policy_window_parked")) {
      return parkPolicyWindow(
        bfCfg,
        ctx,
        createdAfter,
        windowEnd,
        entityKey,
        classified.message,
        (priorRow?.resumePage ?? 0) + 1,
        enqueue,
      );
    }
    const reason =
      classified.reason === "kupo_request_failed" ||
      classified.reason === "unknown_kupo_failure" ||
      classified.reason === "persist_failed"
        ? "policy_window_fetch_failed"
        : classified.reason;
    const { pipelineHint } = syncErrorHint(reason);
    await recordSyncFailure({
      chain,
      pipeline: "chain",
      entityType: "policy_window",
      entityKey,
      reason,
      message: classified.message,
      policyId: job.policyId,
      runId: job.runId,
      window: { createdAfter, createdBefore: windowEnd },
      pipelineHint,
    });
    return { type: "sync-policy", runId: job.runId, assets: 0, queued: 0 };
  }
  if (page.notModified) {
    const retryableErrors = await countRetryableFailuresForPolicy(job.policyId, chain);
    const storedComplete = await policyCatalogStoredComplete(job.policyId, chain);
    if (existing?.assetsComplete === true && storedComplete) {
      const tip = await kupoTipSlot(cfg);
      await refreshStoredCollection(
        cfg,
        job.policyId,
        chain,
        {
          assetsComplete: retryableErrors === 0,
          catalogEtag: page.etag,
          catalogCursorSlot: tip,
        },
        true,
      );
      if (retryableErrors === 0) {
        await handoffPolicy(chain, job.runId, job.policyId, enqueue, {
          resyncMarket: job.resyncMarket,
          cronFlow: job.cronFlow,
        });
        return { type: "sync-policy", runId: job.runId, assets: 0, queued: 1 };
      }
      return { type: "sync-policy", runId: job.runId, assets: 0, queued: 0 };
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
  return fanOutPolicyWindow(cfg, ctx, createdAfter, windowEnd, page, enqueue);
}

type ResolvedSyncAssetMatch = {
  match: KupoMatch;
  sibling?: KupoMatch;
  quantity?: string;
  createdAtSlot?: number;
};

async function resolveSyncAssetMatch(
  cfg: KupoConfig,
  unit: string,
  item: SyncAssetItem,
  window?: { createdAfter: number; createdBefore: number },
): Promise<ResolvedSyncAssetMatch | null> {
  if (item.match) {
    const match = kupoMatchFromSyncRef(item.match);
    const sibling = item.siblingMatch ? kupoMatchFromSyncRef(item.siblingMatch) : undefined;
    return {
      match,
      ...(sibling ? { sibling } : {}),
      quantity: item.quantity ?? quantityFromMatch(unit, match),
      ...(item.match.slot != null ? { createdAtSlot: item.match.slot } : {}),
    };
  }
  const page = await fetchMatches(cfg, kupoAssetKey(unit), {
    unspent: true,
    ...(window
      ? {
          createdAfter: window.createdAfter || undefined,
          createdBefore: window.createdBefore,
        }
      : {}),
  });
  const match = findMatchForUnit(unit, page.matches);
  if (!match) return null;
  const sibling = findCip68ReferenceMatch(unit, page.matches);
  return {
    match,
    ...(sibling ? { sibling } : {}),
    quantity: item.quantity ?? quantityFromMatch(unit, match),
    ...(match.created_at?.slot_no != null ? { createdAtSlot: match.created_at.slot_no } : {}),
  };
}

type SyncAssetOutcome = { written: number; failed: boolean };

async function syncOneAsset(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: Extract<IndexerJob, { type: "sync-asset" }>,
  item: SyncAssetItem,
  cache: Map<string, string | null>,
): Promise<SyncAssetOutcome> {
  const chain = job.chain;
  const unit = item.unit.toLowerCase();
  const parts = splitCardanoUnit(unit);
  const window = { createdAfter: job.createdAfter, createdBefore: job.createdBefore };
  const failureBase = {
    chain,
    pipeline: "chain" as const,
    entityType: "asset" as const,
    entityKey: unit,
    policyId: job.policyId,
    runId: job.runId,
    window,
  };
  try {
    const existingMeta = (await fetchAssetMetas([unit], chain)).get(unit);
    const quantity = item.quantity;
    if (existingMeta?.complete && !job.blockHandoff) {
      if (quantity && existingMeta.quantity !== quantity) {
        await persistAssetMeta(unit, {
          quantity,
          chain,
          policyId: job.policyId,
          assetName: parts.assetName,
        });
        await resolveSyncFailure(chain, "chain", "asset", unit, job.policyId);
        return { written: 1, failed: false };
      }
      await resolveSyncFailure(chain, "chain", "asset", unit, job.policyId);
      return { written: 0, failed: false };
    }
    const resolved = await resolveSyncAssetMatch(cfg, unit, item, {
      createdAfter: job.createdAfter,
      createdBefore: job.createdBefore,
    });
    if (!resolved) {
      const { pipelineHint } = syncErrorHint("kupo_no_quantity");
      await recordSyncFailure({
        ...failureBase,
        reason: "kupo_no_quantity",
        retryable: false,
        message: "No unspent Kupo match for unit",
        pipelineHint,
      });
      let meta = {};
      let koiosHit = false;
      if (needsAssetMetadata(meta)) {
        const koios = await fetchKoiosMetadata([unit]);
        const lookedUp = koios.get(unit);
        if (lookedUp) {
          koiosHit = true;
          meta = preferMetadata(meta, lookedUp.meta);
        }
      }
      await persistAssetMeta(unit, {
        ...meta,
        chain,
        policyId: job.policyId,
        assetName: parts.assetName,
        ...(quantity ?? existingMeta?.quantity ? { quantity: quantity ?? existingMeta?.quantity } : {}),
        complete: assetDocComplete(meta) || koiosHit,
      });
      return { written: 1, failed: false };
    }
    const { match, sibling, quantity: resolvedQty, createdAtSlot } = resolved;
    const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
    let meta = metadataFromKupoDatum(datum);
    if (sibling) {
      const siblingDatum = await resolveMatchDatum(cfg, sibling, cache, bfCfg);
      meta = preferMetadata(meta, metadataFromKupoDatum(siblingDatum));
    }
    let koiosHit = false;
    if (needsAssetMetadata(meta)) {
      const koios = await fetchKoiosMetadata([unit]);
      const lookedUp = koios.get(unit);
      if (lookedUp) {
        koiosHit = true;
        meta = preferMetadata(meta, lookedUp.meta);
      }
    }
    await persistAssetMeta(unit, {
      ...meta,
      chain,
      policyId: job.policyId,
      assetName: parts.assetName,
      ...(resolvedQty ? { quantity: resolvedQty } : {}),
      complete: assetDocComplete(meta) || koiosHit,
      ...(createdAtSlot != null ? { createdAtSlot } : {}),
    });
    await resolveSyncFailure(chain, "chain", "asset", unit, job.policyId);
    return { written: 1, failed: false };
  } catch (error) {
    const classified = classifySyncError(error);
    await recordSyncFailure({
      ...failureBase,
      reason: classified.reason,
      retryable: classified.retryable,
      message: classified.message,
    });
    return { written: 0, failed: true };
  }
}

async function syncAsset(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: Extract<IndexerJob, { type: "sync-asset" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchChainRun(chain);
  if (!sameRun(run, job.runId, "chain")) return { type: "sync-asset", runId: job.runId };
  const shard = job.shard ?? policyShard(job.policyId);
  if (!job.blockHandoff) await touchPolicyLease(chain, shard, job.policyId);
  const ctx: PolicyCatalogJob = {
    chain,
    runId: job.runId,
    policyId: job.policyId,
    shard,
    resyncMarket: job.resyncMarket,
    cronFlow: job.cronFlow,
  };
  const items: SyncAssetItem[] =
    job.items ??
    (job.unit && job.match
      ? [{ unit: job.unit, match: job.match, ...(job.siblingMatch ? { siblingMatch: job.siblingMatch } : {}) }]
      : []);
  if (!items.length) return { type: "sync-asset", runId: job.runId, assets: 0, queued: 0 };
  const cache = new Map<string, string | null>();
  let written = 0;
  let failed = 0;
  const outcomes: SyncAssetOutcome[] = [];
  for (let i = 0; i < items.length; i += SYNC_ASSET_CONCURRENCY) {
    const batch = items.slice(i, i + SYNC_ASSET_CONCURRENCY);
    const batchOutcomes = await Promise.all(batch.map((item) => syncOneAsset(cfg, bfCfg, job, item, cache)));
    outcomes.push(...batchOutcomes);
    for (const outcome of batchOutcomes) {
      written += outcome.written;
      if (outcome.failed) failed += 1;
    }
  }
  if (written > 0 && job.cronFlow) {
    await bumpRun(job.runId, { assets: written }, undefined, chain, "chain");
  }
  let finishEpoch = job.finishEpoch;
  if (finishEpoch == null && job.gapFill && failed === 0) {
    const collection = await fetchCollection(job.policyId, chain);
    if (
      collection?.catalogEpoch != null &&
      collection.catalogEpoch >= 1 &&
      collection.syncStatus == null
    ) {
      finishEpoch = collection.catalogEpoch;
    }
  }
  if (finishEpoch != null && failed === 0) {
    await enqueue(
      withCronFlow(
        {
          type: "finish-policy",
          chain,
          runId: job.runId,
          policyId: job.policyId,
          epoch: finishEpoch,
        },
        job.cronFlow,
      ),
      { idempotencyKey: `finish:${chain}:${job.policyId}:${finishEpoch}:${Date.now()}` },
    );
  }
  let advanceQueued = 0;
  if (!job.gapFill) {
    for (const outcome of outcomes) {
      if (outcome.failed) continue;
      const { remaining, window } = await finishCatalogAssetUnit(job.policyId, chain);
      if (remaining === 0 && window) {
        await advancePolicyCatalog(
          cfg,
          ctx,
          window.createdAfter,
          window.createdBefore,
          window.etag,
          enqueue,
        );
        advanceQueued = 1;
        break;
      }
    }
  }
  return { type: "sync-asset", runId: job.runId, assets: written, queued: advanceQueued };
}

async function enqueueChainRetryFailures(
  chain: ChainId,
  runId: string,
  readyShards: PolicyShard[],
  enqueue: Enqueue,
  cronFlow?: boolean,
): Promise<number> {
  const perShardCap = Math.max(1, Math.ceil(CHAIN_RETRY_FAILURES_CAP / readyShards.length));
  let queued = 0;
  for (const shard of readyShards) {
    const failures = await fetchRetryableFailures(chain, "chain", perShardCap, {
      entityType: "asset",
      policyShard: shard,
    });
    for (const failure of failures) {
      if (!failure.policyId) continue;
      const window = failure.window ?? RETRY_SYNC_ASSET_WINDOW;
      await enqueue(
        withCronFlow(
          {
            type: "sync-asset",
            chain,
            runId,
            policyId: failure.policyId,
            shard: policyShard(failure.policyId),
            createdAfter: window.createdAfter,
            createdBefore: window.createdBefore,
            items: [{ unit: failure.entityKey }],
            gapFill: true,
          },
          cronFlow,
        ),
        {
          idempotencyKey: `asset-retry:${chain}:${failure.entityKey}:${failure.lastFailedAt}:${failure.attempts}`,
        },
      );
      queued += 1;
    }
    const windowFailures = await fetchRetryableFailures(chain, "chain", 1, {
      entityType: "policy_window",
      policyShard: shard,
    });
    for (const failure of windowFailures) {
      if (!failure.policyId || !failure.window) continue;
      await enqueue(
        withCronFlow(
          {
            type: "sync-policy",
            chain,
            runId,
            policyId: failure.policyId,
            shard: policyShard(failure.policyId),
            createdAfter: failure.window.createdAfter,
            createdBefore: failure.window.createdBefore,
          },
          cronFlow,
        ),
        {
          idempotencyKey: `pol-retry:${chain}:${failure.entityKey}:${failure.lastFailedAt}:${failure.attempts}`,
        },
      );
      queued += 1;
    }
  }
  return queued;
}

async function runSyncRetryFailures(
  job: Extract<IndexerJob, { type: "sync-retry-failures" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  if (!job.cronFlow) return { type: "sync-retry-failures", runId: job.runId, queued: 0 };
  const chain = job.chain;
  const run = await fetchChainRun(chain);
  if (!sameRun(run, job.runId, "chain")) return { type: "sync-retry-failures", runId: job.runId };
  const now = Date.now();
  const readyShards = await policyShardsReady(chain, now);
  if (!readyShards.length) {
    return { type: "sync-retry-failures", runId: job.runId, queued: 0 };
  }
  const queued = await enqueueChainRetryFailures(chain, job.runId, readyShards, enqueue, job.cronFlow);
  return { type: "sync-retry-failures", runId: job.runId, queued };
}

async function inProgressMarketVenues(
  chain: ChainId,
  addresses: string[],
  now: number,
): Promise<string[]> {
  const map = await readDiscoverAddresses(chain);
  return addresses.filter((address) => {
    const row = map[address];
    if (!row) return false;
    if (row.marketWindow && row.marketWindow.pending > 0) return true;
    return row.marketLeaseUntil > now;
  });
}

async function runMarketRetryFailures(
  job: Extract<IndexerJob, { type: "market-retry-failures" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  if (!job.cronFlow) return { type: "market-retry-failures", runId: job.runId, queued: 0 };
  const chain = job.chain;
  const run = await fetchMarketRun(chain);
  if (!sameRun(run, job.runId, "market")) return { type: "market-retry-failures", runId: job.runId };
  const addresses = chain === "cardano" ? marketWatchAddresses() : [];
  if (!addresses.length) return { type: "market-retry-failures", runId: job.runId, queued: 0 };
  const now = Date.now();
  if (await isMarketIndexerAtCapacity(chain, addresses, now)) {
    return { type: "market-retry-failures", runId: job.runId, queued: 0 };
  }
  const { MARKET_RETRY_FAILURES_CAP } = await import("./sync-errors.ts");
  const venues = await inProgressMarketVenues(chain, addresses, now);
  const failures = await fetchRetryableFailures(chain, "market", MARKET_RETRY_FAILURES_CAP, {
    venueAddresses: venues.length ? venues : undefined,
    resumeFirst: venues.length > 0,
  });
  let queued = 0;
  for (const failure of failures) {
    const window = failure.window ?? { createdAfter: 1, createdBefore: 1 + MARKET_SLOT_WINDOW };
    const venue = failure.venueAddress;
    if (!venue) continue;
    if (
      (failure.entityType === "listing" || failure.entityType === "offer") &&
      failure.matchRef
    ) {
      await enqueue(
        withCronFlow(
          {
            type: "scan-listing",
            chain,
            runId: job.runId,
            address: venue,
            createdAfter: window.createdAfter,
            createdBefore: window.createdBefore,
            match: failure.matchRef,
            gapFill: true,
            ...(failure.policyId ? { policyId: failure.policyId } : {}),
          },
          job.cronFlow,
        ),
        {
          idempotencyKey: `${failure.entityType}-retry:${chain}:${failure.entityKey}:${failure.lastFailedAt}:${failure.attempts}`,
        },
      );
      queued += 1;
    } else if (failure.entityType === "sale" && failure.matchRef) {
      await enqueue(
        withCronFlow(
          {
            type: "scan-sale",
            chain,
            runId: job.runId,
            address: venue,
            createdAfter: window.createdAfter,
            createdBefore: window.createdBefore,
            match: failure.matchRef,
            gapFill: true,
            ...(failure.policyId ? { policyId: failure.policyId } : {}),
          },
          job.cronFlow,
        ),
        { idempotencyKey: `sale-retry:${chain}:${failure.entityKey}:${failure.lastFailedAt}:${failure.attempts}` },
      );
      queued += 1;
    } else if (
      failure.entityType === "activity_tx" &&
      failure.spendTx &&
      failure.matchRefs?.length
    ) {
      await enqueue(
        withCronFlow(
          {
            type: "scan-activity-tx",
            chain,
            runId: job.runId,
            address: venue,
            createdAfter: window.createdAfter,
            createdBefore: window.createdBefore,
            spendTx: failure.spendTx,
            inputs: failure.matchRefs.filter((ref): ref is SyncAssetMatchRef => ref != null),
            gapFill: true,
            ...(failure.policyId ? { policyId: failure.policyId } : {}),
          },
          job.cronFlow,
        ),
        { idempotencyKey: `activity-retry:${chain}:${failure.entityKey}:${failure.lastFailedAt}:${failure.attempts}` },
      );
      queued += 1;
    }
  }
  return { type: "market-retry-failures", runId: job.runId, queued };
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
      const { deleteStaleListingsIfAbsent } = await import("./market-listings.ts");
      await deleteStaleListingsIfAbsent(cfg, staleListings, chain);
    }
    const staleOffers = (await fetchOffersWithOtherRunId(runId, 400, chain)).filter(
      (offer) => offer.policyId === policyId,
    );
    if (staleOffers.length) {
      const { deleteStaleOffersIfAbsent } = await import("./market-offers.ts");
      await deleteStaleOffersIfAbsent(cfg, staleOffers, chain);
    }
  }
  const [floor, offers, volumeLovelace] = await Promise.all([
    fetchFloorListing(policyId, chain),
    fetchOffersByPolicy(policyId, 1_000, chain),
    sumCollectionVolume(policyId, chain),
  ]);
  await persistCollectionDerived(
    policyId,
    {
      floorLovelace: floor?.priceLovelace,
      bestBidLovelace: bestBidLovelace(offers),
      volumeLovelace,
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
  const existing = await fetchCollection(policyId, chain);
  if (existing?.syncStatus === "queued") {
    await markCollectionSyncProcessing(policyId, chain);
  }
  const addresses = marketWatchAddresses();
  const addressIndex = job.addressIndex ?? 0;
  const kind = job.kind ?? "listings";
  const cursor = job.cursor ?? 1;
  if (addressIndex >= addresses.length) {
    await finalizePolicyMarketSync(cfg, chain, policyId, job.runId, job.cronFlow);
    return { type: "sync-market-policy", runId: job.runId, queued: 0 };
  }
  const address = addresses[addressIndex]!;

  if (kind === "listings") {
    return runSyncMarketPolicyListings(cfg, job, address, cursor, enqueue as Parameters<typeof runSyncMarketPolicyListings>[4]);
  }
  if (kind === "sales") {
    return runSyncMarketPolicySales(cfg, bfCfg, job, address, cursor, enqueue as Parameters<typeof runSyncMarketPolicySales>[5]);
  }
  return runSyncMarketPolicyActivity(cfg, bfCfg, job, address, cursor, enqueue as Parameters<typeof runSyncMarketPolicyActivity>[5]);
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
        ...(rows.length === 0 && extra.assetsComplete
          ? { assetCount: 0, onChainAssetCount: 0, nftCount: 0 }
          : {}),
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
      nftCount: countCatalogNfts(
        rows.map((row) => ({ assetName: row.assetName, quantity: row.quantity })),
      ),
      metadataStandard: collectionStandardFromUnits(units),
      ...(policyLocked != null ? { policyLocked } : {}),
      ...(title && title !== existing.title ? { title } : {}),
      ...(media ?? {}),
    },
    chain,
  );
}

async function writeHome(chain: ChainId): Promise<void> {
  await refreshHomeForChain(chain);
}

async function rollup(job: Extract<IndexerJob, { type: "rollup" }>): Promise<IndexerJobResult> {
  if (!job.cronFlow) return { type: "rollup", runId: job.runId };
  const chain = job.chain;
  const run = await fetchMarketRun(chain);
  if (!sameRun(run, job.runId, "market")) return { type: "rollup", runId: job.runId };
  const [listings, offers, sales, home, stamps] = await Promise.all([
    countDocs("listings", chain),
    countDocs("offers", chain),
    countDocs("sales", chain),
    fetchHome(),
    fetchMarketActivityStamps(chain),
  ]);
  if (
    home &&
    home.listingCount === listings &&
    home.offerCount === offers &&
    (home.saleCount ?? -1) === sales &&
    home.maxListedAtMs === stamps.listed &&
    home.maxSoldAtMs === stamps.sold
  ) {
    return {
      type: "rollup",
      runId: job.runId,
      listings,
      offers,
      sales,
      offerTvlLovelace: home.offerTvlLovelace,
      volume24hLovelace: home.volume24hLovelace,
    };
  }
  await writeHome(chain);
  const refreshed = await fetchHome();
  return {
    type: "rollup",
    runId: job.runId,
    listings,
    offers: refreshed?.offerCount ?? offers,
    sales,
    offerTvlLovelace: refreshed?.offerTvlLovelace,
    volume24hLovelace: refreshed?.volume24hLovelace,
  };
}

