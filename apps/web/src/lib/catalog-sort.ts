import type { ChainId, CollectionRecord, Listing } from "@aggro/types";
import { collectionHasNfts, isCatalogNft, listingHasAsk, matchesChain } from "@aggro/types";
import { isAggroFeeReceiptPolicy, isAggroFeeReceiptUnit } from "@/lib/fee-receipts";

export function compareLovelace(left?: string, right?: string): number {
  let a = 0n;
  let b = 0n;
  try {
    a = BigInt(left ?? "0");
  } catch {
    a = 0n;
  }
  try {
    b = BigInt(right ?? "0");
  } catch {
    b = 0n;
  }
  if (a === b) return 0;
  return a < b ? -1 : 1;
}

export type SortDir = "asc" | "desc";

export const COLLECTION_SORTS = [
  { value: "volume", label: "Volume" },
  { value: "floor", label: "Floor" },
  { value: "title", label: "Name" },
] as const;

export type CollectionSort = (typeof COLLECTION_SORTS)[number]["value"];

export const POLICY_FILTERS = [
  { value: "all", label: "All" },
  { value: "locked", label: "Locked" },
  { value: "open", label: "Open" },
] as const;

export type PolicyFilter = (typeof POLICY_FILTERS)[number]["value"];

export const ASSET_SORTS = [
  { value: "price", label: "Price" },
  { value: "name", label: "Name" },
] as const;

export type AssetSort = (typeof ASSET_SORTS)[number]["value"];

const SKIP_TRAITS = new Set(["Collection", "Name", "Policy"]);

export function sortCollections(
  rows: readonly CollectionRecord[],
  sort: CollectionSort = "volume",
  dir: SortDir = "desc",
): CollectionRecord[] {
  const sign = dir === "desc" ? -1 : 1;
  return [...rows].sort((left, right) => {
    let cmp = 0;
    if (sort === "title") cmp = left.title.localeCompare(right.title);
    else if (sort === "floor") cmp = compareLovelace(left.floorLovelace, right.floorLovelace);
    else cmp = compareLovelace(left.volumeLovelace, right.volumeLovelace);
    if (cmp !== 0) return cmp * sign;
    return left.title.localeCompare(right.title);
  });
}

export function filterCollections(
  rows: readonly CollectionRecord[],
  opts: { query?: string; policy?: PolicyFilter; chain?: ChainId },
): CollectionRecord[] {
  const needle = opts.query?.trim().toLowerCase() ?? "";
  const policy = opts.policy ?? "all";
  return rows.filter((collection) => {
    if (!collectionHasNfts(collection) || isAggroFeeReceiptPolicy(collection.policyId)) return false;
    if (!matchesChain(collection.chain, opts.chain)) return false;
    if (policy === "locked" && collection.policyLocked !== true) return false;
    if (policy === "open" && collection.policyLocked !== false) return false;
    if (!needle) return true;
    return (
      collection.title.toLowerCase().includes(needle) ||
      collection.description.toLowerCase().includes(needle) ||
      collection.policyId.toLowerCase().includes(needle)
    );
  });
}

export function listingRecency(listing: Listing): number {
  if (!listing.listedAt) return 0;
  const at = Date.parse(listing.listedAt);
  return Number.isFinite(at) ? at : 0;
}

export function listingWithinDays(listing: Listing, days: number, now = Date.now()): boolean {
  if (!listing.listedAt) return true;
  const at = Date.parse(listing.listedAt);
  if (!Number.isFinite(at)) return true;
  return at >= now - days * 86_400_000;
}

/** Newest asks first. Listings without `listedAt` sort last. */
export function sortListingsByRecent(listings: readonly Listing[]): Listing[] {
  return [...listings].sort((left, right) => {
    const cmp = listingRecency(right) - listingRecency(left);
    if (cmp !== 0) return cmp;
    return left.name.localeCompare(right.name);
  });
}

export function sortAssets(
  listings: readonly Listing[],
  sort: AssetSort = "price",
  dir: SortDir = "asc",
): Listing[] {
  const sign = dir === "desc" ? -1 : 1;
  return [...listings].sort((left, right) => {
    if (sort === "price") {
      const leftAsk = listingHasAsk(left) ? 0 : 1;
      const rightAsk = listingHasAsk(right) ? 0 : 1;
      if (leftAsk !== rightAsk) return leftAsk - rightAsk;
    }
    const cmp = sort === "name" ? left.name.localeCompare(right.name) : compareLovelace(left.priceLovelace, right.priceLovelace);
    if (cmp !== 0) return cmp * sign;
    return left.name.localeCompare(right.name);
  });
}

export function traitFacets(listings: readonly Listing[]): { trait: string; values: string[] }[] {
  const map = new Map<string, Set<string>>();
  for (const listing of listings) {
    for (const row of listing.traits ?? []) {
      if (SKIP_TRAITS.has(row.trait) || !row.value) continue;
      const set = map.get(row.trait) ?? new Set<string>();
      set.add(row.value);
      map.set(row.trait, set);
    }
  }
  return [...map.entries()]
    .map(([trait, values]) => ({
      trait,
      values: [...values].sort((a, b) => a.localeCompare(b)),
    }))
    .sort((a, b) => a.trait.localeCompare(b.trait));
}

export function filterAssets(
  listings: readonly Listing[],
  opts: { query?: string; traits?: Record<string, string>; chain?: ChainId },
): Listing[] {
  const needle = opts.query?.trim().toLowerCase() ?? "";
  const traits = opts.traits ?? {};
  return listings.filter((listing) => {
    if (!isCatalogNft(listing.asset) || isAggroFeeReceiptUnit(listing.asset.unit)) return false;
    if (!matchesChain(listing.chain, opts.chain)) return false;
    for (const [trait, value] of Object.entries(traits)) {
      if (!value) continue;
      if (!(listing.traits ?? []).some((row) => row.trait === trait && row.value === value)) return false;
    }
    if (!needle) return true;
    return (
      listing.name.toLowerCase().includes(needle) ||
      listing.venue.toLowerCase().includes(needle) ||
      listing.asset.assetName.toLowerCase().includes(needle) ||
      listing.asset.unit.toLowerCase().includes(needle) ||
      listing.asset.policyId.toLowerCase().includes(needle)
    );
  });
}
