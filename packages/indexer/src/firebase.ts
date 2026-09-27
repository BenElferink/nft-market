import type { WriteBatch } from "firebase-admin/firestore";
import { latestMintImageFromAssets, type CollectionRecord, type Listing, type Offer, type Sale } from "@aggro/types";
import type { AssetMetadata } from "./metadata.ts";
import { collectionStub, mergeCollectionCms, mergeCollectionDerived, type CollectionDerived } from "./collections.ts";
import { sellerStakeOf } from "./stake.ts";
import type { RankedCollection } from "./top-sold.ts";

const COLLECTIONS = "collections";
const LISTINGS = "listings";
const OFFERS = "offers";
const SALES = "sales";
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
        process.env.FIREBASE_STORAGE_BUCKET || process.env.NEXT_PUBLIC_FIREBASE_STORAGE_BUCKET,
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
};

export type IndexRunPhase = "catalog" | "listings" | "sales" | "rollup" | "done";

export type IndexRun = {
  runId: string;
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
  policyId?: string;
  assetName?: string;
  complete?: boolean;
  fetchedAt: number;
  /** Kupo unspent `created_at.slot_no` when first indexed (mint slot if never moved). */
  createdAtSlot?: number;
};

export type HomeWindows<T> = { 1: T; 7: T; 30: T };

export type HomeRollup = {
  listingCount: number;
  offerCount: number;
  collectionBidCount: number;
  listings: Listing[];
  offers: Offer[];
  sales: Sale[];
  collections: CollectionRecord[];
  topSold: HomeWindows<Sale[]>;
  topCollections: HomeWindows<RankedCollection[]>;
  updatedAt: number;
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

function numPrice(lovelace: string): number {
  const n = Number(lovelace);
  return Number.isFinite(n) ? n : 0;
}

export function listingDocFrom(listing: Listing, runId: string, needsMeta: boolean): ListingDoc {
  const listedAtMs = listing.listedAt ? Date.parse(listing.listedAt) : Date.now();
  const stake = sellerStakeOf(listing.seller);
  return jsonClone({
    ...listing,
    runId,
    unit: listing.asset.unit,
    needsMeta,
    priceNum: numPrice(listing.priceLovelace),
    listedAtMs: Number.isFinite(listedAtMs) ? listedAtMs : Date.now(),
    ...(stake ? { sellerStake: stake } : {}),
  });
}

export function listingFromDoc(data: ListingDoc): Listing {
  const { runId: _r, unit: _u, needsMeta: _n, priceNum: _p, listedAtMs: _m, sellerStake: _s, ...listing } =
    data;
  return listing;
}

function offerFromDoc(data: OfferDoc): Offer {
  const { runId: _r, unit: _u, ...offer } = data;
  return offer;
}

function saleFromDoc(data: SaleDoc): Sale {
  const { unit: _u, soldAtMs: _s, ...sale } = data;
  return sale;
}

function offerDocFrom(offer: Offer, runId: string): OfferDoc {
  return jsonClone({
    ...offer,
    runId,
    unit: offer.kind === "asset" && offer.assetName ? `${offer.policyId}${offer.assetName}` : "",
  });
}

function saleDocFrom(sale: Sale): SaleDoc {
  const soldAtMs = Date.parse(sale.soldAt);
  return jsonClone({
    ...sale,
    unit: sale.asset.unit,
    soldAtMs: Number.isFinite(soldAtMs) ? soldAtMs : Date.now(),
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

export async function fetchCollection(policyId: string): Promise<CollectionRecord | null> {
  const db = await firestore();
  if (!db) return null;
  const snap = await db.collection(COLLECTIONS).doc(policyId.toLowerCase()).get();
  if (!snap.exists) return null;
  return snap.data() as CollectionRecord;
}

export async function fetchCollectionsByPolicyPrefix(
  prefix: string,
  limit = 8,
): Promise<CollectionRecord[]> {
  const id = prefix.trim().toLowerCase();
  if (!/^[0-9a-f]{8,56}$/.test(id)) return [];
  const db = await firestore();
  if (!db) return [];
  const snap = await db
    .collection(COLLECTIONS)
    .orderBy("__name__")
    .startAt(id)
    .endAt(`${id}\uf8ff`)
    .limit(limit)
    .get();
  return snap.docs.map((doc) => collectionFromData(doc.id, doc.data() as Partial<CollectionRecord>));
}

export async function fetchAssetsByUnitPrefix(prefix: string, limit = 8): Promise<AssetMetaDoc[]> {
  const id = prefix.trim().toLowerCase();
  if (!/^[0-9a-f]{8,184}$/.test(id)) return [];
  const db = await firestore();
  if (!db) return [];
  const snap = await db
    .collection(ASSETS)
    .orderBy("__name__")
    .startAt(id)
    .endAt(`${id}\uf8ff`)
    .limit(limit)
    .get();
  return snap.docs.map((doc) => doc.data() as AssetMetaDoc);
}

export async function fetchCollections(): Promise<CollectionRecord[]> {
  const db = await firestore();
  if (!db) return [];
  const snap = await db.collection(COLLECTIONS).get();
  return snap.docs.map((doc) => doc.data() as CollectionRecord);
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
  "onChainAssetCount",
  "metadataStandard",
  "policyLocked",
] as const;

function collectionFromData(id: string, data: Partial<CollectionRecord> | undefined): CollectionRecord {
  return {
    policyId: data?.policyId || id,
    chain: data?.chain,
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
    onChainAssetCount: data?.onChainAssetCount,
    metadataStandard: data?.metadataStandard,
    policyLocked: data?.policyLocked,
  };
}

/** Storefront catalog fields only — skips indexer cursors and etags. */
export async function fetchCollectionCatalog(): Promise<CollectionRecord[]> {
  const db = await firestore();
  if (!db) return [];
  const snap = await db.collection(COLLECTIONS).select(...COLLECTION_CATALOG_FIELDS).get();
  return snap.docs.map((doc) => collectionFromData(doc.id, doc.data() as Partial<CollectionRecord>));
}

export async function fetchCollectionsByIds(policyIds: string[]): Promise<CollectionRecord[]> {
  const db = await firestore();
  if (!db || policyIds.length === 0) return [];
  const out: CollectionRecord[] = [];
  for (let i = 0; i < policyIds.length; i += 80) {
    const refs = policyIds.slice(i, i + 80).map((id) => db.collection(COLLECTIONS).doc(id));
    const snaps = await db.getAll(...refs);
    for (const snap of snaps) {
      if (!snap.exists) continue;
      out.push(snap.data() as CollectionRecord);
    }
  }
  return out;
}

export async function persistCollection(record: CollectionRecord): Promise<CollectionRecord> {
  const existing = (await fetchCollection(record.policyId)) ?? undefined;
  const next = mergeCollectionCms(existing, record);
  const db = await firestore();
  if (!db) return next;
  await db.collection(COLLECTIONS).doc(record.policyId).set(jsonClone(next), { merge: true });
  return next;
}

export async function persistCollectionDerived(
  policyId: string,
  derived: Partial<CollectionDerived>,
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const existing = await fetchCollection(policyId);
  if (!existing) return;
  const next = mergeCollectionDerived(existing, derived);
  const { FieldValue } = await import("firebase-admin/firestore");
  const payload: Record<string, unknown> = jsonClone(next);
  if (!next.floorLovelace) payload.floorLovelace = FieldValue.delete();
  if (!next.bestBidLovelace) payload.bestBidLovelace = FieldValue.delete();
  await db.collection(COLLECTIONS).doc(policyId).set(payload, { merge: true });
}

export async function ensureCollections(
  stubs: Array<{ policyId: string; listing?: Listing; sale?: Sale }>,
): Promise<void> {
  const db = await firestore();
  if (!db || stubs.length === 0) return;
  const unique = [...new Map(stubs.map((row) => [row.policyId, row])).values()];
  const missing: CollectionRecord[] = [];
  for (let i = 0; i < unique.length; i += 80) {
    const slice = unique.slice(i, i + 80);
    const refs = slice.map((row) => db.collection(COLLECTIONS).doc(row.policyId));
    const snaps = await db.getAll(...refs);
    snaps.forEach((snap, offset) => {
      if (snap.exists) return;
      const row = slice[offset]!;
      missing.push(collectionStub(row.policyId, row.listing, row.sale));
    });
  }
  await commitChunks(missing, (batch, record) => {
    batch.set(db.collection(COLLECTIONS).doc(record.policyId), jsonClone(record));
  });
}

export async function persistListings(docs: ListingDoc[]): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  return commitChunks(docs, (batch, doc) => {
    batch.set(db.collection(LISTINGS).doc(docId(doc.id)), jsonClone(doc));
  });
}

export async function persistOffers(offers: Offer[], runId: string): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  return commitChunks(offers.map((offer) => offerDocFrom(offer, runId)), (batch, doc) => {
    batch.set(db.collection(OFFERS).doc(docId(doc.id)), doc);
  });
}

export async function persistSales(sales: Sale[]): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  return commitChunks(sales.map(saleDocFrom), (batch, doc) => {
    batch.set(db.collection(SALES).doc(docId(doc.id)), doc);
  });
}

export async function deleteListings(ids: string[]): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  return commitChunks(ids, (batch, id) => {
    batch.delete(db.collection(LISTINGS).doc(docId(id)));
  });
}

export async function deleteOffers(ids: string[]): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  return commitChunks(ids, (batch, id) => {
    batch.delete(db.collection(OFFERS).doc(docId(id)));
  });
}

export async function fetchListing(id: string): Promise<ListingDoc | null> {
  const db = await firestore();
  if (!db) return null;
  const snap = await db.collection(LISTINGS).doc(docId(id)).get();
  if (!snap.exists) return null;
  return snap.data() as ListingDoc;
}

export async function fetchListingDocs(ids: string[]): Promise<Map<string, ListingDoc>> {
  const db = await firestore();
  const out = new Map<string, ListingDoc>();
  if (!db || ids.length === 0) return out;
  const unique = [...new Set(ids)];
  for (let i = 0; i < unique.length; i += 100) {
    const slice = unique.slice(i, i + 100);
    const snaps = await db.getAll(...slice.map((id) => db.collection(LISTINGS).doc(docId(id))));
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

export async function fetchRecentListings(limit: number): Promise<Listing[]> {
  const db = await firestore();
  if (!db) return [];
  return queryMapped<ListingDoc, Listing>(
    () => db.collection(LISTINGS).orderBy("listedAtMs", "desc").limit(limit).get(),
    listingFromDoc,
  );
}

export async function fetchListingsByPolicy(policyId: string, limit = 1_000): Promise<Listing[]> {
  const db = await firestore();
  if (!db) return [];
  const rows = await queryMapped<ListingDoc, Listing>(
    () => db.collection(LISTINGS).where("collectionPolicyId", "==", policyId).limit(limit).get(),
    listingFromDoc,
  );
  return sortListings(rows);
}

export async function fetchListingsByUnit(unit: string): Promise<Listing[]> {
  const db = await firestore();
  if (!db) return [];
  return queryMapped<ListingDoc, Listing>(
    () => db.collection(LISTINGS).where("unit", "==", unit).get(),
    listingFromDoc,
  );
}

export async function fetchListingsBySeller(seller: string, limit = 500): Promise<Listing[]> {
  const db = await firestore();
  if (!db) return [];
  const rows = await queryMapped<ListingDoc, Listing>(
    () => db.collection(LISTINGS).where("seller", "==", seller).limit(limit).get(),
    listingFromDoc,
  );
  return sortListings(rows);
}

export async function fetchListingsByStake(stake: string, limit = 500): Promise<Listing[]> {
  const db = await firestore();
  if (!db) return [];
  const rows = await queryMapped<ListingDoc, Listing>(
    () => db.collection(LISTINGS).where("sellerStake", "==", stake).limit(limit).get(),
    listingFromDoc,
  );
  return sortListings(rows);
}

function sortListings(rows: Listing[]): Listing[] {
  return [...rows].sort((left, right) => Date.parse(right.listedAt ?? "") - Date.parse(left.listedAt ?? ""));
}

export async function fetchListingsNeedingMeta(limit: number): Promise<ListingDoc[]> {
  const db = await firestore();
  if (!db) return [];
  try {
    const snap = await db.collection(LISTINGS).where("needsMeta", "==", true).limit(limit).get();
    return snap.docs.map((doc) => doc.data() as ListingDoc);
  } catch {
    return [];
  }
}

export async function fetchListingsWithOtherRunId(runId: string, limit: number): Promise<ListingDoc[]> {
  const db = await firestore();
  if (!db) return [];
  try {
    const snap = await db.collection(LISTINGS).where("runId", "!=", runId).limit(limit).get();
    return snap.docs.map((doc) => doc.data() as ListingDoc);
  } catch {
    return [];
  }
}

export async function fetchRecentOffers(limit: number): Promise<Offer[]> {
  const db = await firestore();
  if (!db) return [];
  try {
    const snap = await db.collection(OFFERS).limit(limit).get();
    return snap.docs.map((doc) => offerFromDoc(doc.data() as OfferDoc));
  } catch {
    return [];
  }
}

export async function fetchOffersByPolicy(policyId: string, limit = 1_000): Promise<Offer[]> {
  const db = await firestore();
  if (!db) return [];
  return queryMapped<OfferDoc, Offer>(
    () => db.collection(OFFERS).where("policyId", "==", policyId).limit(limit).get(),
    offerFromDoc,
  );
}

export async function fetchOffersByUnit(unit: string): Promise<Offer[]> {
  const db = await firestore();
  if (!db) return [];
  return queryMapped<OfferDoc, Offer>(
    () => db.collection(OFFERS).where("unit", "==", unit).get(),
    offerFromDoc,
  );
}

export async function fetchOffersWithOtherRunId(runId: string, limit: number): Promise<OfferDoc[]> {
  const db = await firestore();
  if (!db) return [];
  try {
    const snap = await db.collection(OFFERS).where("runId", "!=", runId).limit(limit).get();
    return snap.docs.map((doc) => doc.data() as OfferDoc);
  } catch {
    return [];
  }
}

export async function fetchRecentSales(limit: number): Promise<Sale[]> {
  const db = await firestore();
  if (!db) return [];
  return queryMapped<SaleDoc, Sale>(
    () => db.collection(SALES).orderBy("soldAtMs", "desc").limit(limit).get(),
    saleFromDoc,
  );
}

export async function fetchSalesByPolicy(policyId: string, limit = 1_000): Promise<Sale[]> {
  const db = await firestore();
  if (!db) return [];
  const rows = await queryMapped<SaleDoc, Sale>(
    () => db.collection(SALES).where("collectionPolicyId", "==", policyId).limit(limit).get(),
    saleFromDoc,
  );
  return sortSales(rows);
}

export async function fetchSalesByUnit(unit: string): Promise<Sale[]> {
  const db = await firestore();
  if (!db) return [];
  const rows = await queryMapped<SaleDoc, Sale>(
    () => db.collection(SALES).where("unit", "==", unit).get(),
    saleFromDoc,
  );
  return sortSales(rows);
}

function sortSales(rows: Sale[]): Sale[] {
  return [...rows].sort((left, right) => Date.parse(right.soldAt) - Date.parse(left.soldAt));
}

export async function fetchFloorListing(policyId: string): Promise<Listing | null> {
  const listings = await fetchListingsByPolicy(policyId, 1_000);
  let floor: Listing | null = null;
  for (const listing of listings) {
    try {
      const price = BigInt(listing.priceLovelace);
      if (price <= 0n) continue;
      if (!floor || price < BigInt(floor.priceLovelace)) floor = listing;
    } catch {
      // skip
    }
  }
  return floor;
}

export async function fetchAssetMeta(unit: string): Promise<AssetMetaDoc | null> {
  const db = await firestore();
  if (!db) return null;
  const snap = await db.collection(ASSETS).doc(unit.toLowerCase()).get();
  if (!snap.exists) return null;
  return snap.data() as AssetMetaDoc;
}

export async function fetchAssetMetas(units: string[]): Promise<Map<string, AssetMetaDoc>> {
  const db = await firestore();
  const out = new Map<string, AssetMetaDoc>();
  if (!db || units.length === 0) return out;
  const unique = [...new Set(units.map((unit) => unit.toLowerCase()))];
  for (let i = 0; i < unique.length; i += 100) {
    const slice = unique.slice(i, i + 100);
    const snaps = await db.getAll(...slice.map((unit) => db.collection(ASSETS).doc(unit)));
    for (const snap of snaps) {
      if (!snap.exists) continue;
      const data = snap.data() as AssetMetaDoc;
      out.set(data.unit.toLowerCase(), data);
    }
  }
  return out;
}

export async function persistAssetMeta(
  unit: string,
  meta: AssetMetadata & {
    policyId?: string;
    assetName?: string;
    complete?: boolean;
    createdAtSlot?: number;
  },
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const policyId = meta.policyId ?? unit.slice(0, 56);
  const assetName = meta.assetName ?? unit.slice(56);
  const doc: AssetMetaDoc = jsonClone({
    ...meta,
    unit,
    policyId,
    assetName,
    fetchedAt: Date.now(),
  });
  await db.collection(ASSETS).doc(unit.toLowerCase()).set(doc, { merge: true });
}

export async function fetchLatestMintImage(policyId: string): Promise<string> {
  const db = await firestore();
  if (!db) return "";
  try {
    const snap = await db
      .collection(ASSETS)
      .where("policyId", "==", policyId)
      .orderBy("fetchedAt", "desc")
      .limit(32)
      .get();
    return latestMintImageFromAssets(snap.docs.map((doc) => doc.data() as AssetMetaDoc));
  } catch {
    return latestMintImageFromAssets(await fetchAssetsByPolicy(policyId, 80));
  }
}

export async function fetchAssetsByPolicy(policyId: string, limit = 2_000): Promise<AssetMetaDoc[]> {
  const db = await firestore();
  if (!db) return [];
  const query = db.collection(ASSETS).where("policyId", "==", policyId);
  try {
    const snap = await query.orderBy("fetchedAt", "desc").limit(limit).get();
    return snap.docs.map((doc) => doc.data() as AssetMetaDoc);
  } catch {
    try {
      const snap = await query.limit(limit).get();
      return snap.docs.map((doc) => doc.data() as AssetMetaDoc);
    } catch {
      return [];
    }
  }
}

export async function countAssetsByPolicy(policyId: string): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  try {
    const snap = await db.collection(ASSETS).where("policyId", "==", policyId).count().get();
    return snap.data().count;
  } catch {
    return 0;
  }
}

export async function fetchCollectionPage(
  afterPolicyId: string | undefined,
  limit: number,
): Promise<CollectionRecord[]> {
  const db = await firestore();
  if (!db) return [];
  let query = db.collection(COLLECTIONS).orderBy("__name__").limit(limit);
  if (afterPolicyId) query = query.startAfter(afterPolicyId);
  const snap = await query.get();
  return snap.docs.map((doc) => doc.data() as CollectionRecord);
}

export async function persistIndexCursor(cursor: IndexCursor): Promise<void> {
  const db = await firestore();
  if (!db) return;
  await db.collection(INDEX).doc("cursor").set(jsonClone(cursor));
}

export async function fetchIndexCursor(): Promise<IndexCursor | null> {
  const db = await firestore();
  if (!db) return null;
  const snap = await db.collection(INDEX).doc("cursor").get();
  if (!snap.exists) return null;
  const stored = snap.data() as IndexCursor;
  return { addressTx: stored.addressTx ?? {} };
}

export async function persistHome(home: HomeRollup): Promise<void> {
  const db = await firestore();
  if (!db) return;
  await db.collection(INDEX).doc("home").set(jsonClone(home));
}

export async function fetchHome(): Promise<HomeRollup | null> {
  const db = await firestore();
  if (!db) return null;
  const snap = await db.collection(INDEX).doc("home").get();
  if (!snap.exists) return null;
  return snap.data() as HomeRollup;
}

export async function fetchRun(): Promise<IndexRun | null> {
  const db = await firestore();
  if (!db) return null;
  const snap = await db.collection(INDEX).doc("run").get();
  if (!snap.exists) return null;
  return snap.data() as IndexRun;
}

export async function persistRun(run: IndexRun): Promise<void> {
  const db = await firestore();
  if (!db) return;
  await db.collection(INDEX).doc("run").set(jsonClone(run));
}

export async function bumpRun(
  runId: string,
  counts: Partial<
    Pick<IndexRun, "scanned" | "listings" | "offers" | "sales" | "assets" | "metaFetched" | "historicTxs">
  >,
  phase?: IndexRunPhase,
): Promise<void> {
  const db = await firestore();
  if (!db) return;
  const { FieldValue } = await import("firebase-admin/firestore");
  const patch: Record<string, unknown> = { updatedAt: Date.now(), runId };
  if (phase) patch.phase = phase;
  for (const [key, value] of Object.entries(counts)) {
    if (typeof value === "number" && value !== 0) patch[key] = FieldValue.increment(value);
  }
  await db.collection(INDEX).doc("run").set(patch, { merge: true });
}

export async function finishScanAddress(runId: string): Promise<number> {
  return adjustPending(runId, "listingPending");
}

export async function finishCatalogItem(runId: string): Promise<number> {
  return adjustPending(runId, "catalogPending");
}

export async function finishSalesAddress(runId: string): Promise<number> {
  return adjustPending(runId, "salesPending");
}

export async function finishHistoricAddress(runId: string): Promise<number> {
  return adjustPending(runId, "salesPending");
}

async function adjustPending(
  runId: string,
  field: "scanPending" | "historicPending" | "catalogPending" | "listingPending" | "salesPending",
): Promise<number> {
  const db = await firestore();
  if (!db) return -1;
  const ref = db.collection(INDEX).doc("run");
  return db.runTransaction(async (tx) => {
    const snap = await tx.get(ref);
    const data = snap.data() as IndexRun | undefined;
    if (!data || data.runId !== runId) return -1;
    const next = (data[field] ?? 1) - 1;
    tx.update(ref, { [field]: next, updatedAt: Date.now() });
    return next;
  });
}

export async function countDocs(name: "listings" | "offers" | "sales"): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  const snap = await db.collection(name).count().get();
  return snap.data().count;
}

export async function countCollectionBids(): Promise<number> {
  const db = await firestore();
  if (!db) return 0;
  try {
    const snap = await db.collection(OFFERS).where("kind", "==", "collection").count().get();
    return snap.data().count;
  } catch {
    return 0;
  }
}

export async function persistMediaObject(id: string, record: MediaRecord): Promise<void> {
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

export async function fetchMediaObject(id: string): Promise<MediaRecord | null> {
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
  assets: number;
  media: number;
  index: number;
  files: number;
}> {
  const collections = await deleteCollectionDocs(COLLECTIONS);
  const listings = await deleteCollectionDocs(LISTINGS);
  const offers = await deleteCollectionDocs(OFFERS);
  const sales = await deleteCollectionDocs(SALES);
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
  return { collections, listings, offers, sales, assets, media, index, files };
}
