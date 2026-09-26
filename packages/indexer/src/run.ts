import { indexerConfig } from "./config.ts";
import { firebaseConfigured } from "./firebase.ts";
import { indexOnce } from "./jobs.ts";

export async function runIndexer(): Promise<
  { scanned: number; listings: number; complete: boolean } | { skipped: true }
> {
  if (!firebaseConfigured() || !indexerConfig()) return { skipped: true };
  const result = await indexOnce();
  return { scanned: result.scanned, listings: result.listings, complete: result.complete };
}
