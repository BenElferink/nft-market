import { resolveChain } from "@aggro/types";
import { loadIndexerEnv } from "./load-env.ts";
import {
  fetchCollections,
  fetchFloorListing,
  firebaseConfigured,
  refreshCollectionFloor,
} from "./firebase.ts";

loadIndexerEnv();

type StaleFloor = {
  policyId: string;
  chain: string;
  stored: string;
  actual?: string;
};

async function main(): Promise<void> {
  if (!firebaseConfigured()) {
    throw new Error("Firebase not configured");
  }
  const apply = process.argv.includes("--apply");
  const collections = await fetchCollections();
  const stale: StaleFloor[] = [];

  for (const collection of collections) {
    if (!collection.floorLovelace) continue;
    const chain = resolveChain(collection.chain);
    const floor = await fetchFloorListing(collection.policyId, chain);
    const actual = floor?.priceLovelace;
    if (actual !== collection.floorLovelace) {
      stale.push({
        policyId: collection.policyId,
        chain,
        stored: collection.floorLovelace,
        actual,
      });
      if (apply) {
        await refreshCollectionFloor(collection.policyId, chain);
      }
    }
  }

  console.log(
    JSON.stringify(
      {
        apply,
        checked: collections.length,
        withStoredFloor: collections.filter((row) => row.floorLovelace).length,
        stale: stale.length,
        staleSamples: stale.slice(0, 50),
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
