"use client";

import { useMemo } from "react";
import type { Sale } from "@aggro/types";
import { publicAPI } from "@/lib/public-api";
import { useMarketSnapshot } from "@/lib/use-market-snapshot";
import { MarketFeed } from "@/components/market-feed";
import { MarketSaleRow } from "@/components/market-feed-row";

async function loadSales(signal: AbortSignal) {
  const catalog = await publicAPI.home({ signal });
  return { items: catalog.sales, asOf: Date.now() };
}

/** Chronological supplied home sales, never the distinct-asset price rankings. */
export function HomeRecentSales({
  sales,
  asOf,
}: {
  sales: Sale[];
  asOf: number;
}) {
  const initial = useMemo(() => ({ items: sales, asOf }), [sales, asOf]);
  const feed = useMarketSnapshot(loadSales, initial);
  return (
    <MarketFeed
      title="Recent sales"
      testId="recent-sales"
      {...feed}
      onRefresh={feed.reload}
      source="Available sales history."
      empty="Recent sales are not available yet."
      render={(sale) => <MarketSaleRow sale={sale} />}
    />
  );
}
