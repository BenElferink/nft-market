import { kupoConfig } from "./config.ts";
import { firebaseConfigured } from "./firebase.ts";
import { indexFromKupo } from "./kupo-index.ts";

export async function runIndexer(): Promise<
  { scanned: number; listings: number; offers: number; complete: boolean } | { skipped: true; reason: string }
> {
  if (!firebaseConfigured()) {
    return { skipped: true, reason: "firebase" };
  }
  if (!kupoConfig()) {
    return { skipped: true, reason: "kupo" };
  }
  const result = await indexFromKupo();
  return {
    scanned: result.scanned,
    listings: result.listings,
    offers: result.offers,
    complete: result.complete,
  };
}