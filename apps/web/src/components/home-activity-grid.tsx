"use client";

import { useCallback, useEffect, useRef } from "react";
import type { Venue } from "@aggro/types";
import { VENUE_FILTER_ORDER } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";
import { publicAPI } from "@/lib/public-api";
import { ACTIVITY_PAGE_SIZE, activityQueryKey } from "@/lib/home-activity";
import type { CursorPage } from "@/lib/feed-page";
import { useFeedPages } from "@/lib/use-feed-pages";
import { replaceURLParam, useURLSearch } from "@/lib/feed-url-filters";
import { feedRestoreKey } from "@/lib/scroll-restore";
import { useFeedChainFilter } from "@/components/home-feed-filters";
import { ActivityCard } from "@/components/activity-card";
import { VenueFilter } from "@/components/venue-filter";
import { WindowFeed } from "@/components/window-feed";

const getKey = (event: ActivityEvent) => `${event.chain || "cardano"}:${event.id}`;

export function HomeActivityGrid({ initial }: {
  /** The server's first page for the address's filters; used while the feed is still on that key. */
  initial?: { queryKey: string; page: CursorPage<ActivityEvent> };
}) {
  const [chain] = useFeedChainFilter();
  const requested = useURLSearch().get("venue");
  const venue = VENUE_FILTER_ORDER.find(known => known === requested) as Venue | undefined;
  const section = useRef<HTMLElement>(null);
  const loadPage = useCallback((cursor: string | undefined, signal: AbortSignal) => publicAPI.activityPage({ query: { chain, venue, cursor, limit: ACTIVITY_PAGE_SIZE }, signal }), [chain, venue]);
  const queryKey = activityQueryKey(chain, venue);
  const feed = useFeedPages({ queryKey, loadPage, getKey, label: "Activity", estimatedItemHeight: 107, initialPage: initial?.queryKey === queryKey ? initial.page : null });

  // A changed filter starts a new list: bring its top back into view rather than leave the page mid-list.
  const first = useRef(queryKey);
  useEffect(() => {
    if (first.current === queryKey) return;
    first.current = queryKey;
    const node = section.current;
    if (node && node.getBoundingClientRect().top < 0) node.scrollIntoView({ block: "start" });
  }, [queryKey]);

  return <section ref={section} className="space-y-4" data-testid="home-activity-grid" aria-labelledby="home-activity-heading">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div><h2 id="home-activity-heading" className="text-xl font-semibold tracking-tight">Market activity</h2><p className="mt-1 text-sm text-muted">Every event, newest first · All time</p></div>
      <VenueFilter value={venue} onChange={next => replaceURLParam("venue", next)} testId="activity-venue" />
    </div>
    <WindowFeed
      feed={feed}
      label="Market activity"
      noun="activity"
      restoreKey={feedRestoreKey("/", { chain: chain || "all", venue })}
      testId="activity-feed"
      loadMoreTestId="activity-load-more"
      renderItem={event => <ActivityCard event={event} />}
      empty={<p className="text-sm text-muted">No activity matches these filters.</p>}
    />
  </section>;
}
