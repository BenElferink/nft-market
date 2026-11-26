"use client";

import Link from "next/link";
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import type { Venue } from "@aggro/types";
import { matchesChain, matchesVenue } from "@aggro/types";
import { MediaImage } from "@/components/media-image";
import { apiMediaUrl, isAssetUnit } from "@/lib/api-media";
import { artPath } from "@/lib/art";
import { classifyMedia } from "@/lib/media-kind";
import { ChainFilter, ChainFilterScope } from "@/components/chain-filter";
import { useFeedChainFilter } from "@/components/home-feed-filters";
import { VenueFilter } from "@/components/venue-filter";
import { ActivityKindBadge } from "@/components/activity-kind-badge";
import { EventAgo } from "@/components/time-ago";
import { VenueBadge } from "@/components/venue-badge";
import type { ActivityEvent } from "@/lib/catalog-types";

const PAGE = 36;
const ROW = 76;

function ActivityThumb({ image, unit, logoUnit }: { image?: string; unit?: string; logoUnit?: string }) {
  // A collection offer loads its logo by unit. Otherwise an image kind loads by
  // asset unit, and a non-image kind without one shows stock art.
  const asset = logoUnit && isAssetUnit(logoUnit) ? apiMediaUrl(logoUnit, "thumb256")
    : image && isAssetUnit(unit) && classifyMedia(image) === "image" && !/^data:/i.test(image) && !image.startsWith("/") ? apiMediaUrl(unit, "thumb256") : undefined;
  const thumbSrc = asset ?? (image && classifyMedia(image) === "image" ? image : artPath("", "token"));
  return (
    <div
      data-testid="activity-thumb"
      aria-hidden="true"
      className="relative h-10 w-10 shrink-0 overflow-hidden rounded-xl bg-[color-mix(in_srgb,var(--foreground)_7%,var(--card))] ring-1 ring-inset ring-border"
    >
      {image || asset ? (
        <MediaImage
          src={thumbSrc}
          sizes="40px"
          compact
          alt=""
          className="h-full w-full object-cover"
        />
      ) : null}
    </div>
  );
}

export function ActivityRow({
  event,
  showMedia = true,
}: {
  event: ActivityEvent;
  showMedia?: boolean;
}) {
  const body = (
    <>
      {showMedia ? <ActivityThumb image={event.image} unit={event.offerKind === "collection" ? undefined : event.unit} logoUnit={event.offerKind === "collection" ? event.collectionLogoUnit : undefined} /> : null}
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm">
          <span className={`kind-dot kind-${event.kind}`} />
          {event.label}
        </p>
        <p className="tabular mt-0.5 text-[11px] text-muted" data-testid="event-ago">
          <EventAgo event={event} />
        </p>
      </div>
      <div className="activity-chips badge-row shrink-0 gap-1.5">
        <ActivityKindBadge data-testid="activity-kind" size="m" kind={event.kind} />
        <VenueBadge venue={event.venue} chain={event.chain} size="m" />
      </div>
    </>
  );
  const className =
    `activity-row ${showMedia ? "activity-row-with-media" : ""} flex items-center justify-between gap-3 px-4 py-3 transition-colors hover:bg-background/40`;
  if (!event.href) {
    return (
      <div data-testid="activity-row" className={className}>
        {body}
      </div>
    );
  }
  return (
    <Link href={event.href} data-testid="activity-row" className={className}>
      {body}
    </Link>
  );
}

/**
 * Activity as a list. In page content it flows with the page and grows by a page at a time; inside a drawer
 * (`fillParent`), the one place an inner scroller is allowed, it fills the drawer and virtualizes its rows.
 */
export function ActivityFeed({
  events,
  toolbar,
  fillParent = false,
  showMedia = true,
  showChain = true,
  showVenue = true,
}: {
  events: ActivityEvent[];
  toolbar?: ReactNode;
  /** Fill a drawer's body and scroll inside it. */
  fillParent?: boolean;
  showMedia?: boolean;
  showChain?: boolean;
  showVenue?: boolean;
}) {
  const [chain, setChain] = useFeedChainFilter();
  const [venue, setVenue] = useState<Venue | undefined>();
  const visible = useMemo(
    () =>
      events.filter((event) => {
        if (showChain && !matchesChain(event.chain, chain)) return false;
        if (showVenue && !matchesVenue(event.venue, venue)) return false;
        return true;
      }),
    [events, chain, venue, showChain, showVenue],
  );
  const [shown, setShown] = useState(() => Math.min(PAGE, events.length));
  const scope = `${String(chain)}:${String(venue)}:${visible.length}`;
  const [seenScope, setSeenScope] = useState(scope);
  if (seenScope !== scope) {
    setSeenScope(scope);
    setShown(Math.min(PAGE, visible.length));
  }
  const slice = visible.slice(0, shown);
  const total = visible.length;
  const more = useCallback(() => setShown((count) => Math.min(total, count + PAGE)), [total]);

  return (
    <ChainFilterScope chain={chain} setChain={setChain}>
      <div
        data-testid="activity-feed"
        className={`flex flex-col overflow-hidden ${fillParent ? "min-h-0 flex-1" : "glass-strong"}`}
      >
        {toolbar || showChain || showVenue ? (
          <div className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2">
            {toolbar}
            {showVenue ? <VenueFilter value={venue} onChange={setVenue} /> : null}
            {showChain ? (
              <div className={toolbar || showVenue ? "ml-auto" : undefined}>
                <ChainFilter value={chain} onChange={setChain} />
              </div>
            ) : null}
          </div>
        ) : null}
        {slice.length === 0 ? (
          <p className="px-4 py-6 text-sm text-muted">No activity match.</p>
        ) : fillParent ? (
          <DrawerRows rows={slice} total={visible.length} showMedia={showMedia} onNearEnd={more} />
        ) : (
          <>
            {slice.map((event) => (
              <div key={event.id} className="border-b border-border">
                <ActivityRow event={event} showMedia={showMedia} />
              </div>
            ))}
            {shown < visible.length ? (
              <button type="button" data-testid="activity-show-more" className="btn-ghost m-3 self-center px-4 py-2" onClick={more}>
                Show more activity
              </button>
            ) : null}
          </>
        )}
      </div>
    </ChainFilterScope>
  );
}

/** A drawer's body: the rows scroll inside the drawer, so only the visible ones are mounted. */
function DrawerRows({ rows, total, showMedia, onNearEnd }: { rows: ActivityEvent[]; total: number; showMedia: boolean; onNearEnd: () => void }) {
  const scrollerRef = useRef<HTMLDivElement>(null);
  // eslint-disable-next-line react-hooks/incompatible-library -- @tanstack/react-virtual
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollerRef.current,
    estimateSize: () => ROW,
    overscan: 10,
  });
  const items = virtualizer.getVirtualItems();
  const lastIndex = items.at(-1)?.index ?? 0;
  useEffect(() => {
    if (lastIndex >= rows.length - 8 && rows.length < total) onNearEnd();
  }, [lastIndex, rows.length, total, onNearEnd]);
  return (
    <div ref={scrollerRef} data-testid="activity-feed-scroller" className="min-h-0 flex-1 overflow-y-auto">
      {items.length === 0 ? (
        rows.slice(0, 16).map((event) => (
          <div key={event.id} className="border-b border-border">
            <ActivityRow event={event} showMedia={showMedia} />
          </div>
        ))
      ) : (
        <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
          {items.map((row) => {
            const event = rows[row.index];
            if (!event) return null;
            return (
              <div
                key={row.key}
                data-index={row.index}
                ref={virtualizer.measureElement}
                className="absolute top-0 left-0 w-full border-b border-border"
                style={{ transform: `translateY(${row.start}px)` }}
              >
                <ActivityRow event={event} showMedia={showMedia} />
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
