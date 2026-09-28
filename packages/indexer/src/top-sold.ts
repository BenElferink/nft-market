import type { ChainId, CollectionRecord, Listing, Sale } from "@aggro/types";
import { resolveChain } from "@aggro/types";

export const SALE_WINDOWS_DAYS = [1, 7, 30, 90, 365, Number.POSITIVE_INFINITY] as const;
export const SALE_RANGE_DAYS = [1, 7, 30, 90] as const;

export type SaleWindowDays = (typeof SALE_WINDOWS_DAYS)[number];
export type SaleRangeDays = (typeof SALE_RANGE_DAYS)[number];

export type TopSoldResult = {
  sales: Sale[];
  windowDays: SaleWindowDays;
};

const DAY_MS = 24 * 60 * 60 * 1000;

function priceDesc(a: Sale, b: Sale): number {
  const left = BigInt(a.priceLovelace);
  const right = BigInt(b.priceLovelace);
  if (left === right) return Date.parse(b.soldAt) - Date.parse(a.soldAt);
  return left < right ? 1 : -1;
}

function salesInWindow(sales: Sale[], days: number, now: number): Sale[] {
  const cutoff = Number.isFinite(days) ? now - days * DAY_MS : 0;
  return sales.filter((sale) => {
    const at = Date.parse(sale.soldAt);
    return Number.isFinite(at) && at <= now && at >= cutoff;
  });
}

function rankWindow(sales: Sale[], days: number, now: number, limit: number): Sale[] {
  const best = new Map<string, Sale>();
  for (const sale of salesInWindow(sales, days, now)) {
    const prev = best.get(sale.asset.unit);
    if (!prev || priceDesc(sale, prev) < 0) best.set(sale.asset.unit, sale);
  }
  return [...best.values()].sort(priceDesc).slice(0, limit);
}

export type RankedCollection = {
  collection: CollectionRecord;
  salesCount: number;
  /** Sale volume in the ranked window, not all-time `collection.volumeLovelace`. */
  volumeLovelace: string;
};

/** Collections ranked by sale volume in a pinned window. Defaults to the top 10 with at least one sale. */
export function rankCollectionsBySales(
  collections: CollectionRecord[],
  sales: Sale[],
  opts: { windowDays: SaleWindowDays; now?: number; chain?: ChainId; limit?: number },
): RankedCollection[] {
  const now = opts.now ?? Date.now();
  const limit = opts.limit ?? 10;
  const scopedCollections = collections.filter(
    (collection) => !opts.chain || resolveChain(collection.chain) === opts.chain,
  );
  const scopedSales = sales.filter((sale) => !opts.chain || resolveChain(sale.chain) === opts.chain);
  const tallies = new Map<string, { count: number; volume: bigint }>();
  for (const sale of salesInWindow(scopedSales, opts.windowDays, now)) {
    const prev = tallies.get(sale.collectionPolicyId) ?? { count: 0, volume: 0n };
    tallies.set(sale.collectionPolicyId, {
      count: prev.count + 1,
      volume: prev.volume + BigInt(sale.priceLovelace),
    });
  }
  return scopedCollections
    .map((collection) => {
      const tally = tallies.get(collection.policyId);
      return {
        collection,
        salesCount: tally?.count ?? 0,
        volume: tally?.volume ?? 0n,
      };
    })
    .filter((row) => row.salesCount > 0)
    .sort((left, right) => {
      if (left.volume !== right.volume) return left.volume < right.volume ? 1 : -1;
      if (left.salesCount !== right.salesCount) return right.salesCount - left.salesCount;
      return left.collection.title.localeCompare(right.collection.title);
    })
    .slice(0, limit)
    .map(({ collection, salesCount, volume }) => ({
      collection,
      salesCount,
      volumeLovelace: volume.toString(),
    }));
}

/** Highest unique sales. Pass `windowDays` to pin a range; otherwise widen 24h → 7d → 30d → 90d → 1y → all-time. */
export function topSoldSales(
  sales: Sale[],
  opts?: { now?: number; limit?: number; chain?: ChainId; windowDays?: SaleWindowDays },
): TopSoldResult {
  const now = opts?.now ?? Date.now();
  const limit = opts?.limit ?? 10;
  const scoped = sales.filter((sale) => !opts?.chain || resolveChain(sale.chain) === opts.chain);

  if (opts?.windowDays != null) {
    return {
      sales: rankWindow(scoped, opts.windowDays, now, limit),
      windowDays: opts.windowDays,
    };
  }

  for (const days of SALE_WINDOWS_DAYS) {
    const ranked = rankWindow(scoped, days, now, limit);
    if (ranked.length === 0) continue;
    return { sales: ranked, windowDays: days };
  }

  return { sales: [], windowDays: Number.POSITIVE_INFINITY };
}

export function saleWindowLabel(days: SaleWindowDays): string {
  if (days === 1) return "24h";
  if (!Number.isFinite(days)) return "all-time";
  if (days === 365) return "1y";
  return `${days}d`;
}

/** Prefer the live listing for an asset; otherwise surface the sale itself as a desk card. */
export function listingsFromSales(sales: Sale[], listings: Listing[]): Listing[] {
  return sales.map((sale) => {
    const live = listings.find((listing) => listing.asset.unit === sale.asset.unit);
    if (live) return { ...live, priceLovelace: sale.priceLovelace };
    return {
      id: sale.id,
      venue: sale.venue,
      chain: sale.chain,
      utxo: { txHash: sale.id, index: 0 },
      asset: sale.asset,
      name: sale.name,
      image: sale.image,
      priceLovelace: sale.priceLovelace,
      seller: "",
      collectionPolicyId: sale.collectionPolicyId,
    };
  });
}
