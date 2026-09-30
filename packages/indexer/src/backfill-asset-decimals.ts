import { assetKindFromQuantity, resolveChain, tokenDecimalsOrDefault } from "@aggro/types";
import { loadIndexerEnv } from "./load-env.ts";
import {
  fetchAssetsByPolicy,
  fetchCollections,
  firebaseConfigured,
  persistAssetMeta,
  refreshStoredCollectionCounts,
  type AssetMetaDoc,
} from "./firebase.ts";
import { fetchKoiosMetadata } from "./koios.ts";

loadIndexerEnv();

const CONCURRENCY = 6;

async function mapPool<T, R>(
  items: T[],
  concurrency: number,
  fn: (item: T) => Promise<R>,
): Promise<R[]> {
  const out: R[] = [];
  for (let i = 0; i < items.length; i += concurrency) {
    const batch = items.slice(i, i + concurrency);
    out.push(...(await Promise.all(batch.map(fn))));
  }
  return out;
}

async function backfillAsset(
  doc: AssetMetaDoc,
  apply: boolean,
): Promise<{ unit: string; before?: number; after?: number; updated: boolean }> {
  const unit = doc.unit.toLowerCase();
  const kind = assetKindFromQuantity(doc.quantity);
  if (kind !== "token") {
    return { unit, before: doc.decimals, updated: false };
  }
  const koios = await fetchKoiosMetadata([unit]);
  const lookedUp = koios.get(unit);
  const after = tokenDecimalsOrDefault(lookedUp?.meta.decimals ?? doc.decimals);
  const before = doc.decimals;
  if (before === after) return { unit, before, after, updated: false };
  if (apply) {
    await persistAssetMeta(unit, {
      decimals: after,
      chain: resolveChain(doc.chain),
      policyId: doc.policyId,
      assetName: doc.assetName,
      quantity: doc.quantity,
    });
  }
  return { unit, before, after, updated: true };
}

async function main(): Promise<void> {
  if (!firebaseConfigured()) throw new Error("Firebase not configured");

  const apply = process.argv.includes("--apply");
  const policyArg = process.argv.find((arg) => arg.startsWith("--policy="))?.slice("--policy=".length);
  const refreshCounts = process.argv.includes("--refresh-counts");

  const collections = policyArg
    ? [{ policyId: policyArg, chain: "cardano" as const }]
    : await fetchCollections();

  let checked = 0;
  let updated = 0;
  const samples: Array<{ unit: string; before?: number; after?: number }> = [];

  for (const collection of collections) {
    const chain = resolveChain(collection.chain);
    const assets = await fetchAssetsByPolicy(collection.policyId, 10_000, chain);
    const tokenAssets = assets.filter((doc) => assetKindFromQuantity(doc.quantity) === "token");
    const results = await mapPool(tokenAssets, CONCURRENCY, (doc) => backfillAsset(doc, apply));
    for (const row of results) {
      checked += 1;
      if (row.updated) {
        updated += 1;
        if (samples.length < 50) samples.push(row);
      }
    }
    if (apply && refreshCounts) {
      await refreshStoredCollectionCounts(collection.policyId, chain);
    }
  }

  console.log(
    JSON.stringify(
      {
        apply,
        refreshCounts,
        policyFilter: policyArg ?? null,
        collections: collections.length,
        checked,
        updated,
        samples,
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
