/**
 * Reopen catalog sync for collections marked assetsComplete but with asset gaps.
 * Dry-run by default; pass --apply to call beginCollectionResync on each match.
 */
import { assetKindFromQuantity, resolveChain, type ChainId } from "@aggro/types";
import { loadIndexerEnv } from "./load-env.ts";
import {
  beginCollectionResync,
  fetchCollections,
  fetchPolicyAssetRows,
  firebaseConfigured,
} from "./firebase.ts";

loadIndexerEnv();

function assetHasGap(row: {
  quantity?: string | null;
  decimals?: number | null;
  complete?: boolean;
}): boolean {
  if (row.complete !== true) return true;
  if (row.quantity == null || row.quantity === "") return true;
  const kind = assetKindFromQuantity(row.quantity);
  if (kind === "token") return row.decimals == null;
  return row.decimals != null;
}

export async function findStuckCompleteCollections(chain: ChainId = "cardano"): Promise<
  Array<{
    policyId: string;
    policyLocked?: boolean;
    assetCount: number;
    gapCount: number;
  }>
> {
  const stuck: Array<{
    policyId: string;
    policyLocked?: boolean;
    assetCount: number;
    gapCount: number;
  }> = [];
  const collections = await fetchCollections();
  for (const collection of collections) {
    if (resolveChain(collection.chain) !== chain) continue;
    if (collection.assetsComplete !== true) continue;
    const rows = await fetchPolicyAssetRows(collection.policyId, chain);
    const gapCount = rows.filter((row) => assetHasGap(row)).length;
    if (gapCount === 0) continue;
    stuck.push({
      policyId: collection.policyId,
      policyLocked: collection.policyLocked,
      assetCount: rows.length,
      gapCount,
    });
  }
  return stuck;
}

async function main(): Promise<void> {
  if (!firebaseConfigured()) throw new Error("Firebase not configured");
  const apply = process.argv.includes("--apply");
  const stuck = await findStuckCompleteCollections("cardano");
  console.log(
    JSON.stringify(
      {
        apply,
        stuckCount: stuck.length,
        completeLocked: stuck.filter((row) => row.policyLocked === true).length,
        policies: stuck,
      },
      null,
      2,
    ),
  );
  if (!apply) return;
  for (const row of stuck) {
    await beginCollectionResync(row.policyId, "cardano");
  }
  console.log(JSON.stringify({ reopened: stuck.length }));
}

import { pathToFileURL } from "node:url";
import { resolve } from "node:path";

const isMain =
  Boolean(process.argv[1]) &&
  import.meta.url === pathToFileURL(resolve(process.argv[1]!)).href;

if (isMain) {
  main().catch((error) => {
    console.error(error);
    process.exit(1);
  });
}
