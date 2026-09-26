import type { Listing, Offer, Sale, CollectionRecord } from "@aggro/types";
import type { Catalog } from "./seed.ts";
import { toShellCatalog } from "./shell.ts";

const COLLECTIONS = "collections";
const ASSETS = "assets";
const CHAIN_SNAPSHOT = "chain/snapshot";
const MEDIA = "media";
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
  /** Units whose Blockfrost `/assets` payload was already applied (or found empty). */
  metaUnits: Record<string, true>;
  /** Per-script historic tx page. `done` means the address has no older pages. */
  addressTx: Record<string, { page: number; lastHash: string; done?: boolean }>;
};

export type AssetRecord = {
  listing: Listing | null;
  offers: Offer[];
  sales: Sale[];
};

export function emptyIndexCursor(): IndexCursor {
  return { metaUnits: {}, addressTx: {} };
}

export async function persistCollection(record: CollectionRecord): Promise<void> {
  const db = await firestore();
  if (!db) return;
  await db.collection(COLLECTIONS).doc(record.policyId).set(JSON.parse(JSON.stringify(record)));
}

export async function fetchCollections(): Promise<CollectionRecord[]> {
  const db = await firestore();
  if (!db) return [];
  const snap = await db.collection(COLLECTIONS).get();
  return snap.docs.map((doc) => doc.data() as CollectionRecord);
}

function jsonClone<T>(value: T): T {
  return JSON.parse(JSON.stringify(value)) as T;
}

async function saveJsonFile(path: string, payload: unknown): Promise<boolean> {
  const store = await bucket();
  if (!store) return false;
  await store.file(path).save(Buffer.from(JSON.stringify(payload)), {
    contentType: "application/json",
    resumable: false,
  });
  return true;
}

async function loadJsonFile<T>(path: string): Promise<T | null> {
  const store = await bucket();
  if (!store) return null;
  try {
    const [buf] = await store.file(path).download();
    return JSON.parse(buf.toString("utf8")) as T;
  } catch {
    return null;
  }
}

export async function persistChainSnapshot(catalog: Catalog): Promise<void> {
  const payload = jsonClone({
    listings: catalog.listings,
    offers: catalog.offers,
    sales: catalog.sales,
    collections: catalog.collections,
    listingCount: catalog.listings.length,
    offerCount: catalog.offers.length,
    updatedAt: Date.now(),
  });
  const shell = jsonClone(toShellCatalog(catalog));
  const stored = await saveJsonFile("chain/snapshot.json", payload);
  if (stored) {
    await saveJsonFile("chain/shell.json", shell);
    return;
  }
  const db = await firestore();
  if (!db) return;
  await db.doc(CHAIN_SNAPSHOT).set(payload);
}

export async function fetchChainSnapshot(): Promise<Partial<Catalog> | null> {
  const fromStore = await loadJsonFile<Partial<Catalog>>("chain/snapshot.json");
  if (fromStore) return fromStore;
  const db = await firestore();
  if (!db) return null;
  const snap = await db.doc(CHAIN_SNAPSHOT).get();
  if (!snap.exists) return null;
  return snap.data() as Partial<Catalog>;
}

export async function fetchChainShell(): Promise<Partial<Catalog> | null> {
  const shell = await loadJsonFile<Partial<Catalog>>("chain/shell.json");
  if (shell) return shell;
  const full = await fetchChainSnapshot();
  if (!full) return null;
  return toShellCatalog({
    listings: full.listings ?? [],
    offers: full.offers ?? [],
    collections: full.collections ?? [],
    sales: full.sales ?? [],
    listingCount: full.listingCount,
    offerCount: full.offerCount,
  });
}

export async function persistIndexCursor(cursor: IndexCursor): Promise<void> {
  await saveJsonFile("chain/cursor.json", cursor);
}

export async function fetchIndexCursor(): Promise<IndexCursor | null> {
  const stored = await loadJsonFile<IndexCursor>("chain/cursor.json");
  if (!stored) return null;
  return {
    metaUnits: stored.metaUnits ?? {},
    addressTx: stored.addressTx ?? {},
  };
}

export async function persistAssetRecords(records: Map<string, AssetRecord>): Promise<number> {
  const db = await firestore();
  if (!db || records.size === 0) return 0;
  const entries = [...records.entries()];
  let written = 0;
  for (let i = 0; i < entries.length; i += FIRESTORE_BATCH) {
    const batch = db.batch();
    const slice = entries.slice(i, i + FIRESTORE_BATCH);
    for (const [unit, record] of slice) {
      batch.set(db.collection(ASSETS).doc(unit.toLowerCase()), jsonClone(record));
    }
    await batch.commit();
    written += slice.length;
  }
  return written;
}

export async function fetchAssetRecord(unit: string): Promise<AssetRecord | null> {
  const db = await firestore();
  if (!db) return null;
  const snap = await db.collection(ASSETS).doc(unit.toLowerCase()).get();
  if (!snap.exists) return null;
  return snap.data() as AssetRecord;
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
  assets: number;
  media: number;
  files: number;
}> {
  const collections = await deleteCollectionDocs(COLLECTIONS);
  const assets = await deleteCollectionDocs(ASSETS);
  const media = await deleteCollectionDocs(MEDIA);
  const db = await firestore();
  if (db) {
    await db.doc(CHAIN_SNAPSHOT).delete().catch(() => undefined);
  }
  let files = 0;
  const store = await bucket();
  if (store) {
    const [listed] = await store.getFiles({ autoPaginate: true });
    for (const file of listed) {
      await file.delete({ ignoreNotFound: true });
      files += 1;
    }
  }
  return { collections, assets, media, files };
}
