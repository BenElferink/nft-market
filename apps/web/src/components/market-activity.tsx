"use client";

import { ActivityFeed } from "@/components/activity-feed";
import type { ActivityEvent } from "@/lib/catalog-types";

export function MarketActivity({
  events,
  headline,
  heightPx = 360,
}: {
  events: ActivityEvent[];
  headline?: string;
  heightPx?: number;
}) {
  return (
    <section className="space-y-3" data-testid="market-activity">
      <div>
        <h2 className="text-sm font-semibold tracking-tight">Market activity</h2>
        {headline ? <p className="mt-1 text-xs text-muted">{headline}</p> : null}
      </div>
      <ActivityFeed events={events} heightPx={heightPx} showMedia={false} showChain={false} showVenue={false} />
    </section>
  );
}
