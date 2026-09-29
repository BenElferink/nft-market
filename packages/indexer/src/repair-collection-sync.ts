import {
  catalogDocId,
  catalogLocalId,
  nftIdentityKey,
  type ChainId,
  type CollectionRecord,
} from "@aggro/types";
import { loadIndexerEnv } from "./load-env.ts";
import { firebaseConfigured, wakePolicyShard } from "./firebase.ts";

loadIndexerEnv();

function identityCount(units: string[]): number {
  const keys = new Set(
    units.map((unit) => {
      const local = catalogLocalId(unit);
      return nftIdentityKey(local.slice(0, 56), local.slice(56));
    }),
  );
  return keys.size;
}

function parseArgs(): { dryRun: boolean } {
  return { dryRun: process.argv.includes("--dry-run") };
}

type BrokenCollection = {
  policyId: string;
  reason: string;
  storedAssetCount: number;
  storedOnChain: number;
  actualAssets: number;
  assetsComplete?: boolean;
};

async function main(): Promise<void> {
  const { dryRun } = parseArgs();
  if (!firebaseConfigured()) {
    console.error("Firebase not configured");
    process.exit(1);
  }
  const { FieldValue, getFirestore } = await import("firebase-admin/firestore");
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

  const byPolicy = new Map<string, string[]>();
  let page = await db.collection("assets").where("chain", "==", chain).limit(2000).get();
  while (!page.empty) {
    for (const doc of page.docs) {
      const row = doc.data() as { policyId?: string; unit?: string };
      const policyId = catalogLocalId(row.policyId ?? "");
      if (!policyId) continue;
      const unit = catalogLocalId(row.unit ?? doc.id);
      const units = byPolicy.get(policyId) ?? [];
      units.push(unit);
      byPolicy.set(policyId, units);
    }
    if (page.docs.length < 2000) break;
    page = await page.docs[page.docs.length - 1]!.ref.parent
      .where("chain", "==", chain)
      .startAfter(page.docs[page.docs.length - 1])
      .limit(2000)
      .get();
  }

  const collectionSnap = await db.collection("collections").where("chain", "==", chain).get();
  const broken: BrokenCollection[] = [];

  for (const doc of collectionSnap.docs) {
    const col = doc.data() as CollectionRecord;
    const policyId = catalogLocalId(col.policyId ?? doc.id);
    const units = byPolicy.get(policyId) ?? [];
    const actualAssets = identityCount(units);
    const actualOnChain = units.length;
    const storedCount = col.assetCount ?? 0;
    const storedOnChain = col.onChainAssetCount ?? 0;
    const reasons: string[] = [];

    if (storedCount !== actualAssets || storedOnChain !== actualOnChain) {
      reasons.push("count-mismatch");
    }
    if (col.assetsComplete === true && actualAssets < storedCount) {
      reasons.push("complete-but-short");
    }
    if (col.assetsComplete === true && storedCount > 0 && actualAssets === 0) {
      reasons.push("complete-with-no-assets");
    }

    if (reasons.length) {
      broken.push({
        policyId,
        reason: reasons.join(","),
        storedAssetCount: storedCount,
        storedOnChain,
        actualAssets,
        assetsComplete: col.assetsComplete,
      });
    }
  }

  console.error(`Found ${broken.length} collections to repair${dryRun ? " (dry-run)" : ""}`);
  const repaired: string[] = [];

  for (const row of broken) {
    console.error(JSON.stringify(row));
    if (dryRun) continue;
    await db.collection("collections").doc(catalogDocId(chain, row.policyId)).set(
      {
        assetsComplete: false,
        catalogCursorSlot: 0,
        catalogEtag: FieldValue.delete(),
        updatedAt: Date.now(),
      },
      { merge: true },
    );
    const shard = await wakePolicyShard(chain, row.policyId);
    if (shard != null) repaired.push(row.policyId);
  }

  console.log(
    JSON.stringify(
      {
        dryRun,
        broken: broken.length,
        repaired: dryRun ? 0 : repaired.length,
        policies: dryRun ? broken.map((row) => row.policyId) : repaired,
      },
      null,
      2,
    ),
  );
}

main().catch((error) => {
  console.error(error);
  process.exit(1);
});
