"use client";

import { listingHasAsk } from "@aggro/types";
import { publicAPI } from "@/lib/public-api";
import { useMarketSnapshot } from "@/lib/use-market-snapshot";
import { MarketFeed } from "@/components/market-feed";
import { MarketListingRow } from "@/components/market-feed-row";
import { useSpentListingIds } from "@/lib/spent-listings";

async function loadListings(signal: AbortSignal) {
  const items = await publicAPI.listings({ signal });
  return { items: items.filter(listingHasAsk), asOf: Date.now() };
}

export function HomeLiveListings() {
  const feed = useMarketSnapshot(loadListings);
  const spent = useSpentListingIds();
  const items = feed.items.filter((item) => !spent.has(item.id));
  return (
    <MarketFeed
      title="Live listings"
      testId="live-listings"
      {...feed}
      items={items}
      onRefresh={feed.reload}
      source="Up to 500 latest listings. Refresh to check for new asks."
      empty="No live listings are available yet."
      render={(listing) => <MarketListingRow listing={listing} />}
    />
  );
}
