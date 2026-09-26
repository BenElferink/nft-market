import type { Catalog } from "@aggro/indexer";
import type { Listing } from "@aggro/types";
import { listingsForShell, SITEMAP_LISTING_CAP, SHELL_LISTING_CAP, toShellCatalog } from "@aggro/indexer";

export { SHELL_LISTING_CAP, SITEMAP_LISTING_CAP, listingsForShell };

export function listingsForSitemap(listings: readonly Listing[]): Listing[] {
  return listingsForShell(listings, SITEMAP_LISTING_CAP);
}

export function catalogForShell(catalog: Catalog): Catalog {
  return toShellCatalog(catalog);
}
