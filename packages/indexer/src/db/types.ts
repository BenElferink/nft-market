import type {
  ChainId,
  CollectionRecord,
  IndexSyncFailure,
  Listing,
  MarketEvent,
  Offer,
  Sale,
  SyncEntityType,
} from "@aggro/types";
import {
  catalogLocalId,
  parseCatalogDocId,
  resolveChain,
  SERVICE_STAKE_KEY,
} from "@aggro/types";
import type { AssetMetadata } from "../metadata.ts";
import type { BlockPoint } from "../block-discover.ts";
import { sellerStakeOf } from "../stake.ts";
import type { RankedCollection } from "../top-sold.ts";
import {
  POLICY_SHARD_COUNT,
  type PolicyShard,
} from "../schedule.ts";

export type { BlockPoint };

export type MediaRecord = {
  contentType: string;
  bytes?: Uint8Array;
};

export type IndexCursor = {
  addressTx: Record<string, { page: number; lastHash: string; done?: boolean }>;
  salesSlot?: number;
  activityByAddress?: Record<string, number>;
};

export type IndexRunPhase = "catalog" | "listings" | "sales" | "rollup" | "done";

export type IndexRun = {
  runId: string;
  chain: ChainId;
  phase: IndexRunPhase;
  catalogPending: number;
  listingPending: number;
  salesPending: number;
  scanPending?: number;
  historicPending?: number;
  scanned: number;
  listings: number;
  offers: number;
  sales: number;
  assets: number;
  metaFetched?: number;
  historicTxs?: number;
  startedAt: number;
  updatedAt: number;
  queueGeneration?: string;
  blockHeight?: number;
  blockSlot?: number;
  blockHash?: string;
};

export type IndexPipeline = "chain" | "market" | "legacy";

export type ListingDoc = Listing & {
  runId: string;
  unit: string;
  needsMeta: boolean;
  priceNum: number;
  listedAtMs: number;
  sellerStake?: string;
};

export type OfferDoc = Offer & {
  runId: string;
  unit: string;
};

export type SaleDoc = Sale & {
  unit: string;
  soldAtMs: number;
};

export type AssetMetaDoc = AssetMetadata & {
  unit: string;
  chain?: ChainId;
  policyId?: string;
  assetName?: string;
  quantity?: string;
  decimals?: number;
  complete?: boolean;
  fetchedAt: number;
  createdAtSlot?: number;
};

export type HomeWindows<T> = { 1: T; 7: T; 30: T; 90: T };

export type HomeStats = {
  offerCount: number;
  collectionBidCount: number;
  listingCount: number;
  saleCount?: number;
  collectionCount: number;
  offerTvlLovelace: string;
  volume24hLovelace: string;
  topSold: HomeWindows<Sale[]>;
  topCollections: HomeWindows<RankedCollection[]>;
  updatedAt: number;
  maxListedAtMs?: number;
  maxSoldAtMs?: number;
};

export type HomeRollup = HomeStats & {
  listings?: Listing[];
  offers?: Offer[];
  sales?: Sale[];
  collections?: CollectionRecord[];
};

export type CatalogWindowState = {
  createdAfter: number;
  createdBefore: number;
  pending: number;
  etag?: string;
};

export type MarketEventDoc = MarketEvent & { atMs: number };

export type TimestampBackfillStats = {
  scanned: number;
  updated: number;
  skipped: number;
};

export type PolicyAssetRow = {
  assetName: string;
  name?: string;
  unit?: string;
  image?: string;
  quantity?: string;
  createdAtSlot?: number;
  fetchedAt?: number;
  complete?: boolean;
};

export type PolicyStallReport = {
  released: number;
  orphaned: number;
};

export type PolicyShardState = {
  after?: string;
  leaseUntil: number;
  idleUntil: number;
  currentPolicy?: string;
};

export type MintDiscoverPhase = "native" | "plutus";

export type MintDiscoverState = {
  phase: MintDiscoverPhase;
  nativeOffset: number;
  plutusOffset: number;
  nativeHighWater?: number;
  plutusHighWater?: number;
};

export function emptyIndexCursor(): IndexCursor {
  return { addressTx: {} };
}

export function jsonClone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

function numPrice(lovelace: string): number {
  const n = Number(lovelace);
  return Number.isFinite(n) ? n : 0;
}

export function listedAtFromDoc(
  data: Pick<ListingDoc, "listedAt" | "listedAtMs">,
): string | undefined {
  if (data.listedAt) return data.listedAt;
  if (Number.isFinite(data.listedAtMs)) return new Date(data.listedAtMs).toISOString();
  return undefined;
}

export function soldAtFromDoc(data: Pick<SaleDoc, "soldAt" | "soldAtMs">): string | undefined {
  if (data.soldAt) return data.soldAt;
  if (Number.isFinite(data.soldAtMs)) return new Date(data.soldAtMs).toISOString();
  return undefined;
}

export function listingDocFrom(listing: Listing, runId: string, needsMeta: boolean): ListingDoc {
  const listedAt = listing.listedAt?.trim();
  const parsedMs = listedAt ? Date.parse(listedAt) : NaN;
  const normalizedMs = Number.isFinite(parsedMs) ? parsedMs : Date.now();
  const chain = resolveChain(listing.chain);
  const stake = chain === "cardano" ? sellerStakeOf(listing.seller) : undefined;
  return jsonClone({
    ...listing,
    chain,
    runId,
    unit: listing.asset.unit,
    needsMeta,
    priceNum: numPrice(listing.priceLovelace),
    listedAtMs: normalizedMs,
    ...(listedAt && Number.isFinite(parsedMs) ? { listedAt } : {}),
    ...(stake ? { sellerStake: stake } : {}),
  });
}

export function listingFromDoc(data: ListingDoc): Listing {
  const {
    runId: _runId,
    unit: _unit,
    needsMeta: _needsMeta,
    priceNum: _priceNum,
    listedAtMs: _listedAtMs,
    sellerStake: _sellerStake,
    ...listing
  } = data;
  const listedAt = listedAtFromDoc(data);
  if (listedAt) listing.listedAt = listedAt;
  return listing;
}

export function offerDocFrom(offer: Offer, runId: string): OfferDoc {
  return jsonClone({
    ...offer,
    chain: resolveChain(offer.chain),
    runId,
    unit: offer.kind === "asset" && offer.assetName ? `${offer.policyId}${offer.assetName}` : "",
  });
}

export function offerFromDoc(data: OfferDoc): Offer {
  const { runId: _runId, unit: _unit, ...offer } = data;
  return offer;
}

export function saleDocFrom(sale: Sale): SaleDoc {
  const soldAtMs = Date.parse(sale.soldAt);
  const normalizedMs = Number.isFinite(soldAtMs) ? soldAtMs : Date.now();
  const soldAt = sale.soldAt && Number.isFinite(soldAtMs) ? sale.soldAt : new Date(normalizedMs).toISOString();
  return jsonClone({
    ...sale,
    soldAt,
    chain: resolveChain(sale.chain),
    unit: sale.asset.unit,
    soldAtMs: normalizedMs,
  });
}

export function saleFromDoc(data: SaleDoc): Sale {
  const { unit: _unit, soldAtMs: _soldAtMs, ...sale } = data;
  const soldAt = soldAtFromDoc(data);
  if (soldAt) sale.soldAt = soldAt;
  return sale;
}

export function marketEventDocFrom(event: MarketEvent): MarketEventDoc {
  const atMs = Date.parse(event.at);
  return jsonClone({
    ...event,
    chain: resolveChain(event.chain),
    atMs: Number.isFinite(atMs) ? atMs : Date.now(),
  });
}

export function marketEventFromDoc(data: MarketEventDoc): MarketEvent {
  const { atMs: _atMs, ...event } = data;
  return event;
}

export function stripHomeArrays(home: HomeRollup): HomeStats {
  const { listings, offers: _offers, sales: _sales, collections, ...stats } = home;
  return {
    ...stats,
    listingCount: stats.listingCount ?? listings?.length ?? 0,
    collectionCount: stats.collectionCount ?? collections?.length ?? 0,
  };
}

export function collectionFromData(
  id: string,
  data: Partial<CollectionRecord> | undefined,
): CollectionRecord {
  const parsed = parseCatalogDocId(data?.policyId || id);
  return {
    policyId: catalogLocalId(data?.policyId || id),
    chain: resolveChain(data?.chain ?? parsed.chain),
    title: data?.title ?? "",
    description: data?.description ?? "",
    logo: data?.logo ?? "",
    banner: data?.banner ?? "",
    socials: data?.socials ?? {},
    ownerAddress: data?.ownerAddress ?? "",
    ownerStakeKey: data?.ownerStakeKey ?? sellerStakeOf(data?.ownerAddress) ?? SERVICE_STAKE_KEY,
    royaltyBps: data?.royaltyBps,
    floorLovelace: data?.floorLovelace,
    bestBidLovelace: data?.bestBidLovelace,
    volumeLovelace: data?.volumeLovelace,
    assetCount: data?.assetCount,
    nftCount: data?.nftCount,
    onChainAssetCount: data?.onChainAssetCount,
    metadataStandard: data?.metadataStandard,
    firstMintAt: data?.firstMintAt,
    lastMintAt: data?.lastMintAt,
    policyLocked: data?.policyLocked,
    titleOwnerSet: data?.titleOwnerSet,
    mediaOwnerSet: data?.mediaOwnerSet,
    assetsComplete: data?.assetsComplete,
    catalogEpoch: typeof data?.catalogEpoch === "number" ? data.catalogEpoch : undefined,
    catalogCursorSlot: data?.catalogCursorSlot,
    catalogEtag: data?.catalogEtag,
    lastSyncedAt: data?.lastSyncedAt,
    syncStatus: data?.syncStatus,
    catalogRetryableErrors: data?.catalogRetryableErrors,
    catalogGapParked: data?.catalogGapParked,
  };
}

export function onChain<T extends { chain?: ChainId }>(rows: T[], chain?: ChainId): T[] {
  if (!chain) return rows;
  const desk = resolveChain(chain);
  return rows.filter((row) => resolveChain(row.chain) === desk);
}

export function sortListings(rows: Listing[]): Listing[] {
  return [...rows].sort(
    (left, right) => Date.parse(right.listedAt ?? "") - Date.parse(left.listedAt ?? ""),
  );
}

export function sortSales(rows: Sale[]): Sale[] {
  return [...rows].sort((left, right) => Date.parse(right.soldAt) - Date.parse(left.soldAt));
}

export function isOrphanedPolicyShard(state: PolicyShardState, now: number): boolean {
  return Boolean(state.currentPolicy && state.leaseUntil <= now && state.idleUntil <= now);
}

export function countOrphanedPolicyShards(shards: PolicyShardState[], now: number): number {
  return shards.filter((row) => isOrphanedPolicyShard(row, now)).length;
}

export function canEnqueueDiscoverFromState(shards: PolicyShardState[], now: number): boolean {
  const leased = shards.filter((row) => row.leaseUntil > now).length;
  if (leased >= POLICY_SHARD_COUNT) return false;
  const ready = shards.filter((row) => row.leaseUntil <= now && row.idleUntil <= now).length;
  if (ready > 0) return true;
  return countOrphanedPolicyShards(shards, now) > 0;
}

export function isChainIndexerBlockedFromState(
  shards: PolicyShardState[],
  discoverRows: { leaseUntil: number }[],
  now: number,
): boolean {
  if (shards.some((row) => row.leaseUntil > now || row.idleUntil > now)) return true;
  return discoverRows.some((row) => row.leaseUntil > now);
}

export function syncFailureFromBody(id: string, data: Record<string, unknown> | undefined): IndexSyncFailure | null {
  if (!data || typeof data.entityKey !== "string") return null;
  const rawWindow = data.window as { createdAfter?: unknown; createdBefore?: unknown } | undefined;
  const window =
    rawWindow && typeof rawWindow.createdAfter === "number" && typeof rawWindow.createdBefore === "number"
      ? { window: { createdAfter: rawWindow.createdAfter, createdBefore: rawWindow.createdBefore } }
      : {};
  return {
    id,
    chain: resolveChain(data.chain as ChainId | undefined),
    pipeline: data.pipeline as IndexSyncFailure["pipeline"],
    entityType: data.entityType as SyncEntityType,
    entityKey: data.entityKey,
    reason: data.reason as IndexSyncFailure["reason"],
    retryable: data.retryable === true,
    attempts: typeof data.attempts === "number" ? data.attempts : 1,
    firstFailedAt: typeof data.firstFailedAt === "number" ? data.firstFailedAt : Date.now(),
    lastFailedAt: typeof data.lastFailedAt === "number" ? data.lastFailedAt : Date.now(),
    ...(typeof data.message === "string" ? { message: data.message } : {}),
    ...(typeof data.policyId === "string" ? { policyId: data.policyId } : {}),
    ...(typeof data.policyShard === "number"
      ? { policyShard: data.policyShard as IndexSyncFailure["policyShard"] }
      : {}),
    ...(typeof data.venueAddress === "string" ? { venueAddress: data.venueAddress } : {}),
    ...(typeof data.runId === "string" ? { runId: data.runId } : {}),
    ...window,
    ...(typeof data.resumePage === "number" ? { resumePage: data.resumePage } : {}),
    ...(typeof data.pipelineHint === "string" ? { pipelineHint: data.pipelineHint } : {}),
    ...(typeof data.resolvedAt === "number" ? { resolvedAt: data.resolvedAt } : {}),
    ...(data.matchRef && typeof data.matchRef === "object"
      ? { matchRef: data.matchRef as IndexSyncFailure["matchRef"] }
      : {}),
    ...(Array.isArray(data.matchRefs) ? { matchRefs: data.matchRefs as IndexSyncFailure["matchRef"][] } : {}),
    ...(typeof data.spendTx === "string" ? { spendTx: data.spendTx } : {}),
  };
}

export function parseMintDiscoverPhase(value: unknown): MintDiscoverPhase | undefined {
  return value === "native" || value === "plutus" ? value : undefined;
}

export function parseMintDiscoverOffset(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : 0;
}

export function mintDiscoverStateFromDoc(data: Record<string, unknown> | undefined): MintDiscoverState {
  const phase = parseMintDiscoverPhase(data?.phase);
  const nativeHighWater = parseMintDiscoverOffset(data?.nativeHighWater);
  const plutusHighWater = parseMintDiscoverOffset(data?.plutusHighWater);
  const high = {
    ...(nativeHighWater > 0 ? { nativeHighWater } : {}),
    ...(plutusHighWater > 0 ? { plutusHighWater } : {}),
  };
  if (phase) {
    return {
      phase,
      nativeOffset: parseMintDiscoverOffset(data?.nativeOffset),
      plutusOffset: parseMintDiscoverOffset(data?.plutusOffset),
      ...high,
    };
  }
  return { phase: "native", nativeOffset: 0, plutusOffset: 0, ...high };
}

export function blockPointFromFields(
  height: unknown,
  slot: unknown,
  blockHash: unknown,
): BlockPoint | null {
  if (typeof height !== "number" || !Number.isInteger(height) || height < 0) return null;
  const parsedSlot = typeof slot === "number" && Number.isInteger(slot) && slot >= 0 ? slot : 0;
  const hash = typeof blockHash === "string" ? blockHash.toLowerCase() : "";
  return { height, slot: parsedSlot, blockHash: hash };
}

export function catalogWindowFrom(raw: unknown): CatalogWindowState | null {
  if (!raw || typeof raw !== "object") return null;
  const window = raw as Partial<CatalogWindowState>;
  if (
    typeof window.pending !== "number" ||
    typeof window.createdAfter !== "number" ||
    typeof window.createdBefore !== "number"
  ) {
    return null;
  }
  return {
    createdAfter: window.createdAfter,
    createdBefore: window.createdBefore,
    pending: window.pending,
    ...(typeof window.etag === "string" ? { etag: window.etag } : {}),
  };
}

export const POLICY_STALL_MS = 2 * 60 * 60 * 1000;

export type { PolicyShard };
