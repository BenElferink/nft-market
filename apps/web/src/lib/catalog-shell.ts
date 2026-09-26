import type { Catalog } from "@aggro/indexer";
import type { Listing } from "@aggro/types";
import { sortListingsByRecent } from "./catalog-sort";

/** Keep RSC payloads bounded now that mainnet scans return tens of thousands of asks. */
export const SHELL_LISTING_CAP = 240;
export const SITEMAP_LISTING_CAP = 2_000;

export function listingsForShell(listings: readonly Listing[]): Listing[] {
  return sortListingsByRecent(listings).slice(0, SHELL_LISTING_CAP);
}

export function listingsForSitemap(listings: readonly Listing[]): Listing[] {
  return sortListingsByRecent(listings).slice(0, SITEMAP_LISTING_CAP);
}

export function catalogForShell(catalog: Catalog): Catalog {
  return {
    ...catalog,
    listings: listingsForShell(catalog.listings),
    offers: catalog.offers.slice(0, SHELL_LISTING_CAP),
  };
}
