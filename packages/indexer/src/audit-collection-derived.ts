import { catalogLocalId, resolveChain, type ChainId, type CollectionRecord } from "@aggro/types";
import { identityCount } from "./catalog-sync.ts";
import { kupoConfig } from "./config.ts";
import { loadIndexerEnv } from "./load-env.ts";
import {
  fetchCollections,
  fetchPolicyAssetRows,
  fetchSalesByPolicy,
  firebaseConfigured,
  POLICY_STALL_MS,
} from "./firebase.ts";
import { fetchPolicyLocks } from "./koios.ts";
import { kupoTipSlot } from "./kupo.ts";
import { saleVolumeLovelace } from "./stats.ts";

loadIndexerEnv();

const SALES_CAP = 10_000;
const SYNC_STALE_MS = POLICY_STALL_MS;

type VolumeMismatch = {
  policyId: string;
  stored: string;
  actual: string;
  saleCount: number;
  truncated: boolean;
};

type CountMismatch = {
  policyId: string;
  storedAssetCount?: number;
  storedOnChain?: number;
  actualIdentity: number;
  actualOnChain: number;
};

type LockMismatch = {
  policyId: string;
  stored?: boolean;
  actual: boolean;
};

type SyncMismatch = {
  policyId: string;
  syncStatus: NonNullable<CollectionRecord["syncStatus"]>;
  updatedAt?: number;
  ageMs: number;
};

async function main(): Promise<void> {
  if (!firebaseConfigured()) throw new Error("Firebase not configured");
  const apply = process.argv.includes("--apply");
  const chain: ChainId = "cardano";
  const now = Date.now();
  const collections = await fetchCollections();
  const volumeMismatches: VolumeMismatch[] = [];
  const countMismatches: CountMismatch[] = [];
  const lockMismatches: LockMismatch[] = [];
  const syncMismatches: SyncMismatch[] = [];
  const lockCandidates: CollectionRecord[] = [];

  for (const collection of collections) {
    if (resolveChain(collection.chain) !== chain) continue;

    if (collection.syncStatus === "queued" || collection.syncStatus === "processing") {
      const updatedAt =
        typeof (collection as CollectionRecord & { updatedAt?: number }).updatedAt === "number"
          ? (collection as CollectionRecord & { updatedAt?: number }).updatedAt
          : undefined;
      const ageMs = updatedAt ? now - updatedAt : Number.POSITIVE_INFINITY;
      if (ageMs >= SYNC_STALE_MS) {
        syncMismatches.push({
          policyId: collection.policyId,
          syncStatus: collection.syncStatus,
          updatedAt,
          ageMs,
        });
      }
    }

    if (collection.volumeLovelace) {
      const sales = await fetchSalesByPolicy(collection.policyId, SALES_CAP, chain);
      const actual = saleVolumeLovelace(sales);
      const truncated = sales.length >= SALES_CAP;
      if (actual !== collection.volumeLovelace) {
        volumeMismatches.push({
          policyId: collection.policyId,
          stored: collection.volumeLovelace,
          actual,
          saleCount: sales.length,
          truncated,
        });
      }
    }

    if (collection.assetsComplete === true) {
      const rows = await fetchPolicyAssetRows(collection.policyId, chain);
      const units = rows.map((row) => `${catalogLocalId(collection.policyId)}${row.assetName}`);
      const actualIdentity = identityCount(units);
      const actualOnChain = rows.length;
      if (
        collection.assetCount !== actualIdentity ||
        collection.onChainAssetCount !== actualOnChain
      ) {
        countMismatches.push({
          policyId: collection.policyId,
          storedAssetCount: collection.assetCount,
          storedOnChain: collection.onChainAssetCount,
          actualIdentity,
          actualOnChain,
        });
      }
      if (collection.policyLocked !== true) {
        lockCandidates.push(collection);
      }
    }
  }

  const cfg = kupoConfig();
  const tip = cfg ? await kupoTipSlot(cfg) : 0;
  if (tip > 0 && lockCandidates.length) {
    for (let i = 0; i < lockCandidates.length; i += 50) {
      const slice = lockCandidates.slice(i, i + 50);
      const locks = await fetchPolicyLocks(
        slice.map((row) => row.policyId),
        tip,
      );
      for (const collection of slice) {
        const actual = locks.get(collection.policyId.toLowerCase());
        if (actual == null) continue;
        if (collection.policyLocked !== actual) {
          lockMismatches.push({
            policyId: collection.policyId,
            stored: collection.policyLocked,
            actual,
          });
        }
      }
    }
  }

  if (apply) {
    const {
      refreshCollectionFloor,
      refreshCollectionVolume,
      refreshStoredCollectionCounts,
      clearStuckCollectionSync,
      persistCollectionDerived,
    } = await import("./firebase.ts");
    for (const row of volumeMismatches) {
      if (!row.truncated) await refreshCollectionVolume(row.policyId, chain);
    }
    for (const row of countMismatches) {
      await refreshStoredCollectionCounts(row.policyId, chain);
    }
    for (const row of lockMismatches) {
      await persistCollectionDerived(row.policyId, { policyLocked: row.actual }, chain);
    }
    for (const row of syncMismatches) {
      await clearStuckCollectionSync(row.policyId, chain);
    }
  }

  console.log(
    JSON.stringify(
      {
        apply,
        checked: collections.length,
        volumeMismatches: volumeMismatches.length,
        volumeSamples: volumeMismatches.slice(0, 25),
        countMismatches: countMismatches.length,
        countSamples: countMismatches.slice(0, 25),
        lockMismatches: lockMismatches.length,
        lockSamples: lockMismatches.slice(0, 25),
        syncMismatches: syncMismatches.length,
        syncSamples: syncMismatches.slice(0, 25),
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
