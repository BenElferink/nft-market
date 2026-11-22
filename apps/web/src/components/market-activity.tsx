"use client";

import { ActivityFeed } from "@/components/activity-feed";
import { EventAgo } from "@/components/time-ago";
import type { ActivityEvent } from "@/lib/catalog-types";

/**
 * The API writes the last sale's age into its sentence (`AssetStory`), using that
 * event's `ago`. Swap exactly that fragment for a live one; show any other wording as sent.
 */
function Headline({ events, text }: { events: ActivityEvent[]; text: string }) {
  const sale = events.find(event => event.kind === "sale" && event.priceScope !== "order");
  const frozen = sale ? `Last sold ${sale.ago} for ` : null;
  if (!sale || !frozen || !text.startsWith(frozen)) return text;
  return <>Last sold <EventAgo event={sale} /> for {text.slice(frozen.length)}</>;
}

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
        {headline ? <p className="mt-1 text-xs text-muted"><Headline events={events} text={headline} /></p> : null}
      </div>
      <ActivityFeed events={events} heightPx={heightPx} showMedia={false} showChain={false} showVenue={false} />
    </section>
  );
}
