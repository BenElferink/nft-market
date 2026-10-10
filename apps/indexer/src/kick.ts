import {
  enqueueIndexerJob,
  FILL_DELAY_MS,
  isMarketIndexerAtCapacity,
  marketWatchAddresses,
  migrate,
  TOPICS,
  assertIndexerNetwork,
} from "@aggro/indexer";
import { LIVE_CHAINS } from "@aggro/types";

async function kickChain(): Promise<void> {
  const bucket = Math.floor(Date.now() / FILL_DELAY_MS);
  for (const chain of LIVE_CHAINS) {
    await enqueueIndexerJob(
      TOPICS.chainDiscover,
      { type: "chain-start", chain, cronFlow: true },
      { idempotencyKey: `chain-start:${chain}:${bucket}` },
    );
    console.info(`[kick] pipeline=chain chain=${chain}`);
  }
}

async function kickMarket(): Promise<void> {
  const bucket = Math.floor(Date.now() / FILL_DELAY_MS);
  for (const chain of LIVE_CHAINS) {
    const addresses = chain === "cardano" ? marketWatchAddresses() : [];
    if (addresses.length > 0 && (await isMarketIndexerAtCapacity(chain, addresses))) {
      console.info(`[kick] pipeline=market chain=${chain} skipped=at-capacity`);
      continue;
    }
    await enqueueIndexerJob(
      TOPICS.market,
      { type: "market-start", chain, cronFlow: true },
      { idempotencyKey: `market-start:${chain}:${bucket}` },
    );
    console.info(`[kick] pipeline=market chain=${chain}`);
  }
}

async function main(): Promise<void> {
  assertIndexerNetwork();
  const command = process.argv[2];
  if (command === "migrate") {
    await migrate();
    return;
  }
  if (command === "chain") {
    await kickChain();
    return;
  }
  if (command === "market") {
    await kickMarket();
    return;
  }
  throw new Error("usage: node kick.js migrate|chain|market");
}

main().catch((error: unknown) => {
  console.error(error);
  process.exit(1);
});
