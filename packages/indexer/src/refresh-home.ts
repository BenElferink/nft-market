import type { ChainId } from "@aggro/types";
import { collectionHasNfts, isCatalogNft, resolveChain } from "@aggro/types";
import { buildHomeRollup } from "./home.ts";
import {
  countCollectionBids,
  countDocs,
  fetchCollectionsWithIndexedAssets,
  fetchRecentListings,
  fetchRecentOffers,
  fetchRecentSales,
  fetchSalesSince,
  persistHome,
  sumOfferLovelace,
  fetchMarketActivityStamps,
  type HomeStats,
} from "./db/index.ts";
import { SHELL_LISTING_CAP, SHELL_SALE_CAP } from "./shell.ts";
import { sumSaleVolumeLovelace } from "./stats.ts";

/** Rebuild `home_rollups` from listing, offer, and sale counts (hero chips + shell feed). */
export async function refreshHomeForChain(chain: ChainId): Promise<HomeStats> {
  const since24h = Date.now() - 24 * 60 * 60 * 1000;
  const [
    offerCount,
    collectionBidCount,
    listingCount,
    saleCount,
    listings,
    offers,
    sales,
    collections,
    offerTvlLovelace,
    sales24h,
  ] = await Promise.all([
    countDocs("offers", chain),
    countCollectionBids(chain),
    countDocs("listings", chain),
    countDocs("sales", chain),
    fetchRecentListings(SHELL_LISTING_CAP, chain),
    fetchRecentOffers(SHELL_LISTING_CAP, chain),
    fetchRecentSales(SHELL_SALE_CAP, chain),
    fetchCollectionsWithIndexedAssets(),
    sumOfferLovelace(chain),
    fetchSalesSince(since24h, 10_000, chain),
  ]);
  const scopedCollections = collections.filter(
    (row) => resolveChain(row.chain) === chain && collectionHasNfts(row),
  );
  const stamps = await fetchMarketActivityStamps(chain);
  const home = buildHomeRollup({
    listings: listings.filter((listing) => isCatalogNft(listing.asset)),
    offers,
    sales: sales.filter((sale) => isCatalogNft(sale.asset)),
    collections: scopedCollections,
    offerCount,
    collectionBidCount,
    listingCount,
    saleCount,
    collectionCount: scopedCollections.length,
    offerTvlLovelace,
    volume24hLovelace: sumSaleVolumeLovelace(sales24h, 1),
  });
  home.maxListedAtMs = stamps.listed;
  home.maxSoldAtMs = stamps.sold;
  await persistHome(home, chain);
  return home;
}
