import type { CollectionRecord, Listing, Offer, Sale } from "@aggro/types";
import { resolveChain } from "@aggro/types";
import { listingsForShell, SHELL_LISTING_CAP, SHELL_SALE_CAP } from "./shell.ts";
import type { HomeRollup, HomeWindows } from "./firebase.ts";
import { rankCollectionsBySales, topSoldSales } from "./top-sold.ts";
import type { RankedCollection } from "./top-sold.ts";

export function buildHomeRollup(input: {
  listings: Listing[];
  offers: Offer[];
  sales: Sale[];
  collections: CollectionRecord[];
  listingCount: number;
  offerCount: number;
  collectionBidCount: number;
  now?: number;
}): HomeRollup {
  const now = input.now ?? Date.now();
  const listings = listingsForShell(input.listings, SHELL_LISTING_CAP);
  const offers = input.offers.slice(0, SHELL_LISTING_CAP);
  const sales = [...input.sales]
    .sort((left, right) => Date.parse(right.soldAt) - Date.parse(left.soldAt))
    .slice(0, SHELL_SALE_CAP);
  const topSold: HomeWindows<Sale[]> = {
    1: topSoldSales(input.sales, { now, limit: 10, windowDays: 1 }).sales,
    7: topSoldSales(input.sales, { now, limit: 10, windowDays: 7 }).sales,
    30: topSoldSales(input.sales, { now, limit: 10, windowDays: 30 }).sales,
  };
  const topCollections: HomeWindows<RankedCollection[]> = {
    1: rankCollectionsBySales(input.collections, input.sales, { now, limit: 10, windowDays: 1 }),
    7: rankCollectionsBySales(input.collections, input.sales, { now, limit: 10, windowDays: 7 }),
    30: rankCollectionsBySales(input.collections, input.sales, { now, limit: 10, windowDays: 30 }),
  };
  const featuredIds = new Set<string>([
    ...listings.map((row) => `${resolveChain(row.chain)}:${row.collectionPolicyId}`),
    ...topCollections[1].map((row) => `${resolveChain(row.collection.chain)}:${row.collection.policyId}`),
    ...topCollections[7].map((row) => `${resolveChain(row.collection.chain)}:${row.collection.policyId}`),
    ...topCollections[30].map((row) => `${resolveChain(row.collection.chain)}:${row.collection.policyId}`),
  ]);
  const collections = input.collections.filter((row) =>
    featuredIds.has(`${resolveChain(row.chain)}:${row.policyId}`),
  );
  return {
    listingCount: input.listingCount,
    offerCount: input.offerCount,
    collectionBidCount: input.collectionBidCount,
    listings,
    offers,
    sales,
    collections,
    topSold,
    topCollections,
    updatedAt: now,
  };
}

export function mergeHomeRollups(parts: HomeRollup[]): HomeRollup {
  const live = parts.filter(Boolean);
  if (live.length <= 1) return live[0] ?? buildHomeRollup({
    listings: [],
    offers: [],
    sales: [],
    collections: [],
    listingCount: 0,
    offerCount: 0,
    collectionBidCount: 0,
  });
  const collections = [
    ...new Map(
      live.flatMap((part) => part.collections).map((row) => [`${resolveChain(row.chain)}:${row.policyId}`, row]),
    ).values(),
  ];
  return buildHomeRollup({
    listings: live.flatMap((part) => part.listings),
    offers: live.flatMap((part) => part.offers),
    sales: live.flatMap((part) => part.sales),
    collections,
    listingCount: live.reduce((sum, part) => sum + part.listingCount, 0),
    offerCount: live.reduce((sum, part) => sum + part.offerCount, 0),
    collectionBidCount: live.reduce((sum, part) => sum + part.collectionBidCount, 0),
    now: Math.max(...live.map((part) => part.updatedAt)),
  });
}
