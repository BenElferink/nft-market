import type { Listing } from "@aggro/types";
import type { Catalog } from "./seed.ts";
import { sumOfferTvlLovelace, sumSaleVolumeLovelace } from "./stats.ts";

export const SHELL_LISTING_CAP = 240;
export const SHELL_SALE_CAP = 2_000;
export const SITEMAP_LISTING_CAP = 2_000;

function recency(listing: Listing): number {
  if (!listing.listedAt) return 0;
  const at = Date.parse(listing.listedAt);
  return Number.isFinite(at) ? at : 0;
}

export function listingsForShell(listings: readonly Listing[], cap = SHELL_LISTING_CAP): Listing[] {
  return [...listings]
    .sort((left, right) => {
      const cmp = recency(right) - recency(left);
      return cmp !== 0 ? cmp : left.name.localeCompare(right.name);
    })
    .slice(0, cap);
}

export function toShellCatalog(catalog: Catalog): Catalog {
  const sales = [...(catalog.sales ?? [])].sort(
    (left, right) => Date.parse(right.soldAt) - Date.parse(left.soldAt),
  );
  return {
    listings: listingsForShell(catalog.listings),
    offers: catalog.offers.slice(0, SHELL_LISTING_CAP),
    collections: catalog.collections,
    sales: sales.slice(0, SHELL_SALE_CAP),
    offerCount: catalog.offerCount ?? catalog.offers.length,
    listingCount: catalog.listingCount ?? catalog.listings.length,
    collectionCount: catalog.collectionCount ?? catalog.collections.length,
    offerTvlLovelace: catalog.offerTvlLovelace ?? sumOfferTvlLovelace(catalog.offers),
    volume24hLovelace: catalog.volume24hLovelace ?? sumSaleVolumeLovelace(sales, 1),
  };
}
