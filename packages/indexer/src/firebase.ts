import type { Query, QueryDocumentSnapshot, WriteBatch } from "firebase-admin/firestore";
import {
  latestMintImageFromAssets,
  listingHasAsk,
  type CollectionRecord,
  type IndexSyncFailure,
  type Listing,
  type MarketEvent,
  type Offer,
  type Sale,
  type SyncEntityType,
  type SyncPipeline,
} from "@aggro/types";
import {
  failureBlocksWindowAdvance,
  mergeSyncFailureRecord,
  parkedGapReady,
  SYNC_FAILURE_MAX_ATTEMPTS,
  syncFailureDocId,
  type RecordSyncFailureInput,
} from "./sync-errors.ts";
import {
  assetKindFromQuantity,
  catalogDocId,
  catalogDocIdCandidates,
  catalogLocalId,
  countCatalogNfts,
  indexStateDocId,
  indexStateDocIdCandidates,
  parseCatalogDocId,
  LIVE_CHAINS,
  resolveChain,
  splitCardanoUnit,
  tokenDecimalsOrDefault,
  type ChainId,
  type IndexStateKind,
} from "@aggro/types";
import type { AssetMetadata } from "./metadata.ts";
import { identityCount } from "./catalog-sync.ts";
import {
  applyBlockPoint,
  BLOCK_CURSOR_ORIGIN,
  bumpCatalogEpoch,
  finishPolicyEpochAllowed,
  resumeBlockPoint,
  type BlockPoint,
} from "./block-discover.ts";
export type { BlockPoint };
import {
  collectionStub,
  mergeCollectionCms,
  mergeCollectionDerived,
  type CollectionDerived,
} from "./collections.ts";
import { saleVolumeLovelace } from "./stats.ts";
import {
  type AddrCursor,
  type MarketKind,
  type MarketWindowState,
  type PolicyShard,
  LEASE_MS,
  POLICY_SHARD_COUNT,
  SHARD_IDLE_MS,
  advanceDiscover,
  shardIdleMs,
  advanceMarket,
  claimDiscover,
  claimMarketsParallel,
  emptyAddr,
  ensureMarketAddresses,
  MARKET_PARALLEL,
  marketIndexerAtCapacity,
  marketIndexerInProcess,
  POLICY_SHARDS,
  policyShard,
  releaseMarketStallsFromState,
  restartMarketIfIdle,
  shardScanStart,
  shouldRenewLease,
  type MarketStallReport,
} from "./schedule.ts";
import { marketWatchAddresses } from "./config.ts";
import { mergeHomeRollups } from "./home.ts";
import { sellerStakeOf } from "./stake.ts";
import type { RankedCollection } from "./top-sold.ts";

const COLLECTIONS = "collections";
const INDEX_SYNC_FAILURES = "indexSyncFailures";
const LISTINGS = "listings";
const OFFERS = "offers";
const SALES = "sales";
const ACTIVITY = "activity";
const ASSETS = "assets";
const MEDIA = "media";
const INDEX = "index";
const FIRESTORE_BATCH = 400;

export function firebaseConfigured(): boolean {
  return Boolean(
    process.env.FIREBASE_PROJECT_ID &&
    process.env.FIREBASE_CLIENT_EMAIL &&
    process.env.FIREBASE_PRIVATE_KEY,
  );
}

function privateKey(): string {
  return (process.env.FIREBASE_PRIVATE_KEY ?? "").replace(/\\n/g, "\n");
}

type FirebaseApp = import("firebase-admin/app").App;

let appPromise: Promise<FirebaseApp | null> | null = null;

async function firebaseApp(): Promise<FirebaseApp | null> {
  if (!firebaseConfigured()) return null;
  appPromise ??= (async () => {
    const { cert, getApps, initializeApp } = await import("firebase-admin/app");
    const existing = getApps()[0];
    if (existing) return existing;
    return initializeApp({
      credential: cert({
        projectId: process.env.FIREBASE_PROJECT_ID,
        clientEmail: process.env.FIREBASE_CLIENT_EMAIL,
        privateKey: privateKey(),
      }),
      storageBucket:
        process.env.FIREBASE_STORAGE_BUCKET ||
        process.env.NEXT_PUBLIC_FIREBASE_STORAGE_BUCKET,
    });
  })();
  return appPromise;
}

async function firestore() {
  const app = await firebaseApp();
  if (!app) return null;
  const { getFirestore } = await import("firebase-admin/firestore");
  return getFirestore(app);
}

async function bucket() {
  const app = await firebaseApp();
  if (!app) return null;
  const { getStorage } = await import("firebase-admin/storage");
  const storage = getStorage(app);
  try {
    return storage.bucket();
  } catch {
    return null;
  }
}

export type MediaRecord = {
  contentType: string;
  bytes?: Uint8Array;
};

export type IndexCursor = {
  addressTx: Record<string, { page: number; lastHash: string; done?: boolean }>;
  salesSlot?: number;
  /** Per watch-address slot already folded into the activity log. */
  activityByAddress?: Record<string, number>;
};

export type IndexRunPhase =
  | "catalog"
  | "listings"
  | "sales"
  | "rollup"
  | "done";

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
  /** Pipeline revision. A mismatch means older queue messages must not continue. */
  queueGeneration?: string;
  /** Mirror of `index/{chain}-block-discover`. Resume uses the higher height. */
  blockHeight?: number;
  blockSlot?: number;
  blockHash?: string;
};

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
  /** On-chain native-asset quantity. `"1"` NFT, `>1` token, `"0"` burned. */
  quantity?: string;
  /** Human display scale for tokens. Omit on NFTs. */
  decimals?: number;
  complete?: boolean;
  fetchedAt: number;
  /** Kupo unspent `created_at.slot_no` when first indexed (mint slot if never moved). */
  createdAtSlot?: number;
};

export type HomeWindows<T> = { 1: T; 7: T; 30: T; 90: T };

/** Persisted home stats — live listings/offers are queried from their collections. */
export type HomeStats = {
  offerCount: number;
  collectionBidCount: number;
  /** Total live listings in Firestore for this rollup scope. */
  listingCount: number;
  /** Live sales docs included in the last rollup. Used to skip an unchanged rebuild. */
  saleCount?: number;
  /** NFT collections indexed for this rollup scope. */
  collectionCount: number;
  offerTvlLovelace: string;
  volume24hLovelace: string;
  topSold: HomeWindows<Sale[]>;
  topCollections: HomeWindows<RankedCollection[]>;
  updatedAt: number;
};

/** Legacy reads may still carry large arrays until cleanup runs. */
export type HomeRollup = HomeStats & {
  listings?: Listing[];
  offers?: Offer[];
  sales?: Sale[];
  collections?: CollectionRecord[];
};

export function emptyIndexCursor(): IndexCursor {
  return { addressTx: {} };
}

function jsonClone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

function docId(id: string): string {
  return id.replaceAll("/", "_").slice(0, 1500);
}

function marketDocId(chain: ChainId | undefined, id: string): string {
  return docId(catalogDocId(chain, id));
}

function marketDocIdCandidates(
  chain: ChainId | undefined,
  id: string,
): string[] {
  return catalogDocIdCandidates(chain, id).map(docId);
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

export function listingDocFrom(
  listing: Listing,
  runId: string,
  needsMeta: boolean,
): ListingDoc {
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
    runId: _r,
    unit: _u,
    needsMeta: _n,
    priceNum: _p,
    listedAtMs: _m,
    sellerStake: _s,
    ...listing
  } = data;
  const listedAt = listedAtFromDoc(data);
  if (listedAt) listing.listedAt = listedAt;
  return listing;
}

async function hydrateListingListedAt(listings: Listing[]): Promise<Listing[]> {
  const missing = listings.filter((listing) => !listing.listedAt);
  if (missing.length === 0) return listings;
  const docs = await fetchListingDocs(missing.map((listing) => listing.id));
  if (docs.size === 0) return listings;
  return listings.map((listing) => {
    if (listing.listedAt) return listing;
    const doc = docs.get(listing.id);
    const listedAt = doc ? listedAtFromDoc(doc) : undefined;
    return listedAt ? { ...listing, listedAt } : listing;
  });
}

function stripHomeArrays(home: HomeRollup): HomeStats {
  const { listings, offers: _o, sales: _s, collections, ...stats } = home;
  return {
    ...stats,
    listingCount: stats.listingCount ?? listings?.length ?? 0,
    collectionCount: stats.collectionCount ?? collections?.length ?? 0,
  };
}

async function hydrateHome(home: HomeRollup): Promise<HomeStats> {
  return stripHomeArrays(home);
}

function offerFromDoc(data: OfferDoc): Offer {
  const { runId: _r, unit: _u, ...offer } = data;
  return offer;
}

function saleFromDoc(data: SaleDoc): Sale {
  const { unit: _u, soldAtMs: _m, ...sale } = data;
  const soldAt = soldAtFromDoc(data);
  if (soldAt) sale.soldAt = soldAt;
  return sale;
}

function offerDocFrom(offer: Offer, runId: string): OfferDoc {
  return jsonClone({
    ...offer,
    chain: resolveChain(offer.chain),
    runId,
    unit:
      offer.kind === "asset" && offer.assetName
        ? `${offer.policyId}${offer.assetName}`
        : "",
  });
}

function saleDocFrom(sale: Sale): SaleDoc {
  const soldAtMs = Date.parse(sale.soldAt);
  const normalizedMs = Number.isFinite(soldAtMs) ? soldAtMs : Date.now();
  const soldAt = sale.soldAt && Number.isFinite(soldAtMs)
    ? sale.soldAt
    : new Date(normalizedMs).toISOString();
  return jsonClone({
    ...sale,
    soldAt,
    chain: resolveChain(sale.chain),
    unit: sale.asset.unit,
    soldAtMs: normalizedMs,
  });
}

export type TimestampBackfillStats = {
  scanned: number;
  updated: number;
  skipped: number;
};

async function backfillTimestampField(
  collection: string,
  field: "listedAt" | "soldAt",
  msField: "listedAtMs" | "soldAtMs",
  resolveValue: (data: Record<string, unknown>) => string | undefined,
  dryRun: boolean,
): Promise<TimestampBackfillStats> {
  const db = await firestore();
  const stats: TimestampBackfillStats = { scanned: 0, updated: 0, skipped: 0 };
  if (!db) return stats;

  const pageSize = 500;
  let cursor: QueryDocumentSnapshot | undefined;
  const pending: Array<{ ref: QueryDocumentSnapshot["ref"]; value: string }> = [];

  async function flush(): Promise<void> {
    if (pending.length === 0) return;
    const patches = pending.splice(0, pending.length);
    stats.updated += patches.length;
    if (dryRun) return;
    await commitChunks(patches, (writeBatch, patch) => {
      writeBatch.update(patch.ref, { [field]: patch.value });
    });
  }

  while (true) {
    let query = db.collection(collection).orderBy("__name__").limit(pageSize);
    if (cursor) query = query.startAfter(cursor);
    const snap = await query.get();
    if (snap.empty) break;

    for (const doc of snap.docs) {
      stats.scanned += 1;
      const data = doc.data() as Record<string, unknown>;
      if (typeof data[field] === "string" && data[field]) {
        stats.skipped += 1;
        continue;
      }
      const value = resolveValue(data);
      if (!value) {
        stats.skipped += 1;
        continue;
      }
      if (typeof data[msField] !== "number" || !Number.isFinite(data[msField])) {
        stats.skipped += 1;
        continue;
      }
      pending.push({ ref: doc.ref, value });
      if (pending.length >= FIRESTORE_BATCH) await flush();
    }

    if (snap.size < pageSize) break;
    cursor = snap.docs[snap.docs.length - 1];
  }

  await flush();
  return stats;
}

export async function backfillListingListedAt(dryRun = false): Promise<TimestampBackfillStats> {
  return backfillTimestampField(
    LISTINGS,
    "listedAt",
    "listedAtMs",
    (data) => listedAtFromDoc(data as Pick<ListingDoc, "listedAt" | "listedAtMs">),
    dryRun,
  );
}

export async function backfillSaleSoldAt(dryRun = false): Promise<TimestampBackfillStats> {
  return backfillTimestampField(
    SALES,
    "soldAt",
    "soldAtMs",
    (data) => soldAtFromDoc(data as Pick<SaleDoc, "soldAt" | "soldAtMs">),
    dryRun,
  );
}

export async function patchListingListedAtTimestamps(
  patches: Array<{ ref: QueryDocumentSnapshot["ref"]; listedAt: string; listedAtMs: number }>,
): Promise<number> {
  return commitChunks(patches, (writeBatch, patch) => {
    writeBatch.update(patch.ref, {
      listedAt: patch.listedAt,
      listedAtMs: patch.listedAtMs,
    });
  });
}

async function commitChunks<T>(
  items: T[],
  write: (batch: WriteBatch, item: T) => void,
): Promise<number> {
  const db = await firestore();
  if (!db || items.length === 0) return 0;
  let written = 0;
  for (let i = 0; i < items.length; i += FIRESTORE_BATCH) {
    const batch = db.batch();
    const slice = items.slice(i, i + FIRESTORE_BATCH);
    for (const item of slice) write(batch, item);
    await batch.commit();
    written += slice.length;
  }
  return written;
}

type FirestoreDb = NonNullable<Awaited<ReturnType<typeof firestore>>>;

function onChain<T extends { chain?: ChainId }>(
  rows: T[],
  chain?: ChainId,
): T[] {
  if (!chain) return rows;
  const desk = resolveChain(chain);
  return rows.filter((row) => resolveChain(row.chain) === desk);
}

async function readFirstExisting(
  db: FirestoreDb,
  collection: string,
  ids: string[],
) {
  const unique = [...new Set(ids.filter(Boolean))];
  if (!unique.length) return null;
  const snaps = await db.getAll(
    ...unique.map((id) => db.collection(collection).doc(id)),
  );
  return snaps.find((snap) => snap.exists) ?? null;
}

export async function fetchCollection(
  policyId: string,
  chain?: ChainId,
): Promise<CollectionRecord | null> {
  const db = await firestore();
  if (!db) return null;
  const desk = resolveChain(chain);
  const snap = await readFirstExisting(
    db,
    COLLECTIONS,
    catalogDocIdCandidates(desk, policyId),
  );
  if (!snap) return null;
  const record = collectionFromData(
    snap.id,
    snap.data() as Partial<CollectionRecord>,
  );
  if (resolveChain(record.chain) !== desk) return null;
  return record;
}

export async function fetchCollectionsByPolicyPrefix(
  prefix: string,
  limit = 8,
  chain?: ChainId,
): Promise<CollectionRecord[]> {
  const id = catalogLocalId(prefix);
  if (!/^[0-9a-f]{8,56}$/.test(id)) return [];
  const db = await firestore();
  if (!db) return [];
  const desk = resolveChain(chain);
  const out: CollectionRecord[] = [];
  const seen = new Set<string>();
  for (const start of catalogDocIdCandidates(desk, id)) {
    const snap = await db
      .collection(COLLECTIONS)
      .orderBy("__name__")
      .startAt(start)
      .endAt(`${start}\uf8ff`)
      .limit(limit)
      .get();
    for (const doc of snap.docs) {
      const record = collectionFromData(
        doc.id,
        doc.data() as Partial<CollectionRecord>,
      );
      if (resolveChain(record.chain) !== desk) continue;
      const key = catalogDocId(record.chain, record.policyId);
      if (seen.has(key)) continue;
      seen.add(key);
      out.push(record);
      if (out.length >= limit) return out;
    }
  }
  return out;
}

export async function fetchAssetsByUnitPrefix(
  prefix: string,
  limit = 8,
  chain?: ChainId,
): Promise<AssetMetaDoc[]> {
  const id = catalogLocalId(prefix);
  if (!/^[0-9a-f]{8,184}$/.test(id)) return [];
  const db = await firestore();
  if (!db) return [];
  const desk = resolveChain(chain);
  const out: AssetMetaDoc[] = [];
  const seen = new Set<string>();
  for (const start of catalogDocIdCandidates(desk, id)) {
    const snap = await db
      .collection(ASSETS)
      .orderBy("__name__")
      .startAt(start)
      .endAt(`${start}\uf8ff`)
      .limit(limit)
      .get();
    for (const doc of snap.docs) {
      const raw = doc.data() as AssetMetaDoc;
      const data = { ...raw, chain: resolveChain(raw.chain) };
      if (data.chain !== desk) continue;
      const key = catalogDocId(data.chain, data.unit);
      if (seen.has(key)) continue;
      seen.add(key);
      out.push(data);
      if (out.length >= limit) return out;
    }
  }
  return out;
}

export async function fetchCollections(): Promise<CollectionRecord[]> {
  const db = await firestore();
  if (!db) return [];
  const snap = await db.collection(COLLECTIONS).get();
  return snap.docs.map((doc) =>
    collectionFromData(doc.id, doc.data() as Partial<CollectionRecord>),
  );
}

/** Policies with indexed asset rows — skips ~200k empty collection stubs. */
export async function fetchCollectionsWithIndexedAssets(): Promise<CollectionRecord[]> {
  const db = await firestore();
  if (!db) return [];
  try {
    const snap = await db
      .collection(COLLECTIONS)
      .where("onChainAssetCount", ">", 0)
      .select(...COLLECTION_CATALOG_FIELDS)
      .get();
    return snap.docs.map((doc) =>
      collectionFromData(doc.id, doc.data() as Partial<CollectionRecord>),
    );
  } catch (error) {
    console.warn("[indexer] indexed collection query failed", error);
    return [];
  }
}

const COLLECTION_CATALOG_FIELDS = [
  "policyId",
  "chain",
  "title",
  "description",
  "logo",
  "banner",
  "socials",
  "ownerAddress",
  "royaltyBps",
  "floorLovelace",
  "bestBidLovelace",
  "volumeLovelace",
  "assetCount",
  "nftCount",
  "onChainAssetCount",
  "metadataStandard",
  "policyLocked",
  "mediaOwnerSet",
] as const;

function collectionFromData(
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
    royaltyBps: data?.royaltyBps,
    floorLovelace: data?.floorLovelace,
    bestBidLovelace: data?.bestBidLovelace,
    volumeLovelace: data?.volumeLovelace,
    assetCount: data?.assetCount,
    nftCount: data?.nftCount,
    onChainAssetCount: data?.onChainAssetCount,
    metadataStandard: data?.metadataStandard,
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

export type CatalogWindowState = {
  createdAfter: number;
  createdBefore: number;
  pending: number;
  etag?: string;
};

export async function fetchCatalogWindow(
  policyId: string,
  chain?: ChainId,
): Promise<CatalogWindowState | null> {
  const db = await firestore();
  if (!db) return null;
  const desk = resolveChain(chain);
  const snap = await db.collection(COLLECTIONS).doc(catalogDocId(desk, policyId)).get();
  const raw = snap.data()?.catalogWindow as Partial<CatalogWindowState> | undefined;
  if (
    !raw ||
    typeof raw.pending !== "number" ||
    typeof raw.createdAfter !== "number" ||
    typeof raw.createdBefore !== "number"
  ) {
    return null;
  }
  return {
    createdAfter: raw.createdAfter,
    createdBefore: raw.createdBefore,
    pending: raw.pending,
    ...(typeof raw.etag === "string" ? { etag: raw.etag } : {}),
  };
}

export async function beginCatalogAssetWindow(
  policyId: string,
  chain: ChainId,
  window: CatalogWindowState,
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  await db.collection(COLLECTIONS).doc(catalogDocId(chain, policyId)).set(
    { catalogWindow: window, updatedAt: Date.now() },
    { merge: true },
  );
}

/** Decrement in-flight asset count for the active catalog window. */
export async function finishCatalogAssetUnit(
  policyId: string,
  chain: ChainId,
): Promise<{ remaining: number; window: CatalogWindowState | null }> {
  const db = await firestore();
  if (!db) return { remaining: 0, window: null };
  const ref = db.collection(COLLECTIONS).doc(catalogDocId(chain, policyId));
  const { FieldValue } = await import("firebase-admin/firestore");
  return db.runTransaction(async (tx) => {
    const snap = await tx.get(ref);
    const raw = snap.data()?.catalogWindow as Partial<CatalogWindowState> | undefined;
    if (!raw || typeof raw.pending !== "number" || raw.pending <= 0) {
      return { remaining: 0, window: null };
    }
    const nextPending = raw.pending - 1;
    const window: CatalogWindowState = {
      createdAfter: raw.createdAfter as number,
      createdBefore: raw.createdBefore as number,
      pending: nextPending,
      ...(typeof raw.etag === "string" ? { etag: raw.etag } : {}),
    };
    if (nextPending <= 0) {
      tx.set(ref, { catalogWindow: FieldValue.delete(), updatedAt: Date.now() }, { merge: true });
      return { remaining: 0, window: { ...window, pending: 0 } };
    }
    tx.set(ref, { catalogWindow: window, updatedAt: Date.now() }, { merge: true });
    return { remaining: nextPending, window };
  });
}

export async function clearCatalogAssetWindow(policyId: string, chain?: ChainId): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const desk = resolveChain(chain);
  const { FieldValue } = await import("firebase-admin/firestore");
  await db.collection(COLLECTIONS).doc(catalogDocId(desk, policyId)).set(
    { catalogWindow: FieldValue.delete(), updatedAt: Date.now() },
    { merge: true },
  );
}

function syncFailureFromDoc(id: string, data: Record<string, unknown> | undefined): IndexSyncFailure | null {
  if (!data || typeof data.entityKey !== "string") return null;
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
    ...(() => {
      const rawWindow = data.window as { createdAfter?: unknown; createdBefore?: unknown } | undefined;
      if (
        rawWindow &&
        typeof rawWindow.createdAfter === "number" &&
        typeof rawWindow.createdBefore === "number"
      ) {
        return {
          window: { createdAfter: rawWindow.createdAfter, createdBefore: rawWindow.createdBefore },
        };
      }
      return {};
    })(),
    ...(typeof data.resumePage === "number" ? { resumePage: data.resumePage } : {}),
    ...(typeof data.pipelineHint === "string" ? { pipelineHint: data.pipelineHint } : {}),
    ...(typeof data.resolvedAt === "number" ? { resolvedAt: data.resolvedAt } : {}),
    ...(data.matchRef && typeof data.matchRef === "object"
      ? { matchRef: data.matchRef as IndexSyncFailure["matchRef"] }
      : {}),
    ...(Array.isArray(data.matchRefs)
      ? { matchRefs: data.matchRefs as IndexSyncFailure["matchRef"][] }
      : {}),
    ...(typeof data.spendTx === "string" ? { spendTx: data.spendTx } : {}),
  };
}

/** Upsert a sync failure row (deterministic doc id — never duplicates). */
export async function recordSyncFailure(input: RecordSyncFailureInput): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const id = syncFailureDocId(input.chain, input.pipeline, input.entityType, input.entityKey);
  const ref = db.collection(INDEX_SYNC_FAILURES).doc(id);
  await db.runTransaction(async (tx) => {
    const snap = await tx.get(ref);
    const existing = syncFailureFromDoc(id, snap.data());
    const next = mergeSyncFailureRecord(existing, input);
    tx.set(ref, next);
  });
  if (
    input.pipeline === "chain" &&
    input.policyId &&
    (input.entityType === "asset" || input.entityType === "policy_window")
  ) {
    await refreshPolicySyncFailureCounter(input.policyId, input.chain);
  }
}

/** Remove a failure row on successful persist (or soft-resolve permanent skips). */
export async function resolveSyncFailure(
  chain: ChainId,
  pipeline: SyncPipeline,
  entityType: SyncEntityType,
  entityKey: string,
  policyId?: string,
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const id = syncFailureDocId(chain, pipeline, entityType, entityKey);
  const ref = db.collection(INDEX_SYNC_FAILURES).doc(id);
  const snap = await ref.get();
  if (!snap.exists) return;
  await ref.delete();
  if (pipeline === "chain" && policyId && (entityType === "asset" || entityType === "policy_window")) {
    await refreshPolicySyncFailureCounter(policyId, chain);
  }
}

export type FetchRetryableFailuresOpts = {
  entityType?: SyncEntityType;
  /** Query one shard directly (avoids global fetch + in-memory filter starvation). */
  policyShard?: PolicyShard;
  policyShards?: PolicyShard[];
  venueAddresses?: string[];
  /** Prefer failures tied to active venue addresses before global backlog. */
  resumeFirst?: boolean;
  cursor?: string;
  maxAttempts?: number;
};

/** Pull retryable failures for gap-fill (optionally scoped by shard or venue). */
export async function fetchRetryableFailures(
  chain: ChainId,
  pipeline: SyncPipeline,
  limit: number,
  opts: FetchRetryableFailuresOpts = {},
): Promise<IndexSyncFailure[]> {
  const db = await firestore();
  if (!db || limit <= 0) return [];
  const maxAttempts = opts.maxAttempts ?? SYNC_FAILURE_MAX_ATTEMPTS;
  let query = db
    .collection(INDEX_SYNC_FAILURES)
    .where("chain", "==", chain)
    .where("pipeline", "==", pipeline)
    .where("retryable", "==", true)
    .orderBy("lastFailedAt", "asc")
    .limit(Math.max(limit * 4, limit));
  if (opts.entityType) {
    query = query.where("entityType", "==", opts.entityType);
  }
  if (opts.policyShard != null) {
    query = query.where("policyShard", "==", opts.policyShard);
  }
  if (opts.cursor) {
    const cursorSnap = await db.collection(INDEX_SYNC_FAILURES).doc(opts.cursor).get();
    if (cursorSnap.exists) query = query.startAfter(cursorSnap);
  }
  const snap = await query.get();
  const venueSet = opts.venueAddresses?.length ? new Set(opts.venueAddresses) : null;
  const shardFilter = opts.policyShards?.length ? new Set(opts.policyShards) : null;
  const rows: IndexSyncFailure[] = [];
  const deferred: IndexSyncFailure[] = [];
  for (const doc of snap.docs) {
    const row = syncFailureFromDoc(doc.id, doc.data());
    if (!row || !row.retryable) continue;
    if (row.reason === "policy_window_parked") {
      if (!parkedGapReady(row)) continue;
    } else if (row.attempts >= maxAttempts) continue;
    if (shardFilter && row.policyId && !shardFilter.has(policyShard(row.policyId))) continue;
    if (venueSet) {
      if (row.venueAddress && venueSet.has(row.venueAddress)) {
        rows.push(row);
      } else if (opts.resumeFirst) {
        deferred.push(row);
      } else if (!row.venueAddress) {
        rows.push(row);
      }
      continue;
    }
    rows.push(row);
  }
  if (venueSet && opts.resumeFirst && rows.length < limit) {
    rows.push(...deferred.slice(0, limit - rows.length));
  }
  if (opts.policyShard != null && rows.length < limit) {
    const legacy = await fetchRetryableFailures(chain, pipeline, limit - rows.length, {
      entityType: opts.entityType,
      policyShards: [opts.policyShard],
      venueAddresses: opts.venueAddresses,
      resumeFirst: opts.resumeFirst,
      cursor: opts.cursor,
      maxAttempts: opts.maxAttempts,
    });
    const seen = new Set(rows.map((row) => row.id));
    for (const row of legacy) {
      if (!seen.has(row.id)) rows.push(row);
    }
  }
  return rows.slice(0, limit);
}

export type SyncFailureShardAudit = {
  total: number;
  missingPolicyShard: number;
  missingPolicyId: number;
  samples: Array<{ id: string; policyId?: string }>;
};

/** Rows with policyId but no denormalized policyShard (pre-refactor gap-fill blind spot). */
export async function auditSyncFailurePolicyShards(chain: ChainId): Promise<SyncFailureShardAudit> {
  const db = await firestore();
  const empty: SyncFailureShardAudit = {
    total: 0,
    missingPolicyShard: 0,
    missingPolicyId: 0,
    samples: [],
  };
  if (!db) return empty;
  const snap = await db.collection(INDEX_SYNC_FAILURES).where("chain", "==", chain).get();
  const audit: SyncFailureShardAudit = { ...empty, total: snap.size };
  for (const doc of snap.docs) {
    const data = doc.data();
    if (typeof data.policyShard === "number") continue;
    if (typeof data.policyId !== "string") {
      audit.missingPolicyId += 1;
      continue;
    }
    audit.missingPolicyShard += 1;
    if (audit.samples.length < 10) {
      audit.samples.push({ id: doc.id, policyId: data.policyId });
    }
  }
  return audit;
}

/** Backfill policyShard on legacy indexSyncFailures rows. */
export async function backfillSyncFailurePolicyShards(
  chain: ChainId,
  apply = false,
): Promise<{ updated: number; audit: SyncFailureShardAudit }> {
  const audit = await auditSyncFailurePolicyShards(chain);
  if (!apply || audit.missingPolicyShard === 0) {
    return { updated: 0, audit };
  }
  const db = await firestore();
  if (!db) return { updated: 0, audit };
  const snap = await db.collection(INDEX_SYNC_FAILURES).where("chain", "==", chain).get();
  const updates: Array<{ ref: QueryDocumentSnapshot["ref"]; shard: PolicyShard }> = [];
  for (const doc of snap.docs) {
    const data = doc.data();
    if (typeof data.policyShard === "number" || typeof data.policyId !== "string") continue;
    updates.push({ ref: doc.ref, shard: policyShard(data.policyId) });
  }
  await commitChunks(updates, (batch, row) => {
    batch.set(row.ref, { policyShard: row.shard, updatedAt: Date.now() }, { merge: true });
  });
  return { updated: updates.length, audit };
}

/** Policies marked assetsComplete while retryable asset failures remain. */
export async function countCatalogIncompleteWithFailures(chain: ChainId): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  const desk = resolveChain(chain);
  try {
    const snap = await db
      .collection(COLLECTIONS)
      .where("chain", "==", desk)
      .where("assetsComplete", "==", true)
      .where("catalogRetryableErrors", ">", 0)
      .count()
      .get();
    return snap.data().count;
  } catch {
    const snap = await db.collection(COLLECTIONS).where("chain", "==", desk).get();
    let count = 0;
    for (const doc of snap.docs) {
      const data = doc.data();
      if (data.assetsComplete === true && (data.catalogRetryableErrors ?? 0) > 0) count += 1;
    }
    return count;
  }
}

/** Batch-read failure rows for gap-fill skip logic (e.g. permanent kupo_no_quantity). */
export async function fetchSyncFailuresByKeys(
  chain: ChainId,
  pipeline: SyncPipeline,
  entityType: SyncEntityType,
  entityKeys: string[],
): Promise<Map<string, IndexSyncFailure>> {
  const db = await firestore();
  const out = new Map<string, IndexSyncFailure>();
  if (!db || !entityKeys.length) return out;
  const unique = [...new Set(entityKeys.map((key) => key.trim().toLowerCase()))];
  const refs = unique.map((key) =>
    db.collection(INDEX_SYNC_FAILURES).doc(syncFailureDocId(chain, pipeline, entityType, key)),
  );
  const snaps = await db.getAll(...refs);
  for (const snap of snaps) {
    const row = syncFailureFromDoc(snap.id, snap.data());
    if (row) out.set(row.entityKey, row);
  }
  return out;
}

/** Count retryable failures grouped by reason (watcher / ops). */
export async function countSyncFailuresByReason(
  chain: ChainId,
): Promise<{ chain: Record<string, number>; market: Record<string, number>; retryableTotal: number }> {
  const db = await firestore();
  const empty = { chain: {}, market: {}, retryableTotal: 0 };
  if (!db) return empty;
  const snap = await db.collection(INDEX_SYNC_FAILURES).where("chain", "==", chain).get();
  const chainCounts: Record<string, number> = {};
  const marketCounts: Record<string, number> = {};
  let retryableTotal = 0;
  for (const doc of snap.docs) {
    const row = syncFailureFromDoc(doc.id, doc.data());
    if (!row || !failureBlocksWindowAdvance(row)) continue;
    retryableTotal += 1;
    const bucket = row.pipeline === "market" ? marketCounts : chainCounts;
    bucket[row.reason] = (bucket[row.reason] ?? 0) + 1;
  }
  return { chain: chainCounts, market: marketCounts, retryableTotal };
}

export async function countRetryableFailuresForPolicy(
  policyId: string,
  chain?: ChainId,
): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  const desk = resolveChain(chain);
  const local = policyId.toLowerCase();
  const snap = await db
    .collection(INDEX_SYNC_FAILURES)
    .where("chain", "==", desk)
    .where("pipeline", "==", "chain")
    .where("entityType", "==", "asset")
    .where("policyId", "==", local)
    .where("retryable", "==", true)
    .get();
  let count = 0;
  for (const doc of snap.docs) {
    const row = syncFailureFromDoc(doc.id, doc.data());
    if (row && failureBlocksWindowAdvance(row)) count += 1;
  }
  return count;
}

/** Recompute `catalogRetryableErrors` on the collection doc. */
export async function refreshPolicySyncFailureCounter(policyId: string, chain?: ChainId): Promise<void> {
  const count = await countRetryableFailuresForPolicy(policyId, chain);
  const db = await firestore();
  if (!db) return;
  const desk = resolveChain(chain);
  const { FieldValue } = await import("firebase-admin/firestore");
  await db.collection(COLLECTIONS).doc(catalogDocId(desk, policyId)).set(
    count > 0
      ? { catalogRetryableErrors: count, assetsComplete: false, updatedAt: Date.now() }
      : {
          catalogRetryableErrors: FieldValue.delete(),
          catalogGapParked: FieldValue.delete(),
          updatedAt: Date.now(),
        },
    { merge: true },
  );
}

export async function setCatalogGapParked(
  policyId: string,
  chain: ChainId,
  parked: boolean,
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const desk = resolveChain(chain);
  const { FieldValue } = await import("firebase-admin/firestore");
  await db.collection(COLLECTIONS).doc(catalogDocId(desk, policyId)).set(
    {
      catalogGapParked: parked ? true : FieldValue.delete(),
      ...(parked ? { assetsComplete: false } : {}),
      updatedAt: Date.now(),
    },
    { merge: true },
  );
}

/** Delete all sync failure rows for a policy (manual resync). */
export async function clearSyncFailuresForPolicy(policyId: string, chain?: ChainId): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const desk = resolveChain(chain);
  const local = policyId.toLowerCase();
  const snap = await db
    .collection(INDEX_SYNC_FAILURES)
    .where("chain", "==", desk)
    .where("policyId", "==", local)
    .where("pipeline", "==", "chain")
    .get();
  if (snap.empty) return;
  await commitChunks(snap.docs, (batch, doc) => {
    batch.delete(doc.ref);
  });
  await refreshPolicySyncFailureCounter(local, desk);
}

export async function countBlockingMarketWindowFailures(
  chain: ChainId,
  venueAddress: string,
  window: { createdAfter: number; createdBefore: number },
  maxAttempts = SYNC_FAILURE_MAX_ATTEMPTS,
): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  const snap = await db
    .collection(INDEX_SYNC_FAILURES)
    .where("chain", "==", chain)
    .where("pipeline", "==", "market")
    .where("venueAddress", "==", venueAddress)
    .where("retryable", "==", true)
    .get();
  let count = 0;
  for (const doc of snap.docs) {
    const row = syncFailureFromDoc(doc.id, doc.data());
    if (!row || row.attempts >= maxAttempts) continue;
    if (
      row.window?.createdAfter === window.createdAfter &&
      row.window?.createdBefore === window.createdBefore
    ) {
      count += 1;
    }
  }
  return count;
}

/** Queue a market-only manual resync without resetting catalog completion. */
export async function beginMarketResync(policyId: string, chain?: ChainId): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const desk = resolveChain(chain);
  await db.collection(COLLECTIONS).doc(catalogDocId(desk, policyId)).set(
    {
      syncStatus: "queued",
      updatedAt: Date.now(),
    },
    { merge: true },
  );
}

/** Queue a manual collection resync: reset catalog cursors and mark queued. */
export async function beginCollectionResync(policyId: string, chain?: ChainId): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const desk = resolveChain(chain);
  const { FieldValue } = await import("firebase-admin/firestore");
  await clearSyncFailuresForPolicy(policyId, desk);
  await db.collection(COLLECTIONS).doc(catalogDocId(desk, policyId)).set(
    {
      syncStatus: "queued",
      assetsComplete: false,
      catalogEpoch: FieldValue.increment(1),
      catalogCursorSlot: 0,
      catalogEtag: FieldValue.delete(),
      catalogWindow: FieldValue.delete(),
      catalogRetryableErrors: FieldValue.delete(),
      updatedAt: Date.now(),
    },
    { merge: true },
  );
}

export async function markCollectionSyncProcessing(policyId: string, chain?: ChainId): Promise<void> {
  await persistCollectionDerived(policyId, { syncStatus: "processing" }, chain);
}

/** Clear resync state after asset and market indexing finish. */
export async function finishCollectionSync(policyId: string, chain?: ChainId): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const desk = resolveChain(chain);
  const { FieldValue } = await import("firebase-admin/firestore");
  await db.collection(COLLECTIONS).doc(catalogDocId(desk, policyId)).set(
    {
      syncStatus: FieldValue.delete(),
      lastSyncedAt: new Date().toISOString(),
      updatedAt: Date.now(),
    },
    { merge: true },
  );
}

/** Storefront catalog fields only - skips indexer cursors and etags. */
export async function fetchCollectionCatalog(): Promise<CollectionRecord[]> {
  const db = await firestore();
  if (!db) return [];
  const snap = await db
    .collection(COLLECTIONS)
    .select(...COLLECTION_CATALOG_FIELDS)
    .get();
  return snap.docs.map((doc) =>
    collectionFromData(doc.id, doc.data() as Partial<CollectionRecord>),
  );
}

export async function fetchCollectionsByIds(
  policyIds: string[],
  chain?: ChainId,
): Promise<CollectionRecord[]> {
  const db = await firestore();
  if (!db || policyIds.length === 0) return [];
  const desk = resolveChain(chain);
  const out: CollectionRecord[] = [];
  const seen = new Set<string>();
  const refs = policyIds.flatMap((id) =>
    catalogDocIdCandidates(desk, id).map((doc) =>
      db.collection(COLLECTIONS).doc(doc),
    ),
  );
  for (let i = 0; i < refs.length; i += 80) {
    const snaps = await db.getAll(...refs.slice(i, i + 80));
    for (const snap of snaps) {
      if (!snap.exists) continue;
      const record = collectionFromData(
        snap.id,
        snap.data() as Partial<CollectionRecord>,
      );
      if (resolveChain(record.chain) !== desk) continue;
      const key = catalogDocId(record.chain, record.policyId);
      if (seen.has(key)) continue;
      seen.add(key);
      out.push(record);
    }
  }
  return out;
}

export async function persistCollection(
  record: CollectionRecord,
): Promise<CollectionRecord> {
  const chain = resolveChain(record.chain);
  const existing = (await fetchCollection(record.policyId, chain)) ?? undefined;
  const next = mergeCollectionCms(existing, { ...record, chain });
  const db = await firestore();
  if (!db) return next;
  await db
    .collection(COLLECTIONS)
    .doc(catalogDocId(chain, record.policyId))
    .set(jsonClone(next), { merge: true });
  return next;
}

export async function persistCollectionDerived(
  policyId: string,
  derived: Partial<CollectionDerived> & {
    title?: string;
    logo?: string;
    banner?: string;
  },
  chain?: ChainId,
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const desk = resolveChain(chain);
  const existing = await fetchCollection(policyId, desk);
  if (!existing) return;
  const next = mergeCollectionDerived(existing, derived);
  if (derived.title && !existing.titleOwnerSet) next.title = derived.title;
  const { FieldValue } = await import("firebase-admin/firestore");
  const payload: Record<string, unknown> = jsonClone({ ...next, chain: desk });
  if (!next.floorLovelace) payload.floorLovelace = FieldValue.delete();
  if (!next.bestBidLovelace) payload.bestBidLovelace = FieldValue.delete();
  await db
    .collection(COLLECTIONS)
    .doc(catalogDocId(desk, policyId))
    .set(payload, { merge: true });
}

export async function ensureCollections(
  stubs: Array<{
    policyId: string;
    chain?: ChainId;
    listing?: Listing;
    sale?: Sale;
  }>,
): Promise<void> {
  const db = await firestore();
  if (!db || stubs.length === 0) return;
  const unique = [
    ...new Map(
      stubs.map((row) => {
        const chain = resolveChain(
          row.chain ?? row.listing?.chain ?? row.sale?.chain,
        );
        return [catalogDocId(chain, row.policyId), { ...row, chain }] as const;
      }),
    ).values(),
  ];
  const missing: CollectionRecord[] = [];
  for (let i = 0; i < unique.length; i += 40) {
    const slice = unique.slice(i, i + 40);
    const refs = slice.flatMap((row) =>
      catalogDocIdCandidates(row.chain, row.policyId).map((id) =>
        db.collection(COLLECTIONS).doc(id),
      ),
    );
    const snaps = await db.getAll(...refs);
    let offset = 0;
    for (const row of slice) {
      const candidates = catalogDocIdCandidates(row.chain, row.policyId);
      const exists = candidates.some(
        (_, index) => snaps[offset + index]?.exists,
      );
      offset += candidates.length;
      if (exists) continue;
      missing.push(collectionStub(row.policyId, row.listing, row.sale));
    }
  }
  await commitChunks(missing, (batch, record) => {
    batch.set(
      db
        .collection(COLLECTIONS)
        .doc(catalogDocId(record.chain, record.policyId)),
      jsonClone(record),
    );
  });
}

export async function persistListings(docs: ListingDoc[]): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  return commitChunks(docs, (batch, doc) => {
    batch.set(
      db.collection(LISTINGS).doc(marketDocId(doc.chain, doc.id)),
      jsonClone(doc),
    );
  });
}

export async function persistOffers(
  offers: Offer[],
  runId: string,
): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  return commitChunks(
    offers.map((offer) => offerDocFrom(offer, runId)),
    (batch, doc) => {
      batch.set(db.collection(OFFERS).doc(marketDocId(doc.chain, doc.id)), doc);
    },
  );
}

export async function persistSales(sales: Sale[]): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  return commitChunks(sales.map(saleDocFrom), (batch, doc) => {
    batch.set(
      db.collection(SALES).doc(marketDocId(doc.chain, doc.id)),
      jsonClone(doc),
    );
  });
}

/** Sales already stored must not be written again - a replay would double collection volume. */
export async function salesNotStored(sales: Sale[]): Promise<Sale[]> {
  const db = await firestore();
  if (!db || sales.length === 0) return sales;
  const refs = sales.map((sale) =>
    db.collection(SALES).doc(marketDocId(sale.chain, sale.id)),
  );
  const snaps = await db.getAll(...refs);
  return sales.filter((_, index) => !snaps[index]?.exists);
}

export type MarketEventDoc = MarketEvent & { atMs: number };

function marketEventFromDoc(data: MarketEventDoc): MarketEvent {
  const { atMs: _at, ...event } = data;
  return event;
}

function marketEventDocFrom(event: MarketEvent): MarketEventDoc {
  const atMs = Date.parse(event.at);
  return jsonClone({
    ...event,
    chain: resolveChain(event.chain),
    atMs: Number.isFinite(atMs) ? atMs : Date.now(),
  });
}

export async function persistMarketEvents(
  events: MarketEvent[],
): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  const unique = [
    ...new Map(events.map((event) => [event.id, event])).values(),
  ];
  return commitChunks(unique.map(marketEventDocFrom), (batch, doc) => {
    batch.set(
      db.collection(ACTIVITY).doc(marketDocId(doc.chain, doc.id)),
      jsonClone(doc),
    );
  });
}

export async function fetchRecentMarketEvents(
  limit = 1_000,
): Promise<MarketEvent[]> {
  const db = await firestore();
  if (!db) return [];
  return queryMapped<MarketEventDoc, MarketEvent>(
    () => db.collection(ACTIVITY).orderBy("atMs", "desc").limit(limit).get(),
    marketEventFromDoc,
  );
}

export async function fetchMarketEvents(
  policyId: string,
  limit = 1_000,
  chain?: ChainId,
): Promise<MarketEvent[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(policyId);
  const ordered = await queryMapped<MarketEventDoc, MarketEvent>(
    () =>
      db
        .collection(ACTIVITY)
        .where("policyId", "==", local)
        .orderBy("atMs", "desc")
        .limit(limit)
        .get(),
    marketEventFromDoc,
  );
  if (ordered.length) return onChain(ordered, desk);
  const rows = await queryMapped<MarketEventDoc, MarketEvent>(
    () =>
      db.collection(ACTIVITY).where("policyId", "==", local).limit(limit).get(),
    marketEventFromDoc,
  );
  return onChain(rows, desk);
}

export async function deleteListings(
  ids: string[],
  chain?: ChainId,
): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  const desk = resolveChain(chain);
  const refs = ids.flatMap((id) => marketDocIdCandidates(desk, id));
  return commitChunks(refs, (batch, id) => {
    batch.delete(db.collection(LISTINGS).doc(id));
  });
}

export async function deleteOffers(
  ids: string[],
  chain?: ChainId,
): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  const desk = resolveChain(chain);
  const refs = ids.flatMap((id) => marketDocIdCandidates(desk, id));
  return commitChunks(refs, (batch, id) => {
    batch.delete(db.collection(OFFERS).doc(id));
  });
}

export async function fetchListing(
  id: string,
  chain?: ChainId,
): Promise<ListingDoc | null> {
  const db = await firestore();
  if (!db) return null;
  const snap = await readFirstExisting(
    db,
    LISTINGS,
    marketDocIdCandidates(chain, id),
  );
  if (!snap) return null;
  return snap.data() as ListingDoc;
}

export async function fetchListingDocs(
  ids: string[],
  chain?: ChainId,
): Promise<Map<string, ListingDoc>> {
  const db = await firestore();
  const out = new Map<string, ListingDoc>();
  if (!db || ids.length === 0) return out;
  const desk = resolveChain(chain);
  const refs = ids.flatMap((id) =>
    marketDocIdCandidates(desk, id).map((doc) =>
      db.collection(LISTINGS).doc(doc),
    ),
  );
  for (let i = 0; i < refs.length; i += 100) {
    const snaps = await db.getAll(...refs.slice(i, i + 100));
    for (const snap of snaps) {
      if (!snap.exists) continue;
      const data = snap.data() as ListingDoc;
      out.set(data.id, data);
    }
  }
  return out;
}

async function queryMapped<T, R>(
  run: () => Promise<{ docs: Array<{ data: () => unknown }> }>,
  map: (data: T) => R,
): Promise<R[]> {
  try {
    const snap = await run();
    return snap.docs.map((doc) => map(doc.data() as T));
  } catch {
    return [];
  }
}

export async function fetchRecentListings(
  limit: number,
  chain?: ChainId,
): Promise<Listing[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  if (desk) {
    const scoped = await queryMapped<ListingDoc, Listing>(
      () =>
        db
          .collection(LISTINGS)
          .where("chain", "==", desk)
          .orderBy("listedAtMs", "desc")
          .limit(limit)
          .get(),
      listingFromDoc,
    );
    if (scoped.length) return scoped;
  }
  return onChain(
    await queryMapped<ListingDoc, Listing>(
      () =>
        db
          .collection(LISTINGS)
          .orderBy("listedAtMs", "desc")
          .limit(limit)
          .get(),
      listingFromDoc,
    ),
    desk,
  );
}

export async function fetchListingsByPolicy(
  policyId: string,
  limit = 1_000,
  chain?: ChainId,
): Promise<Listing[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(policyId);
  if (desk) {
    const scoped = await queryMapped<ListingDoc, Listing>(
      () =>
        db
          .collection(LISTINGS)
          .where("chain", "==", desk)
          .where("collectionPolicyId", "==", local)
          .limit(limit)
          .get(),
      listingFromDoc,
    );
    if (scoped.length) return sortListings(scoped);
  }
  const rows = await queryMapped<ListingDoc, Listing>(
    () =>
      db
        .collection(LISTINGS)
        .where("collectionPolicyId", "==", local)
        .limit(limit)
        .get(),
    listingFromDoc,
  );
  return sortListings(onChain(rows, desk));
}

export async function fetchListingsByUnits(
  units: string[],
  chain?: ChainId,
): Promise<Listing[]> {
  const db = await firestore();
  if (!db || units.length === 0) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = [
    ...new Set(units.map((unit) => catalogLocalId(unit)).filter(Boolean)),
  ];
  const rows: Listing[] = [];
  for (let i = 0; i < local.length; i += 30) {
    const batch = local.slice(i, i + 30);
    rows.push(
      ...(await queryMapped<ListingDoc, Listing>(
        () => db.collection(LISTINGS).where("unit", "in", batch).get(),
        listingFromDoc,
      )),
    );
  }
  return onChain(rows, desk);
}

export async function fetchListingsByUnit(
  unit: string,
  chain?: ChainId,
): Promise<Listing[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(unit);
  if (desk) {
    const scoped = await queryMapped<ListingDoc, Listing>(
      () =>
        db
          .collection(LISTINGS)
          .where("chain", "==", desk)
          .where("unit", "==", local)
          .get(),
      listingFromDoc,
    );
    if (scoped.length) return scoped;
  }
  return onChain(
    await queryMapped<ListingDoc, Listing>(
      () => db.collection(LISTINGS).where("unit", "==", local).get(),
      listingFromDoc,
    ),
    desk,
  );
}

export async function fetchListingsBySeller(
  seller: string,
  limit = 500,
): Promise<Listing[]> {
  const db = await firestore();
  if (!db) return [];
  const rows = await queryMapped<ListingDoc, Listing>(
    () =>
      db.collection(LISTINGS).where("seller", "==", seller).limit(limit).get(),
    listingFromDoc,
  );
  return sortListings(rows);
}

export async function fetchListingsByStake(
  stake: string,
  limit = 500,
): Promise<Listing[]> {
  const db = await firestore();
  if (!db) return [];
  const rows = await queryMapped<ListingDoc, Listing>(
    () =>
      db
        .collection(LISTINGS)
        .where("sellerStake", "==", stake)
        .limit(limit)
        .get(),
    listingFromDoc,
  );
  return sortListings(rows);
}

function sortListings(rows: Listing[]): Listing[] {
  return [...rows].sort(
    (left, right) =>
      Date.parse(right.listedAt ?? "") - Date.parse(left.listedAt ?? ""),
  );
}

export async function fetchListingsNeedingMeta(
  limit: number,
  chain?: ChainId,
): Promise<ListingDoc[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  try {
    let query = db.collection(LISTINGS).where("needsMeta", "==", true);
    if (desk) query = query.where("chain", "==", desk);
    const snap = await query.limit(limit).get();
    return snap.docs.map((doc) => doc.data() as ListingDoc);
  } catch {
    return [];
  }
}

export async function fetchListingsWithOtherRunId(
  runId: string,
  limit: number,
  chain?: ChainId,
): Promise<ListingDoc[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  try {
    let query = db.collection(LISTINGS).where("runId", "!=", runId);
    if (desk) query = query.where("chain", "==", desk);
    const snap = await query.limit(limit).get();
    const rows = snap.docs.map((doc) => doc.data() as ListingDoc);
    return onChain(rows, desk);
  } catch {
    return [];
  }
}

export async function fetchRecentOffers(
  limit: number,
  chain?: ChainId,
): Promise<Offer[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  try {
    let query = db.collection(OFFERS).limit(limit);
    if (desk)
      query = db.collection(OFFERS).where("chain", "==", desk).limit(limit);
    const snap = await query.get();
    return onChain(
      snap.docs.map((doc) => offerFromDoc(doc.data() as OfferDoc)),
      desk,
    );
  } catch {
    return [];
  }
}

export async function fetchOffersByPolicy(
  policyId: string,
  limit = 1_000,
  chain?: ChainId,
): Promise<Offer[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(policyId);
  if (desk) {
    const scoped = await queryMapped<OfferDoc, Offer>(
      () =>
        db
          .collection(OFFERS)
          .where("chain", "==", desk)
          .where("policyId", "==", local)
          .limit(limit)
          .get(),
      offerFromDoc,
    );
    if (scoped.length) return scoped;
  }
  return onChain(
    await queryMapped<OfferDoc, Offer>(
      () =>
        db.collection(OFFERS).where("policyId", "==", local).limit(limit).get(),
      offerFromDoc,
    ),
    desk,
  );
}

export async function fetchOffersByUnit(
  unit: string,
  chain?: ChainId,
): Promise<Offer[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(unit);
  if (desk) {
    const scoped = await queryMapped<OfferDoc, Offer>(
      () =>
        db
          .collection(OFFERS)
          .where("chain", "==", desk)
          .where("unit", "==", local)
          .get(),
      offerFromDoc,
    );
    if (scoped.length) return scoped;
  }
  return onChain(
    await queryMapped<OfferDoc, Offer>(
      () => db.collection(OFFERS).where("unit", "==", local).get(),
      offerFromDoc,
    ),
    desk,
  );
}

export async function fetchOffersWithOtherRunId(
  runId: string,
  limit: number,
  chain?: ChainId,
): Promise<OfferDoc[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  try {
    let query = db.collection(OFFERS).where("runId", "!=", runId);
    if (desk) query = query.where("chain", "==", desk);
    const snap = await query.limit(limit).get();
    return onChain(
      snap.docs.map((doc) => doc.data() as OfferDoc),
      desk,
    );
  } catch {
    return [];
  }
}

export async function sumOfferLovelace(chain?: ChainId): Promise<string> {
  const db = await firestore();
  if (!db) return "0";
  const desk = chain ? resolveChain(chain) : undefined;
  let total = 0n;
  const pageSize = 500;
  let cursor: QueryDocumentSnapshot | undefined;
  while (true) {
    let query = db.collection(OFFERS).orderBy("__name__").limit(pageSize);
    if (desk) query = db.collection(OFFERS).where("chain", "==", desk).orderBy("__name__").limit(pageSize);
    if (cursor) query = query.startAfter(cursor);
    const snap = await query.get();
    if (snap.empty) break;
    for (const doc of snap.docs) {
      const amount = (doc.data() as OfferDoc).amountLovelace;
      try {
        total += BigInt(amount ?? "0");
      } catch {
        // Skip malformed rows.
      }
    }
    if (snap.size < pageSize) break;
    cursor = snap.docs[snap.docs.length - 1];
  }
  return total.toString();
}

export async function fetchSalesSince(
  sinceMs: number,
  limit = 10_000,
  chain?: ChainId,
): Promise<Sale[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  if (desk) {
    const scoped = await queryMapped<SaleDoc, Sale>(
      () =>
        db
          .collection(SALES)
          .where("chain", "==", desk)
          .where("soldAtMs", ">=", sinceMs)
          .orderBy("soldAtMs", "desc")
          .limit(limit)
          .get(),
      saleFromDoc,
    );
    if (scoped.length) return scoped;
  }
  return onChain(
    await queryMapped<SaleDoc, Sale>(
      () =>
        db
          .collection(SALES)
          .where("soldAtMs", ">=", sinceMs)
          .orderBy("soldAtMs", "desc")
          .limit(limit)
          .get(),
      saleFromDoc,
    ),
    desk,
  );
}

export async function fetchRecentSales(
  limit: number,
  chain?: ChainId,
): Promise<Sale[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  if (desk) {
    const scoped = await queryMapped<SaleDoc, Sale>(
      () =>
        db
          .collection(SALES)
          .where("chain", "==", desk)
          .orderBy("soldAtMs", "desc")
          .limit(limit)
          .get(),
      saleFromDoc,
    );
    if (scoped.length) return scoped;
  }
  return onChain(
    await queryMapped<SaleDoc, Sale>(
      () => db.collection(SALES).orderBy("soldAtMs", "desc").limit(limit).get(),
      saleFromDoc,
    ),
    desk,
  );
}

export async function fetchSalesByPolicy(
  policyId: string,
  limit = 1_000,
  chain?: ChainId,
): Promise<Sale[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(policyId);
  if (desk) {
    const scoped = await queryMapped<SaleDoc, Sale>(
      () =>
        db
          .collection(SALES)
          .where("chain", "==", desk)
          .where("collectionPolicyId", "==", local)
          .limit(limit)
          .get(),
      saleFromDoc,
    );
    if (scoped.length) return sortSales(scoped);
  }
  const rows = await queryMapped<SaleDoc, Sale>(
    () =>
      db
        .collection(SALES)
        .where("collectionPolicyId", "==", local)
        .limit(limit)
        .get(),
    saleFromDoc,
  );
  return sortSales(onChain(rows, desk));
}

export async function fetchSalesByUnit(
  unit: string,
  chain?: ChainId,
): Promise<Sale[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(unit);
  if (desk) {
    const scoped = await queryMapped<SaleDoc, Sale>(
      () =>
        db
          .collection(SALES)
          .where("chain", "==", desk)
          .where("unit", "==", local)
          .get(),
      saleFromDoc,
    );
    if (scoped.length) return sortSales(scoped);
  }
  const rows = await queryMapped<SaleDoc, Sale>(
    () => db.collection(SALES).where("unit", "==", local).get(),
    saleFromDoc,
  );
  return sortSales(onChain(rows, desk));
}

function sortSales(rows: Sale[]): Sale[] {
  return [...rows].sort(
    (left, right) => Date.parse(right.soldAt) - Date.parse(left.soldAt),
  );
}

export async function fetchFloorListing(
  policyId: string,
  chain?: ChainId,
): Promise<Listing | null> {
  const listings = await fetchListingsByPolicy(policyId, 1_000, chain);
  let floor: Listing | null = null;
  for (const listing of listings) {
    if (!listingHasAsk(listing)) continue;
    try {
      const price = BigInt(listing.priceLovelace);
      if (!floor || price < BigInt(floor.priceLovelace)) floor = listing;
    } catch {
      // skip
    }
  }
  return floor;
}

export async function refreshCollectionFloor(
  policyId: string,
  chain?: ChainId,
): Promise<void> {
  const floor = await fetchFloorListing(policyId, chain);
  await persistCollectionDerived(policyId, { floorLovelace: floor?.priceLovelace }, chain);
}

export async function refreshCollectionFloors(
  policyIds: Iterable<string>,
  chain?: ChainId,
): Promise<void> {
  const unique = [...new Set(policyIds)];
  await Promise.all(unique.map((policyId) => refreshCollectionFloor(policyId, chain)));
}

export async function refreshCollectionVolume(
  policyId: string,
  chain?: ChainId,
): Promise<void> {
  const sales = await fetchSalesByPolicy(policyId, 10_000, chain);
  await persistCollectionDerived(
    policyId,
    { volumeLovelace: saleVolumeLovelace(sales) },
    chain,
  );
}

export async function refreshStoredCollectionCounts(
  policyId: string,
  chain?: ChainId,
): Promise<void> {
  const rows = await fetchPolicyAssetRows(policyId, chain);
  const local = catalogLocalId(policyId);
  const units = rows.map((row) => `${local}${row.assetName}`);
  await persistCollectionDerived(
    policyId,
    {
      assetCount: identityCount(units),
      onChainAssetCount: rows.length,
      nftCount: countCatalogNfts(
        rows.map((row) => ({ assetName: row.assetName, quantity: row.quantity })),
      ),
    },
    chain,
  );
}

/** Drop a resync flag left behind after a stalled shard lease. */
export async function clearStuckCollectionSync(
  policyId: string,
  chain?: ChainId,
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const desk = resolveChain(chain);
  const { FieldValue } = await import("firebase-admin/firestore");
  await db.collection(COLLECTIONS).doc(catalogDocId(desk, policyId)).set(
    {
      syncStatus: FieldValue.delete(),
      updatedAt: Date.now(),
    },
    { merge: true },
  );
}

export async function fetchAssetMeta(
  unit: string,
  chain?: ChainId,
): Promise<AssetMetaDoc | null> {
  const db = await firestore();
  if (!db) return null;
  const desk = resolveChain(chain);
  const snap = await readFirstExisting(
    db,
    ASSETS,
    catalogDocIdCandidates(desk, unit),
  );
  if (!snap) return null;
  const data = snap.data() as AssetMetaDoc;
  return { ...data, chain: resolveChain(data.chain ?? desk) };
}

export async function fetchAssetMetas(
  units: string[],
  chain?: ChainId,
): Promise<Map<string, AssetMetaDoc>> {
  const db = await firestore();
  const out = new Map<string, AssetMetaDoc>();
  if (!db || units.length === 0) return out;
  const desk = resolveChain(chain);
  const refs = units.flatMap((unit) =>
    catalogDocIdCandidates(desk, unit).map((id) =>
      db.collection(ASSETS).doc(id),
    ),
  );
  for (let i = 0; i < refs.length; i += 100) {
    const snaps = await db.getAll(...refs.slice(i, i + 100));
    for (const snap of snaps) {
      if (!snap.exists) continue;
      const data = snap.data() as AssetMetaDoc;
      out.set(catalogLocalId(data.unit).toLowerCase(), {
        ...data,
        chain: resolveChain(data.chain ?? desk),
      });
    }
  }
  return out;
}

export async function persistAssetMeta(
  unit: string,
  meta: AssetMetadata & {
    chain?: ChainId;
    policyId?: string;
    assetName?: string;
    quantity?: string;
    complete?: boolean;
    createdAtSlot?: number;
  },
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const chain = resolveChain(meta.chain);
  const local = catalogLocalId(unit);
  const parts =
    chain === "cardano"
      ? splitCardanoUnit(local)
      : { policyId: meta.policyId ?? "", assetName: meta.assetName ?? "" };
  const policyId = meta.policyId ?? parts.policyId;
  const assetName = meta.assetName ?? parts.assetName;
  const doc: AssetMetaDoc = jsonClone({
    ...meta,
    unit: local,
    chain,
    policyId,
    assetName,
    fetchedAt: Date.now(),
  });
  const { FieldValue } = await import("firebase-admin/firestore");
  const kind = assetKindFromQuantity(doc.quantity);
  const payload: Record<string, unknown> = { ...doc };
  if (kind === "token") {
    payload.decimals = tokenDecimalsOrDefault(meta.decimals ?? doc.decimals);
  } else {
    payload.decimals = FieldValue.delete();
  }
  await db
    .collection(ASSETS)
    .doc(catalogDocId(chain, local))
    .set(payload, { merge: true });
}

export async function fetchLatestMintImage(
  policyId: string,
  chain?: ChainId,
): Promise<string> {
  const db = await firestore();
  if (!db) return "";
  const desk = resolveChain(chain);
  const local = catalogLocalId(policyId);
  try {
    let query = db.collection(ASSETS).where("policyId", "==", local);
    if (desk) query = query.where("chain", "==", desk);
    const snap = await query.orderBy("fetchedAt", "desc").limit(32).get();
    return latestMintImageFromAssets(
      snap.docs.map((doc) => doc.data() as AssetMetaDoc),
    );
  } catch {
    return latestMintImageFromAssets(
      await fetchAssetsByPolicy(local, 80, desk),
    );
  }
}

export async function fetchAssetsByPolicy(
  policyId: string,
  limit = 2_000,
  chain?: ChainId,
): Promise<AssetMetaDoc[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(policyId);
  const base = db.collection(ASSETS).where("policyId", "==", local);
  const scoped = desk ? base.where("chain", "==", desk) : base;
  try {
    const snap = await scoped.orderBy("fetchedAt", "desc").limit(limit).get();
    return onChain(
      snap.docs.map((doc) => doc.data() as AssetMetaDoc),
      desk,
    );
  } catch {
    try {
      const snap = await scoped.limit(limit).get();
      return onChain(
        snap.docs.map((doc) => doc.data() as AssetMetaDoc),
        desk,
      );
    } catch {
      try {
        const snap = await base.limit(limit).get();
        return onChain(
          snap.docs.map((doc) => doc.data() as AssetMetaDoc),
          desk,
        );
      } catch {
        return [];
      }
    }
  }
}

export async function countAssetsByPolicy(
  policyId: string,
  chain?: ChainId,
): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(policyId);
  try {
    let query = db.collection(ASSETS).where("policyId", "==", local);
    if (desk) query = query.where("chain", "==", desk);
    const snap = await query.count().get();
    return snap.data().count;
  } catch {
    return 0;
  }
}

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

export async function fetchPolicyAssetRows(
  policyId: string,
  chain?: ChainId,
): Promise<PolicyAssetRow[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = resolveChain(chain);
  const local = catalogLocalId(policyId);
  const mapRows = (docs: Array<Partial<PolicyAssetRow>>) =>
    docs.flatMap((data) => {
      const assetName = data.assetName?.trim();
      if (!assetName) return [];
      return [
        {
          assetName,
          name: data.name?.trim() || undefined,
          unit: data.unit?.trim() || undefined,
          image: data.image?.trim() || undefined,
          quantity: data.quantity?.trim() || undefined,
          createdAtSlot:
            typeof data.createdAtSlot === "number"
              ? data.createdAtSlot
              : undefined,
          fetchedAt:
            typeof data.fetchedAt === "number" ? data.fetchedAt : undefined,
          complete: data.complete === true ? true : undefined,
        },
      ];
    });
  try {
    const snap = await db
      .collection(ASSETS)
      .where("policyId", "==", local)
      .where("chain", "==", desk)
      .select(
        "assetName",
        "name",
        "unit",
        "image",
        "quantity",
        "createdAtSlot",
        "fetchedAt",
        "complete",
      )
      .get();
    return mapRows(
      snap.docs.map((doc) => doc.data() as Partial<PolicyAssetRow>),
    );
  } catch {
    const docs = await fetchAssetsByPolicy(local, 10_000, desk);
    return mapRows(docs);
  }
}

export async function fetchCollectionPage(
  afterPolicyId: string | undefined,
  limit: number,
  chain?: ChainId,
): Promise<CollectionRecord[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const after = afterPolicyId ? catalogLocalId(afterPolicyId) : undefined;
  try {
    let query = desk
      ? db
          .collection(COLLECTIONS)
          .where("chain", "==", desk)
          .orderBy("policyId")
          .limit(limit)
      : db.collection(COLLECTIONS).orderBy("policyId").limit(limit);
    if (after) query = query.startAfter(after);
    const snap = await query.get();
    return snap.docs.map((doc) =>
      collectionFromData(doc.id, doc.data() as Partial<CollectionRecord>),
    );
  } catch {
    let query = db.collection(COLLECTIONS).orderBy("__name__").limit(limit);
    if (afterPolicyId)
      query = query.startAfter(catalogDocId(desk, afterPolicyId));
    const snap = await query.get();
    return onChain(
      snap.docs.map((doc) =>
        collectionFromData(doc.id, doc.data() as Partial<CollectionRecord>),
      ),
      desk,
    );
  }
}

/** Policies explicitly marked incomplete. Skips the ~200k empty script stubs. */
export async function fetchCollectionsNeedingSync(
  afterPolicyId: string | undefined,
  limit: number,
  chain?: ChainId,
): Promise<CollectionRecord[]> {
  const db = await firestore();
  if (!db) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const after = afterPolicyId ? catalogLocalId(afterPolicyId) : undefined;
  try {
    let query = db.collection(COLLECTIONS).where("assetsComplete", "==", false);
    if (desk) query = query.where("chain", "==", desk);
    query = query.orderBy("policyId").limit(limit);
    if (after) query = query.startAfter(after);
    const snap = await query.get();
    return snap.docs.map((doc) =>
      collectionFromData(doc.id, doc.data() as Partial<CollectionRecord>),
    );
  } catch (error) {
    console.warn("[indexer] needing-sync query failed", error);
    return [];
  }
}

async function writeIndexDoc(
  kind: IndexStateKind,
  chain: ChainId,
  data: object,
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const payload = jsonClone(data);
  const ids =
    kind === "home"
      ? [indexStateDocId(kind, chain)]
      : indexStateDocIdCandidates(kind, chain);
  for (const id of ids) {
    await db.collection(INDEX).doc(id).set(payload);
  }
}

async function readIndexDoc<T>(
  kind: IndexStateKind,
  chain: ChainId,
): Promise<T | null> {
  const db = await firestore();
  if (!db) return null;
  const snap = await readFirstExisting(
    db,
    INDEX,
    indexStateDocIdCandidates(kind, chain),
  );
  if (!snap) return null;
  return snap.data() as T;
}

export async function persistIndexCursor(
  cursor: IndexCursor,
  chain?: ChainId,
): Promise<void> {
  await writeIndexDoc("cursor", resolveChain(chain), cursor);
}

export async function fetchIndexCursor(
  chain?: ChainId,
): Promise<IndexCursor | null> {
  const stored = await readIndexDoc<IndexCursor>("cursor", resolveChain(chain));
  if (!stored) return null;
  return {
    addressTx: stored.addressTx ?? {},
    salesSlot: stored.salesSlot,
    activityByAddress: stored.activityByAddress,
  };
}

export async function persistHome(
  home: HomeStats,
  chain?: ChainId,
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const desk = resolveChain(chain);
  await writeIndexDoc("home", desk, home);
  const parts = await Promise.all(LIVE_CHAINS.map((id) => fetchChainHome(id)));
  const merged = mergeHomeRollups(
    parts.filter((part): part is HomeStats => Boolean(part)),
  );
  await db.collection(INDEX).doc("home").set(jsonClone(merged));
}

async function fetchChainHome(chain: ChainId): Promise<HomeStats | null> {
  const stored = await readIndexDoc<HomeRollup>("home", chain);
  return stored ? stripHomeArrays(stored) : null;
}

export async function fetchHome(): Promise<HomeStats | null> {
  const parts = await Promise.all(
    LIVE_CHAINS.map((chain) => fetchChainHome(chain)),
  );
  const present = parts.filter((part): part is HomeStats => Boolean(part));
  if (present.length) return mergeHomeRollups(present);
  const db = await firestore();
  if (!db) return null;
  const snap = await db.collection(INDEX).doc("home").get();
  if (!snap.exists) return null;
  return stripHomeArrays(snap.data() as HomeRollup);
}

export type IndexPipeline = "chain" | "market" | "legacy";

function pipelineRunKind(pipeline: IndexPipeline): "run" | "chain-run" | "market-run" {
  if (pipeline === "chain") return "chain-run";
  if (pipeline === "market") return "market-run";
  return "run";
}

export async function fetchRun(chain?: ChainId): Promise<IndexRun | null> {
  const run = await readIndexDoc<IndexRun>("run", resolveChain(chain));
  if (!run) return null;
  return { ...run, chain: resolveChain(run.chain ?? chain) };
}

export async function fetchChainRun(chain?: ChainId): Promise<IndexRun | null> {
  const run = await readIndexDoc<IndexRun>("chain-run", resolveChain(chain));
  if (!run) return null;
  return { ...run, chain: resolveChain(run.chain ?? chain) };
}

export async function fetchMarketRun(chain?: ChainId): Promise<IndexRun | null> {
  const run = await readIndexDoc<IndexRun>("market-run", resolveChain(chain));
  if (!run) return null;
  return { ...run, chain: resolveChain(run.chain ?? chain) };
}

export async function persistRun(run: IndexRun, pipeline: IndexPipeline = "legacy"): Promise<void> {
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
  await writeIndexDoc(pipelineRunKind(pipeline), next.chain, next);
  if (pipeline === "legacy" && next.chain === "cardano") {
    await writeIndexDoc("run", next.chain, next);
  }
}

export async function bumpRun(
  runId: string,
  counts: Partial<
    Pick<
      IndexRun,
      | "scanned"
      | "listings"
      | "offers"
      | "sales"
      | "assets"
      | "metaFetched"
      | "historicTxs"
    >
  >,
  phase?: IndexRunPhase,
  chain?: ChainId,
  pipeline: IndexPipeline = "legacy",
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const desk = resolveChain(chain);
  const { FieldValue } = await import("firebase-admin/firestore");
  const patch: Record<string, unknown> = {
    updatedAt: Date.now(),
    runId,
    chain: desk,
  };
  if (phase) patch.phase = phase;
  for (const [key, value] of Object.entries(counts)) {
    if (typeof value === "number" && value !== 0)
      patch[key] = FieldValue.increment(value);
  }
  const docId = indexStateDocId(pipelineRunKind(pipeline), desk);
  await db.collection(INDEX).doc(docId).set(patch, { merge: true });
  if (pipeline === "legacy" && desk === "cardano")
    await db.collection(INDEX).doc("run").set(patch, { merge: true });
}

export async function finishScanAddress(
  runId: string,
  chain?: ChainId,
): Promise<number> {
  return adjustPending(runId, "listingPending", chain);
}

export async function finishCatalogItem(
  runId: string,
  chain?: ChainId,
): Promise<number> {
  return adjustPending(runId, "catalogPending", chain);
}

export async function finishSalesAddress(
  runId: string,
  chain?: ChainId,
): Promise<number> {
  return adjustPending(runId, "salesPending", chain);
}

export async function finishHistoricAddress(
  runId: string,
  chain?: ChainId,
): Promise<number> {
  return adjustPending(runId, "salesPending", chain);
}

async function adjustPending(
  runId: string,
  field:
    | "scanPending"
    | "historicPending"
    | "catalogPending"
    | "listingPending"
    | "salesPending",
  chain?: ChainId,
): Promise<number> {
  const db = await firestore();
  if (!db) return -1;
  const desk = resolveChain(chain);
  const refs = indexStateDocIdCandidates("run", desk).map((id) =>
    db.collection(INDEX).doc(id),
  );
  return db.runTransaction(async (tx) => {
    for (const ref of refs) {
      const snap = await tx.get(ref);
      const data = snap.data() as IndexRun | undefined;
      if (!data || data.runId !== runId) continue;
      const next = (data[field] ?? 1) - 1;
      tx.update(ref, { [field]: next, updatedAt: Date.now(), chain: desk });
      return next;
    }
    return -1;
  });
}

export async function countDocs(
  name: "listings" | "offers" | "sales",
  chain?: ChainId,
): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  const desk = chain ? resolveChain(chain) : undefined;
  try {
    const snap = desk
      ? await db.collection(name).where("chain", "==", desk).count().get()
      : await db.collection(name).count().get();
    return snap.data().count;
  } catch {
    const snap = await db.collection(name).count().get();
    return snap.data().count;
  }
}

async function countCollectionQuery(
  build: (db: NonNullable<Awaited<ReturnType<typeof firestore>>>) => Query,
): Promise<number | null> {
  const db = await firestore();
  if (!db) return null;
  try {
    const snap = await build(db).count().get();
    return snap.data().count;
  } catch (error) {
    console.warn("[indexer] collection count failed", error);
    return null;
  }
}

/** Aggregation only. Seek candidates, not a stub scan. */
export async function countCollectionsNeedingSync(chain?: ChainId): Promise<number | null> {
  const desk = chain ? resolveChain(chain) : undefined;
  return countCollectionQuery((db) => {
    let query = db.collection(COLLECTIONS).where("assetsComplete", "==", false);
    if (desk) query = query.where("chain", "==", desk);
    return query;
  });
}

/** Aggregation only. Policies the home rollup ranks, not the ~200k stubs. */
export async function countIndexedCollections(): Promise<number | null> {
  return countCollectionQuery((db) =>
    db.collection(COLLECTIONS).where("onChainAssetCount", ">", 0),
  );
}

/** Aggregation only. Open parked Kupo gaps. */
export async function countParkedCatalogGaps(chain?: ChainId): Promise<number | null> {
  const desk = chain ? resolveChain(chain) : undefined;
  return countCollectionQuery((db) => {
    let query = db.collection(COLLECTIONS).where("catalogGapParked", "==", true);
    if (desk) query = query.where("chain", "==", desk);
    return query;
  });
}

export async function countCollectionBids(chain?: ChainId): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  const desk = chain ? resolveChain(chain) : undefined;
  try {
    let query = db.collection(OFFERS).where("kind", "==", "collection");
    if (desk) query = query.where("chain", "==", desk);
    const snap = await query.count().get();
    return snap.data().count;
  } catch {
    return 0;
  }
}

export async function persistMediaObject(
  id: string,
  record: MediaRecord,
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const { bytes, ...meta } = record;
  await db.collection(MEDIA).doc(id).set(meta);
  if (!bytes || bytes.byteLength === 0) return;
  const store = await bucket();
  if (!store) return;
  await store.file(`media/${id}`).save(Buffer.from(bytes), {
    contentType: record.contentType,
    resumable: false,
  });
}

export async function fetchMediaObject(
  id: string,
): Promise<MediaRecord | null> {
  const db = await firestore();
  if (!db) return null;
  const snap = await db.collection(MEDIA).doc(id).get();
  if (!snap.exists) return null;
  const meta = snap.data() as Omit<MediaRecord, "bytes">;
  const store = await bucket();
  if (!store) return { ...meta };
  try {
    const [buf] = await store.file(`media/${id}`).download();
    return { ...meta, bytes: new Uint8Array(buf) };
  } catch {
    return { ...meta };
  }
}

async function deleteCollectionDocs(name: string): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  let deleted = 0;
  for (;;) {
    const snap = await db.collection(name).limit(FIRESTORE_BATCH).get();
    if (snap.empty) break;
    const batch = db.batch();
    for (const doc of snap.docs) batch.delete(doc.ref);
    await batch.commit();
    deleted += snap.size;
  }
  return deleted;
}

export async function clearFirebase(): Promise<{
  collections: number;
  listings: number;
  offers: number;
  sales: number;
  activity: number;
  assets: number;
  media: number;
  index: number;
  files: number;
}> {
  const collections = await deleteCollectionDocs(COLLECTIONS);
  const listings = await deleteCollectionDocs(LISTINGS);
  const offers = await deleteCollectionDocs(OFFERS);
  const sales = await deleteCollectionDocs(SALES);
  const activity = await deleteCollectionDocs(ACTIVITY);
  const assets = await deleteCollectionDocs(ASSETS);
  const media = await deleteCollectionDocs(MEDIA);
  const index = await deleteCollectionDocs(INDEX);
  let files = 0;
  const store = await bucket();
  if (store) {
    const [listed] = await store.getFiles({ autoPaginate: true });
    for (const file of listed) {
      await file.delete({ ignoreNotFound: true });
      files += 1;
    }
  }
  return {
    collections,
    listings,
    offers,
    sales,
    activity,
    assets,
    media,
    index,
    files,
  };
}

type ShardState = {
  after?: string;
  leaseUntil: number;
  idleUntil: number;
  currentPolicy?: string;
};

function discoverDoc(chain: ChainId) {
  return `${resolveChain(chain)}-discover`;
}

function mintDiscoverDoc(chain: ChainId) {
  return `${resolveChain(chain)}-mint-discover`;
}

export type MintDiscoverPhase = "native" | "plutus";

export type MintDiscoverState = {
  phase: MintDiscoverPhase;
  nativeOffset: number;
  plutusOffset: number;
  nativeHighWater?: number;
  plutusHighWater?: number;
};

function parseMintDiscoverPhase(value: unknown): MintDiscoverPhase | undefined {
  return value === "native" || value === "plutus" ? value : undefined;
}

function parseMintDiscoverOffset(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : 0;
}

function mintDiscoverStateFromDoc(data: Record<string, unknown> | undefined): MintDiscoverState {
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

export async function fetchMintDiscoverState(chain: ChainId): Promise<MintDiscoverState> {
  const db = await firestore();
  if (!db) return { phase: "native", nativeOffset: 0, plutusOffset: 0 };
  const snap = await db.collection(INDEX).doc(mintDiscoverDoc(chain)).get();
  return mintDiscoverStateFromDoc(snap.data() as Record<string, unknown> | undefined);
}

export async function persistMintDiscoverState(
  chain: ChainId,
  proposed: MintDiscoverState,
): Promise<{ applied: boolean; state: MintDiscoverState }> {
  const db = await firestore();
  if (!db) return { applied: true, state: proposed };
  const { applyMintDiscoverProposal } = await import("./mint-discover.ts");
  const ref = db.collection(INDEX).doc(mintDiscoverDoc(chain));
  return db.runTransaction(async (tx) => {
    const snap = await tx.get(ref);
    const stored = mintDiscoverStateFromDoc(snap.data() as Record<string, unknown> | undefined);
    const next = applyMintDiscoverProposal(stored, proposed);
    if (!next) return { applied: false, state: stored };
    tx.set(
      ref,
      {
        phase: next.phase,
        nativeOffset: next.nativeOffset,
        plutusOffset: next.plutusOffset,
        nativeHighWater: next.nativeHighWater ?? 0,
        plutusHighWater: next.plutusHighWater ?? 0,
        updatedAt: Date.now(),
      },
      { merge: true },
    );
    return { applied: true, state: next };
  });
}

function blockDiscoverDoc(chain: ChainId) {
  return `${resolveChain(chain)}-block-discover`;
}

function blockPointFromFields(
  height: unknown,
  slot: unknown,
  blockHash: unknown,
): BlockPoint | null {
  if (typeof height !== "number" || !Number.isInteger(height) || height < 0) return null;
  const parsedSlot = typeof slot === "number" && Number.isInteger(slot) && slot >= 0 ? slot : 0;
  const hash = typeof blockHash === "string" ? blockHash.toLowerCase() : "";
  return { height, slot: parsedSlot, blockHash: hash };
}

export async function fetchBlockCursor(chain: ChainId): Promise<BlockPoint | null> {
  const db = await firestore();
  if (!db) return null;
  const snap = await db.collection(INDEX).doc(blockDiscoverDoc(chain)).get();
  if (!snap.exists) return null;
  const data = snap.data() as Record<string, unknown> | undefined;
  return blockPointFromFields(data?.height, data?.slot, data?.blockHash);
}

/** Higher of the block-discover doc and the chain-run mirror. Never restarts a saved cursor at 0. */
export async function resolveBlockCursor(chain: ChainId): Promise<BlockPoint> {
  const cursor = await fetchBlockCursor(chain);
  const run = await fetchChainRun(chain);
  const mirror = blockPointFromFields(run?.blockHeight, run?.blockSlot, run?.blockHash);
  const point = resumeBlockPoint(cursor, mirror);
  if (point === "unreadable") throw new Error("block cursor unreadable");
  return point;
}

export async function commitBlockCursor(
  chain: ChainId,
  proposed: BlockPoint,
): Promise<{ applied: boolean; point: BlockPoint }> {
  const db = await firestore();
  if (!db) return { applied: false, point: proposed };
  const desk = resolveChain(chain);
  const cursorRef = db.collection(INDEX).doc(blockDiscoverDoc(desk));
  const runRef = db.collection(INDEX).doc(indexStateDocId("chain-run", desk));
  return db.runTransaction(async (tx) => {
    const cursorSnap = await tx.get(cursorRef);
    const runSnap = await tx.get(runRef);
    const cursor = cursorSnap.exists
      ? blockPointFromFields(cursorSnap.get("height"), cursorSnap.get("slot"), cursorSnap.get("blockHash"))
      : null;
    const mirror = runSnap.exists
      ? blockPointFromFields(runSnap.get("blockHeight"), runSnap.get("blockSlot"), runSnap.get("blockHash"))
      : null;
    const stored = resumeBlockPoint(cursor, mirror);
    if (stored === "unreadable") return { applied: false, point: BLOCK_CURSOR_ORIGIN };
    const next = applyBlockPoint(stored, proposed);
    if (!next) return { applied: false, point: stored };
    tx.set(
      cursorRef,
      { height: next.height, slot: next.slot, blockHash: next.blockHash, updatedAt: Date.now() },
      { merge: true },
    );
    if (runSnap.exists) {
      tx.set(
        runRef,
        { blockHeight: next.height, blockSlot: next.slot, blockHash: next.blockHash },
        { merge: true },
      );
    }
    return { applied: true, point: next };
  });
}

/** One collection write per policy per block. Returns the epoch captured for finish-policy. */
export async function notePolicyMintHandoff(policyId: string, chain?: ChainId): Promise<number | null> {
  const db = await firestore();
  if (!db) return null;
  const desk = resolveChain(chain);
  const ref = db.collection(COLLECTIONS).doc(catalogDocId(desk, policyId));
  return db.runTransaction(async (tx) => {
    const snap = await tx.get(ref);
    const current = snap.get("catalogEpoch");
    const epoch = bumpCatalogEpoch(typeof current === "number" ? current : undefined);
    tx.set(ref, { catalogEpoch: epoch, assetsComplete: false, updatedAt: Date.now() }, { merge: true });
    return epoch;
  });
}

export async function finishPolicyEpoch(
  policyId: string,
  chain: ChainId,
  capturedEpoch: number,
): Promise<"finished" | "stale" | "retryable"> {
  const retryable = await countRetryableFailuresForPolicy(policyId, chain);
  if (!finishPolicyEpochAllowed(capturedEpoch, capturedEpoch, retryable)) return "retryable";
  const db = await firestore();
  if (!db) return "stale";
  const desk = resolveChain(chain);
  const ref = db.collection(COLLECTIONS).doc(catalogDocId(desk, policyId));
  return db.runTransaction(async (tx) => {
    const snap = await tx.get(ref);
    const status = snap.get("syncStatus");
    if (status === "queued" || status === "processing") return "stale";
    const stored = snap.get("catalogEpoch");
    const storedEpoch = typeof stored === "number" ? stored : 0;
    if (!finishPolicyEpochAllowed(storedEpoch, capturedEpoch, 0)) return "stale";
    tx.set(ref, { assetsComplete: true, updatedAt: Date.now() }, { merge: true });
    return "finished";
  });
}

function shardDoc(chain: ChainId) {
  return `${resolveChain(chain)}-policy-shards`;
}

function emptyShards(): ShardState[] {
  return POLICY_SHARDS.map((shard) => {
    const after = shardScanStart(shard);
    return { ...(after ? { after } : {}), leaseUntil: 0, idleUntil: 0 };
  });
}

function cleanShard(row: ShardState): ShardState {
  return {
    leaseUntil: row.leaseUntil ?? 0,
    idleUntil: row.idleUntil ?? 0,
    ...(row.after ? { after: row.after } : {}),
    ...(row.currentPolicy ? { currentPolicy: row.currentPolicy } : {}),
  };
}

function mergeShards(
  stored?: Array<Partial<ShardState> | undefined>,
): ShardState[] {
  return emptyShards().map((row, index) => {
    const extra = stored?.[index];
    if (!extra) return row;
    return {
      after: extra.after ?? row.after,
      leaseUntil: extra.leaseUntil ?? 0,
      idleUntil: extra.idleUntil ?? 0,
      currentPolicy: extra.currentPolicy,
    };
  });
}

async function loadShards(chain: ChainId): Promise<ShardState[]> {
  const db = await firestore();
  if (!db) return emptyShards();
  const snap = await db.collection(INDEX).doc(shardDoc(chain)).get();
  const stored = (
    snap.data() as { shards?: Array<Partial<ShardState>> } | undefined
  )?.shards;
  return mergeShards(stored);
}

async function withDiscover<T>(
  chain: ChainId,
  update: (map: Record<string, AddrCursor>) => {
    map: Record<string, AddrCursor>;
    result: T;
  },
): Promise<T> {
  const db = await firestore();
  if (!db) return update({}).result;
  const ref = db.collection(INDEX).doc(discoverDoc(chain));
  return db.runTransaction(async (tx) => {
    const snap = await tx.get(ref);
    const current =
      (snap.data() as { addresses?: Record<string, AddrCursor> } | undefined)
        ?.addresses ?? {};
    const { map, result } = update(current);
    // Replace the map. set+merge deep-merges nested address fields, so a
    // dropped marketWindow (stall heal, finished window) would stay pending.
    if (map !== current) {
      if (snap.exists) tx.update(ref, { addresses: map });
      else tx.set(ref, { addresses: map });
    }
    return result;
  });
}

export async function claimDiscoverWork(
  chain: ChainId,
  addresses: string[],
  limit: number,
  now = Date.now(),
): Promise<Array<{ address: string; cursor: number }>> {
  return withDiscover(chain, (map) => {
    const claimed = claimDiscover(addresses, map, now, limit);
    return { map: claimed.map, result: claimed.claimed };
  });
}

export async function beginDiscoverCursor(
  chain: ChainId,
  address: string,
  cursor: number,
  now = Date.now(),
): Promise<
  { status: "owned" | "stale" | "wait" } | { status: "heal"; cursor: number }
> {
  return withDiscover<
    { status: "owned" | "stale" | "wait" } | { status: "heal"; cursor: number }
  >(chain, (map) => {
    const row = map[address];
    if (row?.cursor === cursor) {
      if (!shouldRenewLease(row.leaseUntil, now)) {
        return { map, result: { status: "owned" as const } };
      }
      return {
        map: { ...map, [address]: { ...row, leaseUntil: now + LEASE_MS } },
        result: { status: "owned" as const },
      };
    }
    if (row && row.cursor < cursor && !row.caughtUp)
      return { map, result: { status: "wait" as const } };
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
): Promise<{
  nextDiscover?: { address: string; cursor: number };
}> {
  return withDiscover(chain, (map) => {
    const applied = advanceDiscover(
      addresses,
      map,
      address,
      nextCursor,
      caughtUp,
      now,
    );
    return {
      map: applied.map,
      result: {
        nextDiscover: applied.nextDiscover,
      },
    };
  });
}

export async function fetchMarketWindow(
  chain: ChainId,
  address: string,
): Promise<MarketWindowState | null> {
  const map = await readDiscoverAddresses(chain);
  const raw = map[address]?.marketWindow;
  if (
    !raw ||
    typeof raw.pending !== "number" ||
    typeof raw.createdAfter !== "number" ||
    typeof raw.createdBefore !== "number"
  ) {
    return null;
  }
  return raw;
}

export async function beginMarketWindow(
  chain: ChainId,
  address: string,
  window: MarketWindowState,
  now = Date.now(),
): Promise<void> {
  await withDiscover(chain, (map) => {
    const row = map[address] ?? emptyAddr();
    return {
      map: {
        ...map,
        [address]: { ...row, marketWindow: window, marketUpdatedAt: now },
      },
      result: undefined,
    };
  });
}

type MarketWindowFinish = {
  remaining: number;
  window: MarketWindowState | null;
};

export async function finishMarketWindowUnit(
  chain: ChainId,
  address: string,
  now = Date.now(),
): Promise<MarketWindowFinish> {
  return withDiscover<MarketWindowFinish>(chain, (map) => {
    const row = map[address];
    const raw = row?.marketWindow;
    if (!row || !raw || raw.pending <= 0) {
      return { map, result: { remaining: 0, window: null } };
    }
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
      map: {
        ...map,
        [address]: { ...row, marketWindow: window, marketUpdatedAt: now },
      },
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

export async function touchMarketLease(
  chain: ChainId,
  address: string,
  now = Date.now(),
): Promise<void> {
  await withDiscover(chain, (map) => {
    const row = map[address];
    if (!row) return { map, result: undefined };
    return {
      map: { ...map, [address]: { ...row, marketLeaseUntil: now + LEASE_MS } },
      result: undefined,
    };
  });
}

export async function advanceMarketCursor(
  chain: ChainId,
  address: string,
  kind: MarketKind,
  nextCursor: number,
  caughtUp: boolean,
  now = Date.now(),
): Promise<{ address: string; kind: MarketKind; cursor: number } | undefined> {
  const addresses = chain === "cardano" ? marketWatchAddresses() : [];
  return withDiscover(chain, (map) => {
    const applied = advanceMarket(
      map,
      addresses,
      address,
      kind,
      nextCursor,
      caughtUp,
      now,
    );
    return { map: applied.map, result: applied.next };
  });
}

export async function readDiscoverAddresses(
  chain: ChainId,
): Promise<Record<string, AddrCursor>> {
  const db = await firestore();
  if (!db) return {};
  const snap = await db.collection(INDEX).doc(discoverDoc(chain)).get();
  return (
    (snap.data() as { addresses?: Record<string, AddrCursor> } | undefined)
      ?.addresses ?? {}
  );
}

export async function isMarketIndexerInProcess(
  chain: ChainId,
  addresses: string[],
  now = Date.now(),
): Promise<boolean> {
  const map = await readDiscoverAddresses(chain);
  return marketIndexerInProcess(addresses, map, now);
}

export async function isMarketIndexerAtCapacity(
  chain: ChainId,
  addresses: string[],
  now = Date.now(),
): Promise<boolean> {
  const map = await readDiscoverAddresses(chain);
  return marketIndexerAtCapacity(addresses, map, now);
}

export async function prepareMarketWork(
  chain: ChainId,
  addresses: string[],
  now = Date.now(),
): Promise<void> {
  await withDiscover(chain, (map) => {
    let next = ensureMarketAddresses(addresses, map);
    next = restartMarketIfIdle(addresses, next);
    return { map: next, result: undefined };
  });
}

export async function detectMarketStalls(
  chain: ChainId,
  addresses: string[],
  now = Date.now(),
): Promise<MarketStallReport> {
  const report = await withDiscover(chain, (map) => {
    const { map: next, report: stallReport } = releaseMarketStallsFromState(
      addresses,
      map,
      now,
    );
    return { map: next, result: stallReport };
  });
  if (report.released > 0) {
    console.warn(
      `[indexer] chain=${chain} releasedMarketStalls=${report.released} addresses=${report.addresses.join(",")}`,
    );
  }
  return report;
}

export async function claimMarketWork(
  chain: ChainId,
  addresses: string[],
  now = Date.now(),
): Promise<Array<{ address: string; kind: MarketKind; cursor: number }>> {
  return withDiscover(chain, (map) => {
    const claimed = claimMarketsParallel(addresses, map, now, MARKET_PARALLEL);
    return { map: claimed.map, result: claimed.claimed };
  });
}

export async function beginMarketCursor(
  chain: ChainId,
  address: string,
  kind: MarketKind,
  cursor: number,
  now = Date.now(),
): Promise<
  | { status: "owned" | "stale" | "wait" }
  | { status: "heal"; kind: MarketKind; cursor: number }
> {
  return withDiscover<
    | { status: "owned" | "stale" | "wait" }
    | { status: "heal"; kind: MarketKind; cursor: number }
  >(chain, (map) => {
    const row = map[address];
    if (!row || row.market === "wait" || row.market === "done") {
      return { map, result: { status: "stale" as const } };
    }
    if (row.market === kind && row.marketCursor === cursor) {
      if (!shouldRenewLease(row.marketLeaseUntil, now)) {
        return { map, result: { status: "owned" as const } };
      }
      return {
        map: {
          ...map,
          [address]: { ...row, marketLeaseUntil: now + LEASE_MS },
        },
        result: { status: "owned" as const },
      };
    }
    if (row.market === kind && row.marketCursor < cursor)
      return { map, result: { status: "wait" as const } };
    if (row.marketLeaseUntil <= now) {
      return {
        map: {
          ...map,
          [address]: { ...row, marketLeaseUntil: now + LEASE_MS },
        },
        result: {
          status: "heal" as const,
          kind: row.market,
          cursor: row.marketCursor,
        },
      };
    }
    return { map, result: { status: "stale" as const } };
  });
}

async function withShards<T>(
  chain: ChainId,
  update: (shards: ShardState[]) => { shards: ShardState[]; result: T },
): Promise<T> {
  const db = await firestore();
  if (!db) return update(emptyShards()).result;
  const ref = db.collection(INDEX).doc(shardDoc(chain));
  return db.runTransaction(async (tx) => {
    const snap = await tx.get(ref);
    const stored = (
      snap.data() as { shards?: Array<Partial<ShardState>> } | undefined
    )?.shards;
    const current = mergeShards(stored);
    const { shards, result } = update(current);
    if (shards !== current)
      tx.set(ref, { shards: shards.map(cleanShard) }, { merge: true });
    return result;
  });
}

export async function policyShardsReady(
  chain: ChainId,
  now = Date.now(),
): Promise<PolicyShard[]> {
  const shards = await loadShards(chain);
  return POLICY_SHARDS.filter(
    (shard) =>
      shards[shard]!.leaseUntil <= now && shards[shard]!.idleUntil <= now,
  );
}

export async function countLeasedPolicyShards(
  chain: ChainId,
  now = Date.now(),
): Promise<number> {
  const shards = await loadShards(chain);
  return shards.filter((row) => row.leaseUntil > now).length;
}

/** Gate mint discover when policy shards cannot accept handoff (all leased or all in idle cooldown). */
export function canEnqueueDiscoverFromState(
  shards: PolicyShardState[],
  now: number,
): boolean {
  const leased = shards.filter((row) => row.leaseUntil > now).length;
  if (leased >= POLICY_SHARD_COUNT) return false;
  const ready = shards.filter(
    (row) => row.leaseUntil <= now && row.idleUntil <= now,
  ).length;
  if (ready > 0) return true;
  return countOrphanedPolicyShards(shards, now) > 0;
}

export async function canEnqueueDiscover(
  chain: ChainId,
  now = Date.now(),
): Promise<boolean> {
  const shards = await loadShards(chain);
  return canEnqueueDiscoverFromState(shards, now);
}

/** Release a shard lease when policy sync has not progressed for too long. */
export const POLICY_STALL_MS = 2 * 60 * 60 * 1000;

export type PolicyShardState = {
  after?: string;
  leaseUntil: number;
  idleUntil: number;
  currentPolicy?: string;
};

/** Orphan: currentPolicy set but lease expired (queue failure / 429 tail). */
export function isOrphanedPolicyShard(state: PolicyShardState, now: number): boolean {
  return Boolean(state.currentPolicy && state.leaseUntil <= now && state.idleUntil <= now);
}

export function countOrphanedPolicyShards(shards: PolicyShardState[], now: number): number {
  return shards.filter((row) => isOrphanedPolicyShard(row, now)).length;
}

export function isChainIndexerBlockedFromState(
  shards: PolicyShardState[],
  discoverRows: { leaseUntil: number }[],
  now: number,
): boolean {
  if (shards.some((row) => row.leaseUntil > now || row.idleUntil > now)) return true;
  return discoverRows.some((row) => row.leaseUntil > now);
}

export type PolicyStallReport = {
  released: number;
  orphaned: number;
};

export async function releaseStalledPolicyShard(
  chain: ChainId,
  shard: PolicyShard,
  now = Date.now(),
): Promise<boolean> {
  const state = (await loadShards(chain))[shard]!;
  if (!state.currentPolicy || state.leaseUntil <= now) return false;
  const held = await fetchCollection(state.currentPolicy, chain);
  if (!held) return false;
  if (held.syncStatus !== "queued" && held.syncStatus !== "processing") return false;
  const db = await firestore();
  if (!db) return false;
  const snap = await db.collection(COLLECTIONS).doc(catalogDocId(chain, state.currentPolicy)).get();
  const updatedAt = typeof snap.data()?.updatedAt === "number" ? snap.data()!.updatedAt : 0;
  if (!updatedAt || now - updatedAt < POLICY_STALL_MS) return false;
  await releasePolicyShardLease(chain, shard);
  await clearStuckCollectionSync(state.currentPolicy, chain);
  return true;
}

export async function detectPolicyStalls(
  chain: ChainId,
  now = Date.now(),
): Promise<PolicyStallReport> {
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

/** One sync per shard. Fails when another policy already holds the lease. */
export async function claimPolicySync(
  chain: ChainId,
  shard: PolicyShard,
  policyId: string,
  now = Date.now(),
  force = false,
): Promise<boolean> {
  return withShards(chain, (shards) => {
    const row = shards[shard]!;
    if (
      !force &&
      row.leaseUntil > now &&
      row.currentPolicy &&
      row.currentPolicy !== policyId
    ) {
      return { shards, result: false };
    }
    const next = shards.slice();
    next[shard] = {
      ...row,
      currentPolicy: policyId,
      leaseUntil: now + LEASE_MS,
    };
    return { shards: next, result: true };
  });
}

export async function touchPolicyLease(
  chain: ChainId,
  shard: PolicyShard,
  policyId: string,
  now = Date.now(),
): Promise<void> {
  await claimPolicySync(chain, shard, policyId, now);
}

/** Policy window finished. The next seek starts after this id. */
export async function finishPolicyShard(
  chain: ChainId,
  shard: PolicyShard,
  policyId: string,
): Promise<void> {
  await withShards(chain, (shards) => {
    const next = shards.slice();
    next[shard] = {
      ...next[shard]!,
      after: policyId,
      currentPolicy: undefined,
      leaseUntil: 0,
    };
    return { shards: next, result: undefined };
  });
}

/** Drop a shard lease without moving the seek cursor (manual collection resync). */
export async function releasePolicyShardLease(
  chain: ChainId,
  shard: PolicyShard,
): Promise<void> {
  await withShards(chain, (shards) => {
    const next = shards.slice();
    next[shard] = {
      ...next[shard]!,
      currentPolicy: undefined,
      leaseUntil: 0,
    };
    return { shards: next, result: undefined };
  });
}

export async function idlePolicyShard(
  chain: ChainId,
  shard: PolicyShard,
  now = Date.now(),
): Promise<void> {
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

export async function readPolicyShard(
  chain: ChainId,
  shard: PolicyShard,
): Promise<ShardState> {
  const shards = await loadShards(chain);
  return shards[shard]!;
}

/** Discover saw a policy while its shard was idle. Returns true when a seek should be queued. */
export async function wakePolicyShard(
  chain: ChainId,
  policyId: string,
  now = Date.now(),
): Promise<PolicyShard | null> {
  const shard = policyShard(policyId);
  return withShards(chain, (shards) => {
    const row = shards[shard]!;
    if (row.leaseUntil > now || row.idleUntil <= now)
      return { shards, result: null };
    const next = shards.slice();
    next[shard] = { ...row, idleUntil: 0 };
    return { shards: next, result: shard };
  });
}

/** Clear in-flight leases so a paused run can resume from saved cursors. */
export async function releaseIndexerLocks(
  chain: ChainId,
  now = Date.now(),
): Promise<{ addresses: number; shards: number; runId?: string; chainRunId?: string; marketRunId?: string }> {
  const db = await firestore();
  if (!db) return { addresses: 0, shards: 0 };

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
      return {
        ...row,
        leaseUntil: 0,
        idleUntil: 0,
        currentPolicy: undefined,
      };
    });
    return { shards: next, result: undefined };
  });

  const chainRun = await fetchChainRun(chain);
  if (chainRun) {
    await persistRun({ ...chainRun, updatedAt: now }, "chain");
  }
  const marketRun = await fetchMarketRun(chain);
  if (marketRun) {
    await persistRun({ ...marketRun, updatedAt: now }, "market");
  }

  return {
    addresses,
    shards,
    runId: chainRun?.runId ?? marketRun?.runId,
    chainRunId: chainRun?.runId,
    marketRunId: marketRun?.runId,
  };
}

export type MarketIndexerResetReport = {
  chain: ChainId;
  wasInProcess: boolean;
  marketRunId?: string;
  addressesReset: number;
  watchAddresses: number;
  cursorReset: boolean;
};

/**
 * Clear stale market pipeline state so cron can enqueue again after queue
 * consumers were removed. Preserves runId and queueGeneration on market-run.
 */
export async function resetMarketIndexerState(
  chain: ChainId,
  watchAddresses: string[],
  now = Date.now(),
): Promise<MarketIndexerResetReport> {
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

export type ChainIndexerResetReport = {
  chain: ChainId;
  wasBlocked: boolean;
  chainRunId?: string;
  shardsReset: number;
  discoverLeasesCleared: number;
  mintDiscoverState: MintDiscoverState;
};

/** True while a policy shard holds an active sync lease (cron should skip). */
export async function isChainIndexerInProcess(
  chain: ChainId,
  now = Date.now(),
): Promise<boolean> {
  const shards = await loadShards(resolveChain(chain));
  return shards.some((row) => row.leaseUntil > now);
}

/** True when policy shards or catalog discover leases block chain cron work. */
export async function isChainIndexerBlocked(
  chain: ChainId,
  now = Date.now(),
): Promise<boolean> {
  const shards = await loadShards(resolveChain(chain));
  const map = await readDiscoverAddresses(chain);
  return isChainIndexerBlockedFromState(shards, Object.values(map), now);
}

/**
 * Clear stale chain pipeline state after queue consumers were removed.
 * Preserves runId, queueGeneration, mint-discover offset, and policy seek cursors.
 * Does not modify market fields on discover addresses.
 */
export async function resetChainIndexerState(
  chain: ChainId,
  now = Date.now(),
): Promise<ChainIndexerResetReport> {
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
      return {
        ...row,
        leaseUntil: 0,
        idleUntil: 0,
        currentPolicy: undefined,
      };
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

  return {
    chain: desk,
    wasBlocked,
    chainRunId: chainRun?.runId,
    shardsReset,
    discoverLeasesCleared,
    mintDiscoverState,
  };
}
