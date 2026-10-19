"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import type { Venue } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";
import { publicAPI } from "@/lib/public-api";
import { useCursorResults } from "@/lib/use-cursor-results";
import { useFeedChainFilter } from "@/components/home-feed-filters";
import { ActivityCard } from "@/components/activity-card";
import { VenueFilter } from "@/components/venue-filter";

const getKey = (event: ActivityEvent) => `${event.chain || "cardano"}:${event.id}`;

export function HomeActivityGrid() {
  const [chain] = useFeedChainFilter();
  const [venue, setVenue] = useState<Venue>();
  const sentinel = useRef<HTMLDivElement>(null);
  const loadPage = useCallback((cursor: string | undefined, signal: AbortSignal) => publicAPI.activityPage({ query: { chain, venue, cursor, limit: 36 }, signal }), [chain, venue]);
  const results = useCursorResults({ queryKey: `${chain || "all"}:${venue || "all"}`, loadPage, getKey });
  const { loading, error, hasMore, loadMore } = results;

  useEffect(() => {
    const node = sentinel.current;
    if (!node || loading || error || !hasMore || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver(entries => {
      if (entries.some(entry => entry.isIntersecting)) loadMore();
    }, { rootMargin: "240px 0px" });
    observer.observe(node);
    return () => observer.disconnect();
  }, [loading, error, hasMore, loadMore]);

  return <section className="space-y-4" data-testid="home-activity-grid" aria-labelledby="home-activity-heading">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div><h2 id="home-activity-heading" className="text-xl font-semibold tracking-tight">Market activity</h2><p className="mt-1 text-sm text-muted">Every event, newest first · All time</p></div>
      <VenueFilter value={venue} onChange={setVenue} testId="activity-venue" />
    </div>
    {!results.loaded && loading ? <div role="status" aria-label="Loading activity" className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
      {Array.from({ length: 12 }, (_, index) => <div key={index} className="aspect-[3/4] animate-pulse rounded-2xl bg-muted/20 motion-reduce:animate-none" />)}
      <span className="sr-only">Loading activity…</span>
    </div> : null}
    {results.items.length ? <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4" data-testid="activity-card-grid">{results.items.map(event => <ActivityCard key={getKey(event)} event={event} />)}</div> : null}
    {error ? <div role="alert" className="flex flex-wrap items-center gap-3 text-sm text-danger"><p>{error}</p><button type="button" className="btn-ghost px-3 py-2" onClick={results.retry}>Retry</button></div> : null}
    {results.loaded && !results.items.length && !error ? <p className="text-sm text-muted">No activity matches these filters.</p> : null}
    {results.loaded && hasMore && !error ? <div className="flex justify-center"><button type="button" data-testid="activity-load-more" className="btn-ghost px-4 py-2" disabled={loading} onClick={loadMore}>{loading ? "Loading activity…" : "Load more activity"}</button></div> : null}
    {results.loaded && !hasMore && results.items.length ? <p role="status" className="text-center text-xs text-muted">You’ve reached the end of recorded activity.</p> : null}
    {results.loaded && loading ? <p role="status" className="sr-only">Loading activity…</p> : null}
    <div ref={sentinel} aria-hidden="true" />
  </section>;
}
