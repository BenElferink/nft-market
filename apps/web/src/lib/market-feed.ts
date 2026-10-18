import {
  matchesChain,
  matchesVenue,
  VENUE_LABEL,
  type ChainId,
  type Listing,
  type Sale,
  type Venue,
} from "@aggro/types";

export type MarketFeedItem = Listing | Sale;
export type MarketFeedFilters = {
  query: string;
  chain?: ChainId;
  venue?: Venue;
  range: number | "all";
  asOf: number;
};

export function marketFeedTime(item: MarketFeedItem): number {
  return Date.parse("soldAt" in item ? item.soldAt : (item.listedAt ?? ""));
}

/** All time retains undated active asks; a dated window needs a known event date. */
export function filterMarketFeed<T extends MarketFeedItem>(
  items: readonly T[],
  filters: MarketFeedFilters,
): T[] {
  const needle = filters.query.trim().toLowerCase();
  const cutoff =
    filters.range === "all"
      ? -Infinity
      : filters.asOf - filters.range * 86_400_000;
  return items
    .filter((item) => {
      const time = marketFeedTime(item);
      return (
        (Number.isFinite(time)
          ? time >= cutoff && time <= filters.asOf
          : filters.range === "all") &&
        matchesChain(item.chain, filters.chain) &&
        matchesVenue(item.venue, filters.venue) &&
        (!needle ||
          [
            item.name,
            item.asset.unit,
            item.asset.policyId,
            item.venue,
            VENUE_LABEL[item.venue],
          ].some((value) => value.toLowerCase().includes(needle)))
      );
    })
    .sort((a, b) => {
      const aTime = marketFeedTime(a),
        bTime = marketFeedTime(b);
      const aDated = Number.isFinite(aTime),
        bDated = Number.isFinite(bTime);
      if (aDated !== bDated) return aDated ? -1 : 1;
      return (aDated ? bTime - aTime : 0) || a.id.localeCompare(b.id);
    });
}
