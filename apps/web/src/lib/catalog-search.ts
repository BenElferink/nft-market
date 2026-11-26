import type { CollectionRecord, Listing } from "@aggro/types";
import { assetPath, collectionHasNfts, collectionPath, isCatalogNft } from "@aggro/types";
import { isAggroFeeReceiptPolicy, isAggroFeeReceiptUnit } from "@/lib/fee-receipts";

export type SearchHit = {
  kind: "collection" | "asset";
  title: string;
  href: string;
  hint: string;
  /** Catalogue unit serving the row's image: the asset itself, or a collection's logo unit. */
  unit?: string;
};

/** Rows the dropdown loads and scrolls through; the results page pages further. */
export const SEARCH_DROPDOWN_LIMIT = 30;

function haystack(...parts: Array<string | undefined>): string {
  return parts.filter(Boolean).join(" ").toLowerCase();
}

export function compactHexQuery(query: string): string {
  return query.trim().toLowerCase().replace(/^0x/, "").replace(/\s+/g, "");
}

export function isHexIdQuery(query: string): boolean {
  const hex = compactHexQuery(query);
  return hex.length >= 8 && /^[0-9a-f]+$/.test(hex);
}

function matchesSearch(query: string, ...parts: Array<string | undefined>): boolean {
  const needle = query.trim().toLowerCase();
  if (!needle) return false;
  if (haystack(...parts).includes(needle)) return true;
  const hex = compactHexQuery(query);
  if (hex.length < 8 || !/^[0-9a-f]+$/.test(hex)) return false;
  return parts.some((part) => part?.toLowerCase().includes(hex));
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
    if (!collectionHasNfts(collection) || isAggroFeeReceiptPolicy(collection.policyId)) continue;
    if (matchesSearch(query, collection.title, collection.policyId)) {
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
    if (!isCatalogNft(listing.asset) || isAggroFeeReceiptUnit(listing.asset.unit)) continue;
    if (
      matchesSearch(
        query,
        listing.name,
        listing.asset.unit,
        listing.asset.assetName,
        listing.asset.policyId,
      )
    ) {
      hits.push({
        kind: "asset",
        title: listing.name,
        href: assetPath(listing.asset.unit, listing.chain),
        hint: listing.asset.unit.slice(-8),
        unit: listing.asset.unit,
      });
    }
    if (hits.length >= limit) return hits;
  }
  return hits;
}

export function mergeSearchHits(primary: SearchHit[], secondary: SearchHit[], limit = SEARCH_DROPDOWN_LIMIT): SearchHit[] {
  const hits: SearchHit[] = [];
  const seen = new Set<string>();
  for (const hit of [...primary, ...secondary]) {
    if (seen.has(hit.href)) continue;
    seen.add(hit.href);
    hits.push(hit);
    if (hits.length >= limit) break;
  }
  return hits;
}
