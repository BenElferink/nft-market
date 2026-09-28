import type { CollectionRecord } from "./models.ts";

/** Fallback label when a collection has no owner-set or derived title. */
export function defaultCollectionTitle(policyId: string): string {
  return `Policy ${policyId.slice(0, 8)}`;
}

/** A collection is listed once it has indexed NFTs. An unfinished catalog still counts. */
export function collectionHasAssets(collection: Pick<CollectionRecord, "assetCount">): boolean {
  return (collection.assetCount ?? 0) > 0;
}
