import type { CollectionRecord, Listing } from "@aggro/types";
import { assetPath, collectionPath } from "@aggro/types";

export type SearchHit = {
  kind: "collection" | "asset";
  title: string;
  href: string;
  hint: string;
};

function haystack(...parts: Array<string | undefined>): string {
  return parts.filter(Boolean).join(" ").toLowerCase();
}

export function searchCatalog(
  catalog: { listings: readonly Listing[]; collections: readonly CollectionRecord[] },
  query: string,
  limit = 12,
): SearchHit[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return [];
  const hits: SearchHit[] = [];
  for (const collection of catalog.collections) {
    if (haystack(collection.title, collection.policyId).includes(needle)) {
      hits.push({
        kind: "collection",
        title: collection.title,
        href: collectionPath(collection.policyId, collection.chain),
        hint: collection.policyId.slice(0, 8),
      });
    }
    if (hits.length >= limit) return hits;
  }
  for (const listing of catalog.listings) {
    if (haystack(listing.name, listing.asset.unit, listing.asset.assetName, listing.asset.policyId).includes(needle)) {
      hits.push({
        kind: "asset",
        title: listing.name,
        href: assetPath(listing.asset.unit, listing.chain),
        hint: listing.asset.unit.slice(-8),
      });
    }
    if (hits.length >= limit) return hits;
  }
  return hits;
}
