import type { CollectionRecord } from "./models.ts";

/** A collection is listed once it has indexed NFTs. An unfinished catalog still counts. */
export function collectionHasAssets(collection: Pick<CollectionRecord, "assetCount">): boolean {
  return (collection.assetCount ?? 0) > 0;
}
