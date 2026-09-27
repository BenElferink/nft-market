import { kupoConfig } from "./config.ts";
import { firebaseConfigured } from "./firebase.ts";
import { indexOnce } from "./jobs.ts";

export async function runIndexer(): Promise<
  { scanned: number; listings: number; offers: number; complete: boolean } | { skipped: true; reason: string }
> {
  if (!firebaseConfigured()) {
    return { skipped: true, reason: "firebase" };
  }
  if (!kupoConfig()) {
    return { skipped: true, reason: "kupo" };
  }
  const result = await indexOnce();
  return {
    scanned: result.scanned,
    listings: result.listings,
    offers: result.offers,
    complete: result.complete,
  };
}
