import { DEFAULT_CHAIN, type ChainId } from "@aggro/types";
import { loadIndexerEnv } from "./load-env.ts";
import {
  auditSyncFailurePolicyShards,
  backfillSyncFailurePolicyShards,
  firebaseConfigured,
} from "./firebase.ts";

loadIndexerEnv();

async function main(): Promise<void> {
  if (!firebaseConfigured()) {
    throw new Error("Firebase not configured");
  }
  const apply = process.argv.includes("--apply");
  const chainArg = process.argv.find((arg) => arg.startsWith("--chain="));
  const chain = (chainArg?.slice("--chain=".length) ?? DEFAULT_CHAIN) as ChainId;
  const before = await auditSyncFailurePolicyShards(chain);
  const result = await backfillSyncFailurePolicyShards(chain, apply);
  const after = apply ? await auditSyncFailurePolicyShards(chain) : before;
  console.log(
    JSON.stringify(
      {
        chain,
        apply,
        before,
        updated: result.updated,
        after,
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
