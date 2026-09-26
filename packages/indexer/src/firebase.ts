import type { Catalog } from "./seed.ts";
import type { CollectionRecord } from "@aggro/types";

const COLLECTIONS = "collections";
const CHAIN_SNAPSHOT = "chain/snapshot";
const MEDIA = "media";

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

export async function persistChainSnapshot(catalog: Catalog): Promise<void> {
  const payload = jsonClone({
    listings: catalog.listings,
    offers: catalog.offers,
    sales: catalog.sales,
    updatedAt: Date.now(),
  });
  const body = JSON.stringify(payload);
  const store = await bucket();
  if (store) {
    await store.file("chain/snapshot.json").save(Buffer.from(body), {
      contentType: "application/json",
      resumable: false,
    });
    return;
  }
  const db = await firestore();
  if (!db) return;
  await db.doc(CHAIN_SNAPSHOT).set(payload);
}

export async function fetchChainSnapshot(): Promise<Partial<Catalog> | null> {
  const store = await bucket();
  if (store) {
    try {
      const [buf] = await store.file("chain/snapshot.json").download();
      return JSON.parse(buf.toString("utf8")) as Partial<Catalog>;
    } catch {
      // First run or missing object — try the old Firestore doc.
    }
  }
  const db = await firestore();
  if (!db) return null;
  const snap = await db.doc(CHAIN_SNAPSHOT).get();
  if (!snap.exists) return null;
  return snap.data() as Partial<Catalog>;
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
