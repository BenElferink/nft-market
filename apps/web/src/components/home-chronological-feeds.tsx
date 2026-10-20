"use client";

import { useCallback, useState } from "react";
import type { Listing, Sale, Venue } from "@aggro/types";
import { publicAPI } from "@/lib/public-api";
import { useCursorResults } from "@/lib/use-cursor-results";
import { useSpentListingIds } from "@/lib/spent-listings";
import { useActivityRange, useFeedChainFilter } from "./home-feed-filters";
import { useWalletSession } from "./wallet-session";
import { MarketFeed } from "./market-feed";
import { MarketListingRow, MarketSaleRow } from "./market-feed-row";
import styles from "./market-feed.module.css";

const getKey = (item: Listing | Sale) => `${item.chain || "cardano"}:${item.id}`;

function ChronologicalFeed({ kind, initialAsOf }: { kind: "listings" | "sales"; initialAsOf?: number }) {
  const [query, setQuery] = useState("");
  const [venue, setVenue] = useState<Venue>();
  const [asOf, setAsOf] = useState(() => initialAsOf ?? Date.now());
  const [revision, setRevision] = useState(0);
  const [chain] = useFeedChainFilter();
  const [range] = useActivityRange();
  const session = useWalletSession();
  const q = query.trim();
  const from = range === "all" ? undefined : Math.max(0, asOf - range * 86_400_000);
  const loadPage = useCallback((cursor: string | undefined, signal: AbortSignal) => {
    const options = { query: { q, chain, venue, from, asOf, cursor, limit: 36 }, signal };
    return kind === "listings" ? publicAPI.listingsPage(options) : publicAPI.salesPage(options);
  }, [kind, q, chain, venue, from, asOf]);
  const results = useCursorResults<Listing | Sale>({
    queryKey: JSON.stringify([kind, q, chain, venue, from, asOf, revision, session.address, session.connectedChain, session.networkId]),
    loadPage, getKey, label: kind === "listings" ? "Listings" : "Sales",
  });
  const spent = useSpentListingIds();
  const items = kind === "listings" ? results.items.filter(item => !spent.has(item.id)) : results.items;
  const refresh = () => { setAsOf(Date.now()); setRevision(value => value + 1); };
  return <MarketFeed
    title={kind === "listings" ? "Live listings" : "Recent sales"}
    testId={kind === "listings" ? "live-listings" : "recent-sales"}
    items={items} asOf={asOf} loading={results.loading} error={Boolean(results.error)}
    onRefresh={refresh} source="Newest first · Indexed records through the last refresh."
    empty={kind === "listings" && results.items.length > 0 && results.hasMore
      ? "No available listings in the loaded records. Load more to check older records."
      : `No ${kind} match these filters.`}
    filters={{ query, venue, onQuery: setQuery, onVenue: setVenue }}
    pagination={{ hasMore: results.hasMore, loadMore: results.loadMore, retry: results.retry }}
    render={item => "soldAt" in item ? <MarketSaleRow sale={item} /> : <MarketListingRow listing={item} />}
  />;
}

/** Chronological records are independent from the ranked Top Sold desk. */
export function HomeChronologicalFeeds({ asOf }: { asOf?: number }) {
  return <div className={styles.feeds}>
    <ChronologicalFeed kind="listings" initialAsOf={asOf} />
    <ChronologicalFeed kind="sales" initialAsOf={asOf} />
  </div>;
}
