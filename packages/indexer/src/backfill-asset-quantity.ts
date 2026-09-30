/** @deprecated Use backfill-assets.ts — quantity-only backfill is merged there. */
import { main } from "./backfill-assets.ts";

console.error("Deprecated: use packages/indexer/src/backfill-assets.ts instead.");
main().catch((error) => {
  console.error(error);
  process.exit(1);
});
