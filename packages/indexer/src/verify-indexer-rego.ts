/**
 * Post-re-go verification: sync failure registry, shard backfill, prod deployment hygiene.
 * Run after Phase 3 kickoff (crons on, PAUSED removed).
 *
 *   pnpm exec tsx packages/indexer/src/verify-indexer-rego.ts
 *   pnpm exec tsx packages/indexer/src/verify-indexer-rego.ts --strict
 */
import { DEFAULT_CHAIN, LIVE_CHAINS, type ChainId } from "@aggro/types";
import { loadIndexerEnv } from "./load-env.ts";
import {
  auditSyncFailurePolicyShards,
  countCatalogIncompleteWithFailures,
  countSyncFailuresByReason,
  firebaseConfigured,
} from "./firebase.ts";
import { execSync } from "node:child_process";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

loadIndexerEnv();

export type RegoCheck = {
  name: string;
  ok: boolean;
  detail?: unknown;
};

export async function collectRegoChecks(chain: ChainId = DEFAULT_CHAIN): Promise<RegoCheck[]> {
  const checks: RegoCheck[] = [];
  if (!firebaseConfigured()) {
    return [{ name: "firebase", ok: false, detail: "Firebase not configured" }];
  }

  const [syncFailures, shardAudit, catalogIncomplete] = await Promise.all([
    countSyncFailuresByReason(chain),
    auditSyncFailurePolicyShards(chain),
    countCatalogIncompleteWithFailures(chain),
  ]);

  checks.push({
    name: "syncFailures.retryableTotal",
    ok: true,
    detail: syncFailures.retryableTotal,
  });
  checks.push({
    name: "syncFailures.missingPolicyShard",
    ok: shardAudit.missingPolicyShard === 0,
    detail: shardAudit,
  });
  checks.push({
    name: "catalogIncompleteWithFailures",
    ok: catalogIncomplete === 0,
    detail: catalogIncomplete,
  });

  let prodDeployments: number | null = null;
  try {
    const out = execSync("vercel ls nft-market --prod --yes", {
      encoding: "utf8",
      cwd: join(dirname(fileURLToPath(import.meta.url)), "../../apps/web"),
    });
    prodDeployments = out.split("\n").filter((line) => /https:\/\/.+\.vercel\.app/.test(line)).length;
  } catch {
    prodDeployments = null;
  }
  checks.push({
    name: "vercelProdDeployments",
    ok: prodDeployments === 1,
    detail:
      prodDeployments != null ? { count: prodDeployments } : { skipped: "vercel ls unavailable" },
  });

  return checks;
}

async function main(): Promise<void> {
  const strict = process.argv.includes("--strict");
  const chainArg = process.argv.find((arg) => arg.startsWith("--chain="));
  const chain = (chainArg?.slice("--chain=".length) ?? DEFAULT_CHAIN) as ChainId;
  if (!LIVE_CHAINS.includes(chain)) {
    throw new Error(`Unsupported chain: ${chain}`);
  }

  const checks = await collectRegoChecks(chain);
  const failed = checks.filter((check) => !check.ok);
  console.log(
    JSON.stringify(
      {
        chain,
        strict,
        ok: failed.length === 0,
        checks,
      },
      null,
      2,
    ),
  );
  if (strict && failed.length) process.exit(1);
}

const isDirect =
  process.argv[1]?.endsWith("verify-indexer-rego.ts") ||
  process.argv[1]?.endsWith("verify-indexer-rego.js");

if (isDirect) {
  main().catch((error) => {
    console.error(error);
    process.exit(1);
  });
}
