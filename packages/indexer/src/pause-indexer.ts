import { LIVE_CHAINS } from "@aggro/types";
import { loadIndexerEnv } from "./load-env.ts";
import { chainIndexerReady } from "./chain-index.ts";
import { fetchRun, firebaseConfigured, releaseIndexerLocks } from "./firebase.ts";

loadIndexerEnv();

async function main(): Promise<void> {
  if (!firebaseConfigured()) {
    console.error("Firebase not configured");
    process.exit(1);
  }
  for (const chain of LIVE_CHAINS) {
    if (!chainIndexerReady(chain)) continue;
    const before = await fetchRun(chain);
    const released = await releaseIndexerLocks(chain);
    console.log(JSON.stringify({ chain, before, released }, null, 2));
  }
}

main().catch((error) => {
  console.error(error);
  process.exit(1);
});
