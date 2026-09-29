import { readAppNetwork } from "@aggro/tx";
import { indexerConfig } from "./config.ts";
import { loadIndexerEnv } from "./load-env.ts";
import {
  backfillListingListedAt,
  backfillSaleSoldAt,
  firebaseConfigured,
} from "./firebase.ts";
import { backfillListingListedAtFromChain } from "./listed-at-chain.ts";
import { kupoConfig } from "./kupo.ts";
import { refreshHomeForChain } from "./refresh-home.ts";

loadIndexerEnv();

function parseArgs(): {
  dryRun: boolean;
  listings: boolean;
  sales: boolean;
  fromChain: boolean;
} {
  const dryRun = process.argv.includes("--dry-run");
  const listingsOnly = process.argv.includes("--listings-only");
  const salesOnly = process.argv.includes("--sales-only");
  const fromMs = process.argv.includes("--from-ms");
  return {
    dryRun,
    listings: !salesOnly,
    sales: !listingsOnly,
    fromChain: !fromMs,
  };
}

async function refreshHome(): Promise<void> {
  await refreshHomeForChain("cardano");
}

async function main(): Promise<void> {
  if (!firebaseConfigured()) {
    throw new Error("Firebase admin env is not configured");
  }
  const { dryRun, listings, sales, fromChain } = parseArgs();
  console.log(JSON.stringify({ dryRun, listings, sales, fromChain }, null, 2));

  const result: Record<string, unknown> = {};
  if (listings) {
    if (fromChain) {
      const kupo = kupoConfig();
      const bfCfg = indexerConfig();
      if (!kupo) throw new Error("KUPO_URL is not configured");
      if (!bfCfg) throw new Error("BLOCKFROST_PROJECT_ID_* is not configured");
      result.listings = await backfillListingListedAtFromChain({
        dryRun,
        kupo,
        bfCfg,
        network: readAppNetwork(process.env.NEXT_PUBLIC_NETWORK),
      });
    } else {
      result.listings = await backfillListingListedAt(dryRun);
    }
  }
  if (sales) {
    result.sales = await backfillSaleSoldAt(dryRun);
  }

  const updated =
    Number((result.listings as { updated?: number } | undefined)?.updated ?? 0) +
    Number((result.sales as { updated?: number } | undefined)?.updated ?? 0);

  if (!dryRun && updated > 0) {
    await refreshHome();
    result.home = "refreshed";
  }

  console.log(JSON.stringify(result, null, 2));
}

main().catch((error) => {
  console.error(error);
  process.exit(1);
});
