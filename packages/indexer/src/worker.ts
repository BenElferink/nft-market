import { loadIndexerEnv } from "./load-env.ts";
import { runIndexer } from "./run.ts";

loadIndexerEnv();

const once =
  process.argv.includes("--once") ||
  process.env.INDEXER_ONCE === "1" ||
  process.env.INDEXER_ONCE === "true";
const pollMs = Number(process.env.INDEXER_POLL_MS ?? 60_000);
const wait = Number.isFinite(pollMs) && pollMs > 0 ? pollMs : 60_000;

for (;;) {
  const result = await runIndexer();
  console.log(JSON.stringify({ at: new Date().toISOString(), ...result }));
  if ("skipped" in result && result.skipped) {
    if (result.reason === "kupo") {
      console.error("Set KUPO_URL (and KUPO_API_KEY for Demeter) then re-run pnpm indexer.");
    } else {
      console.error("Set FIREBASE_PROJECT_ID, FIREBASE_CLIENT_EMAIL, and FIREBASE_PRIVATE_KEY.");
    }
    process.exit(1);
  }
  if (once) break;
  await new Promise((resolve) => setTimeout(resolve, wait));
}