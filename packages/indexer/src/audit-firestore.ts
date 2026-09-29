import {
  cip67Label,
  catalogDocId,
  catalogLocalId,
  collectionMediaLocked,
  latestMintImageFromAssets,
  nftIdentityKey,
  storedCollectionMedia,
  type ChainId,
  type CollectionRecord,
} from "@aggro/types";
import { loadIndexerEnv } from "./load-env.ts";
import {
  derivedCollectionMedia,
  derivedCollectionTitle,
  namesForCollectionTitle,
} from "./collections.ts";
import {
  firebaseConfigured,
  fetchSalesSince,
  sumOfferLovelace,
  type AssetMetaDoc,
  type HomeRollup,
  type IndexRun,
} from "./firebase.ts";
import { sumSaleVolumeLovelace } from "./stats.ts";

loadIndexerEnv();

type PolicyAgg = {
  onChain: number;
  units: string[];
  names: string[];
  images: Array<{ unit: string; image?: string; assetName?: string; fetchedAt?: number }>;
  firstSlot?: number;
  lastSlot?: number;
};

type CountMismatch = {
  policyId: string;
  storedAssetCount?: number;
  storedOnChain?: number;
  actualIdentity: number;
  actualOnChain: number;
  assetsComplete?: boolean;
};

type MediaMismatch = {
  policyId: string;
  field: "logo" | "banner";
  stored: string;
  expected: string;
};

type TitleMismatch = {
  policyId: string;
  stored: string;
  expected: string;
};

function identityCount(units: string[]): number {
  const keys = new Set(
    units.map((unit) => {
      const local = catalogLocalId(unit);
      return nftIdentityKey(local.slice(0, 56), local.slice(56));
    }),
  );
  return keys.size;
}

async function countCollection(
  db: import("firebase-admin/firestore").Firestore,
  name: string,
  chain?: ChainId,
): Promise<number> {
  let query: import("firebase-admin/firestore").Query = db.collection(name);
  if (chain) query = query.where("chain", "==", chain);
  const snap = await query.count().get();
  return snap.data().count;
}

async function main(): Promise<void> {
  if (!firebaseConfigured()) {
    console.error("Firebase not configured");
    process.exit(1);
  }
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
  const chain: ChainId = "cardano";

  console.error("Counting top-level collections…");
  const [assetTotal, collectionTotal, listingTotal, offerTotal, saleTotal, activityTotal] =
    await Promise.all([
      countCollection(db, "assets", chain),
      countCollection(db, "collections", chain),
      countCollection(db, "listings", chain),
      countCollection(db, "offers", chain),
      countCollection(db, "sales", chain),
      countCollection(db, "activity", chain),
    ]);

  console.error("Scanning assets by policy…");
  const byPolicy = new Map<string, PolicyAgg>();
  let assetDocs = 0;
  let assetsMissingPolicy = 0;
  let page = await db.collection("assets").where("chain", "==", chain).limit(2000).get();
  while (!page.empty) {
    for (const doc of page.docs) {
      assetDocs += 1;
      const row = doc.data() as AssetMetaDoc;
      const policyId = catalogLocalId(row.policyId ?? "");
      if (!policyId) {
        assetsMissingPolicy += 1;
        continue;
      }
      const unit = catalogLocalId(row.unit ?? doc.id);
      const agg = byPolicy.get(policyId) ?? { onChain: 0, units: [], names: [], images: [] };
      agg.onChain += 1;
      agg.units.push(unit);
      if (row.name) agg.names.push(row.name);
      if (row.image) {
        agg.images.push({ unit, image: row.image, assetName: row.assetName, fetchedAt: row.fetchedAt });
      }
      const slot = row.createdAtSlot;
      if (typeof slot === "number") {
        agg.firstSlot = agg.firstSlot == null ? slot : Math.min(agg.firstSlot, slot);
        agg.lastSlot = agg.lastSlot == null ? slot : Math.max(agg.lastSlot, slot);
      }
      byPolicy.set(policyId, agg);
    }
    if (page.docs.length < 2000) break;
    page = await page.docs[page.docs.length - 1]!.ref.parent
      .where("chain", "==", chain)
      .startAfter(page.docs[page.docs.length - 1])
      .limit(2000)
      .get();
  }

  console.error("Loading collection docs…");
  const collectionSnap = await db.collection("collections").where("chain", "==", chain).get();
  const collections = new Map<string, CollectionRecord>();
  for (const doc of collectionSnap.docs) {
    const row = doc.data() as CollectionRecord;
    collections.set(catalogLocalId(row.policyId ?? parseCatalogPolicy(doc.id)), row);
  }

  function parseCatalogPolicy(docId: string): string {
    const idx = docId.indexOf(":");
    return idx > 0 ? docId.slice(idx + 1) : docId;
  }

  const countMismatches: CountMismatch[] = [];
  const mediaMismatches: MediaMismatch[] = [];
  const titleMismatches: TitleMismatch[] = [];
  const assetsNoCollection: string[] = [];
  const collectionsNoAssets: string[] = [];
  const completeButShort: string[] = [];

  for (const [policyId, agg] of byPolicy) {
    if (!collections.has(policyId)) assetsNoCollection.push(policyId);
  }

  for (const [policyId, col] of collections) {
    const agg = byPolicy.get(policyId);
    const actualOnChain = agg?.onChain ?? 0;
    const actualIdentity = agg ? identityCount(agg.units) : 0;
    const storedCount = col.assetCount ?? 0;
    const storedOnChain = col.onChainAssetCount ?? 0;

    if (actualOnChain === 0 && storedCount === 0) {
      collectionsNoAssets.push(policyId);
      continue;
    }

    if (storedCount !== actualIdentity || storedOnChain !== actualOnChain) {
      countMismatches.push({
        policyId,
        storedAssetCount: col.assetCount,
        storedOnChain: col.onChainAssetCount,
        actualIdentity,
        actualOnChain,
        assetsComplete: col.assetsComplete,
      });
    }

    if (col.assetsComplete && actualIdentity < storedCount) {
      completeButShort.push(policyId);
    }

    if (agg && !col.titleOwnerSet) {
      const titleRows = namesForCollectionTitle(
        agg.names.map((name) => ({ name, assetName: "" })),
      );
      const expected = derivedCollectionTitle(col, titleRows);
      if (expected && col.title !== expected) {
        titleMismatches.push({ policyId, stored: col.title, expected });
      }
    }

    if (agg && !collectionMediaLocked(col)) {
      const mintRows = agg.images.map((row) => ({
        unit: row.unit,
        image: row.image,
        assetName: row.assetName,
      }));
      const derived = derivedCollectionMedia(col, mintRows);
      const expectedImage = storedCollectionMedia(
        derived?.logo ?? latestMintImageFromAssets(mintRows),
      );
      if (expectedImage) {
        for (const field of ["logo", "banner"] as const) {
          const stored = storedCollectionMedia(col[field]);
          if (stored && stored !== expectedImage && !stored.startsWith("/media/")) continue;
          if (stored !== expectedImage && expectedImage) {
            mediaMismatches.push({ policyId, field, stored: stored || "(empty)", expected: expectedImage });
            break;
          }
        }
      }
    }
  }

  const indexRun = (
    await db.collection("index").doc("cardano-run").get()
  ).data() as IndexRun | undefined;
  const legacyRun = (await db.collection("index").doc("run").get()).data() as IndexRun | undefined;
  const homeChain = (await db.collection("index").doc("cardano-home").get()).data() as
    | HomeRollup
    | undefined;
  const homeMerged = (await db.collection("index").doc("home").get()).data() as HomeRollup | undefined;
  const discover = (
    await db.collection("index").doc("cardano-discover").get()
  ).data() as { addresses?: Record<string, { leaseUntil?: number; marketLeaseUntil?: number; cursor?: number; caughtUp?: boolean }> } | undefined;
  const shards = (
    await db.collection("index").doc("cardano-policy-shards").get()
  ).data() as {
    shards?: Array<{ leaseUntil?: number; idleUntil?: number; currentPolicy?: string; after?: string }>;
  } | undefined;

  const now = Date.now();
  const since24h = now - 24 * 60 * 60 * 1000;
  const [dbOfferTvlLovelace, sales24h] = await Promise.all([
    sumOfferLovelace(chain),
    fetchSalesSince(since24h, 10_000, chain),
  ]);
  const dbVolume24hLovelace = sumSaleVolumeLovelace(sales24h, 1, now);
  const activeDiscoverLeases = Object.entries(discover?.addresses ?? {}).filter(
    ([, row]) => (row.leaseUntil ?? 0) > now || (row.marketLeaseUntil ?? 0) > now,
  );
  const activeShardLeases = (shards?.shards ?? []).filter(
    (row) => (row.leaseUntil ?? 0) > now || (row.currentPolicy != null && row.currentPolicy !== ""),
  );

  const report = {
    scannedAt: new Date().toISOString(),
    totals: {
      assets: assetTotal,
      assetsScanned: assetDocs,
      assetsMissingPolicy,
      policiesWithAssets: byPolicy.size,
      collections: collectionTotal,
      listings: listingTotal,
      offers: offerTotal,
      sales: saleTotal,
      activity: activityTotal,
    },
    index: {
      run: indexRun ?? null,
      legacyRun: legacyRun ?? null,
      runCountersVsDb: indexRun
        ? {
            assets: { run: indexRun.assets, db: assetTotal, delta: assetTotal - (indexRun.assets ?? 0) },
            listings: {
              run: indexRun.listings,
              db: listingTotal,
              delta: listingTotal - (indexRun.listings ?? 0),
            },
            offers: { run: indexRun.offers, db: offerTotal, delta: offerTotal - (indexRun.offers ?? 0) },
            sales: { run: indexRun.sales, db: saleTotal, delta: saleTotal - (indexRun.sales ?? 0) },
          }
        : null,
      homeChain: homeChain
        ? {
            offerCount: homeChain.offerCount,
            offerDelta: offerTotal - homeChain.offerCount,
            offerTvlLovelace: homeChain.offerTvlLovelace,
            volume24hLovelace: homeChain.volume24hLovelace,
            offerTvlDelta: (
              BigInt(homeChain.offerTvlLovelace ?? "0") - BigInt(dbOfferTvlLovelace)
            ).toString(),
            volume24hDelta: (
              BigInt(homeChain.volume24hLovelace ?? "0") - BigInt(dbVolume24hLovelace)
            ).toString(),
            updatedAt: homeChain.updatedAt,
          }
        : null,
      homeMerged: homeMerged
        ? {
            offerCount: homeMerged.offerCount,
            offerTvlLovelace: homeMerged.offerTvlLovelace,
            volume24hLovelace: homeMerged.volume24hLovelace,
            updatedAt: homeMerged.updatedAt,
          }
        : null,
      homeHeroStatsDb: {
        offerTvlLovelace: dbOfferTvlLovelace,
        volume24hLovelace: dbVolume24hLovelace,
      },
      discoverAddresses: Object.keys(discover?.addresses ?? {}).length,
      activeDiscoverLeases: activeDiscoverLeases.length,
      activeShardLeases: activeShardLeases.length,
      shardStates: shards?.shards ?? null,
    },
    consistency: {
      countMismatches: countMismatches.length,
      countMismatchSamples: countMismatches.slice(0, 25),
      completeButShort: completeButShort.length,
      completeButShortSamples: completeButShort.slice(0, 15),
      assetsNoCollection: assetsNoCollection.length,
      assetsNoCollectionSamples: assetsNoCollection.slice(0, 15),
      collectionsNoAssets: collectionsNoAssets.length,
      titleMismatches: titleMismatches.length,
      titleMismatchSamples: titleMismatches.slice(0, 15),
      mediaMismatches: mediaMismatches.length,
      mediaMismatchSamples: mediaMismatches.slice(0, 15),
    },
    pauseState: {
      runId: indexRun?.runId,
      phase: indexRun?.phase,
      queueGeneration: indexRun?.queueGeneration,
      leasesCleared: activeDiscoverLeases.length === 0 && activeShardLeases.length === 0,
      updatedAt: indexRun?.updatedAt,
    },
  };

  console.log(JSON.stringify(report, null, 2));
}

main().catch((error) => {
  console.error(error);
  process.exit(1);
});
