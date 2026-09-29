import { LIVE_CHAINS } from "@aggro/types";
import { chainIndexerReady } from "./chain-index.ts";
import {
  fetchChainRun,
  fetchMintDiscoverState,
  firebaseConfigured,
  isChainIndexerBlocked,
  isChainIndexerInProcess,
  readDiscoverAddresses,
  readPolicyShard,
  resetChainIndexerState,
} from "./firebase.ts";
import { loadIndexerEnv } from "./load-env.ts";
import { POLICY_SHARDS } from "./schedule.ts";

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
    const beforeRun = await fetchChainRun(chain);
    const beforeDiscoverState = await fetchMintDiscoverState(chain);
    const beforeShards = await Promise.all(POLICY_SHARDS.map((shard) => readPolicyShard(chain, shard)));
    const beforeMap = await readDiscoverAddresses(chain);
    const blocked = await isChainIndexerBlocked(chain, now);
    const inProcess = await isChainIndexerInProcess(chain, now);
    const activeDiscoverLeases = Object.entries(beforeMap).filter(
      ([, row]) => row.leaseUntil > now,
    ).length;

    const preview = {
      chain,
      apply,
      inProcess,
      blocked,
      chainRun: beforeRun,
      mintDiscoverState: beforeDiscoverState,
      policyShards: beforeShards,
      activeDiscoverLeases,
    };

    if (!apply) {
      console.log(JSON.stringify({ ...preview, action: "dry-run" }, null, 2));
      continue;
    }

    const report = await resetChainIndexerState(chain, now);
    const afterRun = await fetchChainRun(chain);
    const afterShards = await Promise.all(POLICY_SHARDS.map((shard) => readPolicyShard(chain, shard)));
    const stillBlocked = await isChainIndexerBlocked(chain, now);
    const stillInProcess = await isChainIndexerInProcess(chain, now);

    console.log(
      JSON.stringify(
        {
          ...preview,
          action: "reset",
          report,
          afterRun,
          policyShards: afterShards,
          stillBlocked,
          stillInProcess,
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
