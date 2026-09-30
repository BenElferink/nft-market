import { assetKindFromQuantity, resolveChain } from "@aggro/types";
import { loadIndexerEnv } from "./load-env.ts";
import { kupoConfig } from "./config.ts";
import {
  fetchAssetsByPolicy,
  fetchCollections,
  firebaseConfigured,
  persistAssetMeta,
  type AssetMetaDoc,
} from "./firebase.ts";
import {
  fetchMatches,
  kupoAssetKey,
  maxQuantityFromMatches,
} from "./kupo.ts";

loadIndexerEnv();

const CONCURRENCY = 6;

function backfillableUnit(unit: string): boolean {
  return unit.length > 56 && unit.slice(56).length > 0;
}

async function quantityForUnit(
  cfg: NonNullable<ReturnType<typeof kupoConfig>>,
  unit: string,
): Promise<string | undefined> {
  if (!backfillableUnit(unit)) return undefined;
  try {
    const page = await fetchMatches(cfg, kupoAssetKey(unit), { unspent: true });
    return maxQuantityFromMatches(unit, page.matches);
  } catch {
    return undefined;
  }
}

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
  cfg: NonNullable<ReturnType<typeof kupoConfig>>,
  doc: AssetMetaDoc,
  apply: boolean,
): Promise<{ unit: string; before?: string; after?: string; kind?: string; updated: boolean }> {
  const unit = doc.unit.toLowerCase();
  const before = doc.quantity;
  const after = await quantityForUnit(cfg, unit);
  if (!after || after === before) {
    return { unit, before, after, kind: after ? assetKindFromQuantity(after) : undefined, updated: false };
  }
  if (apply) {
    await persistAssetMeta(unit, {
      quantity: after,
      chain: resolveChain(doc.chain),
      policyId: doc.policyId,
      assetName: doc.assetName,
    });
  }
  return {
    unit,
    before,
    after,
    kind: assetKindFromQuantity(after),
    updated: true,
  };
}

async function main(): Promise<void> {
  if (!firebaseConfigured()) throw new Error("Firebase not configured");
  const cfg = kupoConfig();
  if (!cfg) throw new Error("KUPO_URL not configured");

  const apply = process.argv.includes("--apply");
  const policyArg = process.argv.find((arg) => arg.startsWith("--policy="))?.slice("--policy=".length);

  const collections = policyArg
    ? [{ policyId: policyArg, chain: "cardano" as const }]
    : await fetchCollections();

  let checked = 0;
  let updated = 0;
  let skipped = 0;
  const samples: Array<{ unit: string; before?: string; after?: string; kind?: string }> = [];

  for (const collection of collections) {
    const chain = resolveChain(collection.chain);
    const assets = await fetchAssetsByPolicy(collection.policyId, 10_000, chain);
    const results = await mapPool(assets, CONCURRENCY, (doc) => backfillAsset(cfg, doc, apply));
    for (const row of results) {
      if (!backfillableUnit(row.unit)) {
        skipped += 1;
        continue;
      }
      checked += 1;
      if (row.updated) {
        updated += 1;
        if (samples.length < 50) samples.push(row);
      }
    }
  }

  console.log(
    JSON.stringify(
      {
        apply,
        policyFilter: policyArg ?? null,
        collections: collections.length,
        checked,
        updated,
        skipped,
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
