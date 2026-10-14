import type { Catalog } from "@aggro/api";
import type { Listing } from "@aggro/types";
export const SHELL_LISTING_CAP = 240;
export const SITEMAP_LISTING_CAP = 2000;
export function listingsForShell(listings: readonly Listing[], cap = SHELL_LISTING_CAP): Listing[] {
 return [...listings].sort((a,b)=>(Date.parse(b.listedAt??"")||0)-(Date.parse(a.listedAt??"")||0)||a.name.localeCompare(b.name)).slice(0,cap);
}
export function listingsForSitemap(listings: readonly Listing[]): Listing[] { return listingsForShell(listings,SITEMAP_LISTING_CAP); }
export function catalogForShell(catalog: Catalog): Catalog { return { ...catalog, listings:listingsForShell(catalog.listings), offers:catalog.offers.slice(0,SHELL_LISTING_CAP) }; }
