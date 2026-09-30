import { loadIndexerEnv } from "./load-env.ts";
import { firebaseConfigured } from "./firebase.ts";
import { indexStateDocId, LIVE_CHAINS, resolveChain } from "@aggro/types";

loadIndexerEnv();

/** Legacy unified-pipeline docs superseded by chain/market split. */
const LEGACY_INDEX_DOC_IDS = ["run", "cursor"] as const;

/** Unprefixed aliases from early split deploy (canonical ids are `cardano-*`). */
const LEGACY_ALIAS_DOC_IDS = ["chain-run", "market-run", "cardano-run"] as const;

/** Operational docs owned by the current indexer (never delete). */
const CURRENT_INDEX_DOC_IDS = new Set([
  ...LIVE_CHAINS.flatMap((chain) => {
    const desk = resolveChain(chain);
    return [
      `${desk}-chain-run`,
      `${desk}-market-run`,
      `${desk}-home`,
      `${desk}-cursor`,
      `${desk}-discover`,
      `${desk}-mint-discover`,
      `${desk}-policy-shards`,
    ];
  }),
]);

function slimHome(data: Record<string, unknown>): Record<string, unknown> {
  const listings = Array.isArray(data.listings) ? data.listings.length : 0;
  const collections = Array.isArray(data.collections) ? data.collections.length : 0;
  return {
    offerCount: Number(data.offerCount ?? 0),
    collectionBidCount: Number(data.collectionBidCount ?? 0),
    listingCount: Number(data.listingCount ?? listings),
    collectionCount: Number(data.collectionCount ?? collections),
    offerTvlLovelace: String(data.offerTvlLovelace ?? "0"),
    volume24hLovelace: String(data.volume24hLovelace ?? "0"),
    topSold: data.topSold ?? { 1: [], 7: [], 30: [], 90: [] },
    topCollections: data.topCollections ?? { 1: [], 7: [], 30: [], 90: [] },
    updatedAt: Number(data.updatedAt ?? Date.now()),
  };
}

async function main(): Promise<void> {
  if (!firebaseConfigured()) {
    console.error("Firebase not configured");
    process.exit(1);
  }
  const apply = process.argv.includes("--apply");
  const { getFirestore } = await import("firebase-admin/firestore");
  const { cert, getApps, initializeApp } = await import("firebase-admin/app");
  if (!getApps().length) {
    initializeApp({
      credential: cert({
        projectId: process.env.FIREBASE_PROJECT_ID,
        clientEmail: process.env.FIREBASE_CLIENT_EMAIL,
        privateKey: (process.env.FIREBASE_PRIVATE_KEY ?? "").replace(/\\n/g, "\n"),
      }),
    });
  }
  const db = getFirestore();
  const refs = await db.collection("index").listDocuments();
  const report: Array<{ id: string; action: string; detail?: string }> = [];

  for (const ref of refs) {
    const snap = await ref.get();
    if (!snap.exists) continue;
    const data = snap.data() as Record<string, unknown>;
    const id = ref.id;

    if (
      (LEGACY_INDEX_DOC_IDS as readonly string[]).includes(id) ||
      (LEGACY_ALIAS_DOC_IDS as readonly string[]).includes(id)
    ) {
      report.push({ id, action: apply ? "delete" : "would-delete", detail: "legacy unified pipeline" });
      if (apply) await ref.delete();
      continue;
    }

    if (id === "home") {
      const listings = Array.isArray(data.listings) ? data.listings.length : 0;
      const collections = Array.isArray(data.collections) ? data.collections.length : 0;
      const sales = Array.isArray(data.sales) ? data.sales.length : 0;
      const offers = Array.isArray(data.offers) ? data.offers.length : 0;
      const heavy = listings + collections + sales + offers;
      if (heavy > 0) {
        report.push({
          id,
          action: apply ? "slim-home" : "would-slim-home",
          detail: `merged rollup listings=${listings} collections=${collections}`,
        });
        if (apply) await ref.set(slimHome(data));
      } else {
        report.push({ id, action: apply ? "delete" : "would-delete", detail: "empty merged rollup" });
        if (apply) await ref.delete();
      }
      continue;
    }

    const isHomeDoc =
      id === "home" || LIVE_CHAINS.some((chain) => id === indexStateDocId("home", chain));
    if (isHomeDoc) {
      const listings = Array.isArray(data.listings) ? data.listings.length : 0;
      const collections = Array.isArray(data.collections) ? data.collections.length : 0;
      const sales = Array.isArray(data.sales) ? data.sales.length : 0;
      const offers = Array.isArray(data.offers) ? data.offers.length : 0;
      const heavy = listings + collections + sales + offers;
      if (heavy > 0) {
        report.push({
          id,
          action: apply ? "slim-home" : "would-slim-home",
          detail: `listings=${listings} collections=${collections} sales=${sales} offers=${offers}`,
        });
        if (apply) await ref.set(slimHome(data));
      }
      continue;
    }

    if (!CURRENT_INDEX_DOC_IDS.has(id)) {
      report.push({ id, action: apply ? "delete" : "would-delete", detail: "unknown / deprecated index doc" });
      if (apply) await ref.delete();
    }
  }

  console.log(JSON.stringify({ apply, report }, null, 2));
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
