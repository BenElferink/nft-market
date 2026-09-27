import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import type { Firestore, QueryDocumentSnapshot } from "firebase-admin/firestore";
import { catalogDocId, indexStateDocId, parseChainParam, type ChainId } from "@aggro/types";
import { firebaseConfigured, requireFirestore } from "./firebase.ts";
import { loadIndexerEnv } from "./load-env.ts";

const DEFAULT_CHAIN: ChainId = "cardano";
const PAGE = 80;
const CATALOG = ["collections", "listings", "offers", "sales", "assets"] as const;
const INDEX = "index";

export type MigrateChainIdsResult = {
  projectId: string;
  collections: { copied: number; deleted: number; stamped: number };
  listings: { copied: number; deleted: number; stamped: number };
  offers: { copied: number; deleted: number; stamped: number };
  sales: { copied: number; deleted: number; stamped: number };
  assets: { copied: number; deleted: number; stamped: number };
  index: { copied: number };
};

function firestoreDocId(id: string): string {
  return id.replaceAll("/", "_").slice(0, 1500);
}

/** Null when the Firestore id is already `{chain}:…`. */
export function namespacedCatalogId(id: string, chain: ChainId = DEFAULT_CHAIN): string | null {
  const idx = id.indexOf(":");
  if (idx > 0 && parseChainParam(id.slice(0, idx))) return null;
  return firestoreDocId(catalogDocId(chain, id));
}

export function namespacedIndexId(kind: "run" | "cursor" | "home", chain: ChainId = DEFAULT_CHAIN): string {
  return indexStateDocId(kind, chain);
}

function emptyCounts() {
  return { copied: 0, deleted: 0, stamped: 0 };
}

export async function migrateChainDocIds(chain: ChainId = DEFAULT_CHAIN): Promise<MigrateChainIdsResult> {
  const db = await requireFirestore();
  if (!db) throw new Error("Firebase Admin env is missing (FIREBASE_PROJECT_ID / CLIENT_EMAIL / PRIVATE_KEY).");
  const projectId = process.env.FIREBASE_PROJECT_ID ?? "";
  const result: MigrateChainIdsResult = {
    projectId,
    collections: emptyCounts(),
    listings: emptyCounts(),
    offers: emptyCounts(),
    sales: emptyCounts(),
    assets: emptyCounts(),
    index: { copied: 0 },
  };

  result.collections = await migrateCatalogCollection(db, "collections", chain);
  result.listings = await migrateCatalogCollection(db, "listings", chain);
  result.offers = await migrateCatalogCollection(db, "offers", chain);
  result.sales = await migrateCatalogCollection(db, "sales", chain);
  result.assets = await migrateCatalogCollection(db, "assets", chain);
  result.index.copied = await migrateIndexSingletons(db, chain);
  return result;
}

async function migrateCatalogCollection(
  db: Firestore,
  name: (typeof CATALOG)[number],
  chain: ChainId,
): Promise<{ copied: number; deleted: number; stamped: number }> {
  const counts = emptyCounts();
  let last: QueryDocumentSnapshot | undefined;
  for (;;) {
    let query = db.collection(name).orderBy("__name__").limit(PAGE);
    if (last) query = query.startAfter(last);
    const snap = await query.get();
    if (snap.empty) break;
    last = snap.docs[snap.docs.length - 1];

    const moves: Array<{
      source: QueryDocumentSnapshot;
      destId: string;
    }> = [];
    const stamps: QueryDocumentSnapshot[] = [];
    for (const doc of snap.docs) {
      const destId = namespacedCatalogId(doc.id, chain);
      if (!destId) {
        if (doc.get("chain") !== chain) stamps.push(doc);
        continue;
      }
      moves.push({ source: doc, destId });
    }
    if (!moves.length && !stamps.length) continue;

    const destRefs = moves.map(({ destId }) => db.collection(name).doc(destId));
    const destSnaps = destRefs.length ? await db.getAll(...destRefs) : [];
    const batch = db.batch();
    moves.forEach((move, i) => {
      const dest = destSnaps[i]!;
      const data = { ...move.source.data(), chain };
      if (!dest.exists) {
        batch.set(dest.ref, data);
        counts.copied += 1;
      } else if (dest.get("chain") !== chain) {
        batch.set(dest.ref, { chain }, { merge: true });
        counts.stamped += 1;
      }
      batch.delete(move.source.ref);
      counts.deleted += 1;
    });
    for (const doc of stamps) {
      batch.set(doc.ref, { chain }, { merge: true });
      counts.stamped += 1;
    }
    await batch.commit();
  }
  return counts;
}

async function migrateIndexSingletons(db: Firestore, chain: ChainId): Promise<number> {
  let copied = 0;
  for (const kind of ["run", "cursor", "home"] as const) {
    const legacy = db.collection(INDEX).doc(kind);
    const namespaced = db.collection(INDEX).doc(namespacedIndexId(kind, chain));
    const [from, to] = await db.getAll(legacy, namespaced);
    if (!from.exists || to.exists) continue;
    const data = from.data();
    if (!data) continue;
    await namespaced.set({ ...data, chain });
    copied += 1;
  }
  return copied;
}

async function main(): Promise<void> {
  loadIndexerEnv();
  if (!firebaseConfigured()) {
    console.error("Firebase Admin env is missing (FIREBASE_PROJECT_ID / CLIENT_EMAIL / PRIVATE_KEY).");
    process.exit(1);
  }
  const result = await migrateChainDocIds();
  console.log(JSON.stringify(result, null, 2));
}

const entry = process.argv[1] ? resolve(process.argv[1]) : "";
if (entry === fileURLToPath(import.meta.url)) {
  await main();
}
