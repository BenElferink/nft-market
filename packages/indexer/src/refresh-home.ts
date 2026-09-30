import type { ChainId } from "@aggro/types";
import { collectionHasNfts, isCatalogNft, resolveChain } from "@aggro/types";
import { buildHomeRollup } from "./home.ts";
import {
  countCollectionBids,
  countDocs,
  fetchCollections,
  fetchRecentListings,
  fetchRecentOffers,
  fetchRecentSales,
  fetchSalesSince,
  persistHome,
  sumOfferLovelace,
  type HomeStats,
} from "./firebase.ts";
import { SHELL_LISTING_CAP, SHELL_SALE_CAP } from "./shell.ts";
import { sumSaleVolumeLovelace } from "./stats.ts";

/** Rebuild `index/home` from full Firestore counts (hero chips + shell feed). */
export async function refreshHomeForChain(chain: ChainId): Promise<HomeStats> {
  const since24h = Date.now() - 24 * 60 * 60 * 1000;
  const [
    offerCount,
    collectionBidCount,
    listings,
    offers,
    sales,
    collections,
    offerTvlLovelace,
    sales24h,
  ] = await Promise.all([
    countDocs("offers", chain),
    countCollectionBids(chain),
    fetchRecentListings(SHELL_LISTING_CAP, chain),
    fetchRecentOffers(SHELL_LISTING_CAP, chain),
    fetchRecentSales(SHELL_SALE_CAP, chain),
    fetchCollections(),
    sumOfferLovelace(chain),
    fetchSalesSince(since24h, 10_000, chain),
  ]);
  const home = buildHomeRollup({
    listings: listings.filter((listing) => isCatalogNft(listing.asset)),
    offers,
    sales: sales.filter((sale) => isCatalogNft(sale.asset)),
    collections: collections.filter(
      (row) => resolveChain(row.chain) === chain && collectionHasNfts(row),
    ),
    offerCount,
    collectionBidCount,
    offerTvlLovelace,
    volume24hLovelace: sumSaleVolumeLovelace(sales24h, 1),
  });
  await persistHome(home, chain);
  return home;
}
