import { LIVE_CHAINS } from "@aggro/types";
import { chainIndexerReady } from "./chain-index.ts";
import { marketWatchAddresses } from "./config.ts";
import {
  fetchMarketRun,
  firebaseConfigured,
  isMarketIndexerInProcess,
  readDiscoverAddresses,
  resetMarketIndexerState,
} from "./firebase.ts";
import { loadIndexerEnv } from "./load-env.ts";

loadIndexerEnv();

async function main(): Promise<void> {
  if (!firebaseConfigured()) {
    console.error("Firebase not configured (FIREBASE_PROJECT_ID, FIREBASE_CLIENT_EMAIL, FIREBASE_PRIVATE_KEY)");
    process.exit(1);
  }
  const apply = process.argv.includes("--apply");
  const now = Date.now();

  for (const chain of LIVE_CHAINS) {
    if (!chainIndexerReady(chain)) continue;
    const addresses = chain === "cardano" ? marketWatchAddresses() : [];
    const beforeRun = await fetchMarketRun(chain);
    const beforeMap = await readDiscoverAddresses(chain);
    const inProcess = addresses.length
      ? await isMarketIndexerInProcess(chain, addresses, now)
      : false;

    const preview = {
      chain,
      apply,
      inProcess,
      marketRun: beforeRun,
      discoverSample: addresses.slice(0, 3).map((address) => ({
        address,
        ...(beforeMap[address] ?? {}),
      })),
    };

    if (!apply) {
      console.log(JSON.stringify({ ...preview, action: "dry-run" }, null, 2));
      continue;
    }

    const report = await resetMarketIndexerState(chain, addresses, now);
    const afterRun = await fetchMarketRun(chain);
    const afterMap = await readDiscoverAddresses(chain);
    const stillInProcess = addresses.length
      ? await isMarketIndexerInProcess(chain, addresses, now)
      : false;

    console.log(
      JSON.stringify(
        {
          ...preview,
          action: "reset",
          report,
          afterRun,
          stillInProcess,
          discoverSample: addresses.slice(0, 3).map((address) => ({
            address,
            ...(afterMap[address] ?? {}),
          })),
        },
        null,
        2,
      ),
    );
  }
}

main().catch((error) => {
  console.error(error);
  process.exit(1);
});
