import type { CollectionRecord, Listing, Offer, Sale } from "@aggro/types";
import { collectionHasNfts, isCatalogNft, resolveChain } from "@aggro/types";
import type { HomeStats, HomeWindows } from "./db/types.ts";
import { sumOfferTvlLovelace, sumSaleVolumeLovelace } from "./stats.ts";
import { rankCollectionsBySales, topSoldSales } from "./top-sold.ts";
import type { RankedCollection } from "./top-sold.ts";

export function buildHomeRollup(input: {
  listings: Listing[];
  offers: Offer[];
  sales: Sale[];
  collections: CollectionRecord[];
  offerCount: number;
  collectionBidCount: number;
  listingCount?: number;
  saleCount?: number;
  collectionCount?: number;
  offerTvlLovelace?: string;
  volume24hLovelace?: string;
  now?: number;
}): HomeStats {
  const now = input.now ?? Date.now();
  const sales = input.sales.filter((sale) => isCatalogNft(sale.asset));
  const collections = input.collections.filter(collectionHasNfts);
  const offerTvlLovelace = input.offerTvlLovelace ?? sumOfferTvlLovelace(input.offers);
  const volume24hLovelace = input.volume24hLovelace ?? sumSaleVolumeLovelace(sales, 1, now);
  const topSold: HomeWindows<Sale[]> = {
    1: topSoldSales(sales, { now, limit: 10, windowDays: 1 }).sales,
    7: topSoldSales(sales, { now, limit: 10, windowDays: 7 }).sales,
    30: topSoldSales(sales, { now, limit: 10, windowDays: 30 }).sales,
    90: topSoldSales(sales, { now, limit: 10, windowDays: 90 }).sales,
  };
  const topCollections: HomeWindows<RankedCollection[]> = {
    1: rankCollectionsBySales(collections, sales, { now, limit: 10, windowDays: 1 }),
    7: rankCollectionsBySales(collections, sales, { now, limit: 10, windowDays: 7 }),
    30: rankCollectionsBySales(collections, sales, { now, limit: 10, windowDays: 30 }),
    90: rankCollectionsBySales(collections, sales, { now, limit: 10, windowDays: 90 }),
  };
  return {
    offerCount: input.offerCount,
    collectionBidCount: input.collectionBidCount,
    listingCount: input.listingCount ?? input.listings.length,
    saleCount: input.saleCount,
    collectionCount: input.collectionCount ?? collections.length,
    offerTvlLovelace,
    volume24hLovelace,
    topSold,
    topCollections,
    updatedAt: now,
  };
}

export function mergeHomeRollups(parts: HomeStats[]): HomeStats {
  const live = parts.filter(Boolean);
  if (live.length <= 1) {
    const only = live[0];
    if (!only) {
      return buildHomeRollup({
        listings: [],
        offers: [],
        sales: [],
        collections: [],
        offerCount: 0,
        collectionBidCount: 0,
        listingCount: 0,
        collectionCount: 0,
      });
    }
    return {
      ...only,
      listingCount: only.listingCount ?? 0,
      collectionCount: only.collectionCount ?? 0,
    };
  }
  const sales = live.flatMap((part) => [
    ...part.topSold[1],
    ...part.topSold[7],
    ...part.topSold[30],
    ...part.topSold[90],
  ]);
  const collections = live.flatMap((part) => [
    ...part.topCollections[1].map((row) => row.collection),
    ...part.topCollections[7].map((row) => row.collection),
    ...part.topCollections[30].map((row) => row.collection),
    ...part.topCollections[90].map((row) => row.collection),
  ]);
  return buildHomeRollup({
    listings: [],
    offers: [],
    sales,
    collections: [
      ...new Map(
        collections.map((row) => [`${resolveChain(row.chain)}:${row.policyId}`, row] as const),
      ).values(),
    ],
    offerCount: live.reduce((sum, part) => sum + part.offerCount, 0),
    collectionBidCount: live.reduce((sum, part) => sum + part.collectionBidCount, 0),
    listingCount: live.reduce((sum, part) => sum + (part.listingCount ?? 0), 0),
    saleCount: live.reduce((sum, part) => sum + (part.saleCount ?? 0), 0),
    collectionCount: live.reduce((sum, part) => sum + (part.collectionCount ?? 0), 0),
    offerTvlLovelace: live
      .reduce((sum, part) => sum + BigInt(part.offerTvlLovelace ?? "0"), 0n)
      .toString(),
    volume24hLovelace: live
      .reduce((sum, part) => sum + BigInt(part.volume24hLovelace ?? "0"), 0n)
      .toString(),
    now: Math.max(...live.map((part) => part.updatedAt)),
  });
}
