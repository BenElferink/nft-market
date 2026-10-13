"use client";

import Link from "next/link";
import {
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import type { Venue } from "@aggro/types";
import { matchesChain, matchesVenue } from "@aggro/types";
import { MediaImage } from "@/components/media-image";
import { ChainFilter, ChainFilterScope } from "@/components/chain-filter";
import { useFeedChainFilter } from "@/components/home-feed-filters";
import { VenueFilter } from "@/components/venue-filter";
import { Badge, type BadgeVariant } from "@/components/badge";
import { VenueBadge } from "@/components/venue-badge";
import type { ActivityEvent } from "@/lib/catalog-types";

const KIND_LABEL: Record<ActivityEvent["kind"], string> = {
  list: "Listed",
  unlist: "Unlisted",
  "update-price": "Updated",
  sale: "Sold",
  bid: "Bid",
  accept: "Accepted",
  reject: "Rejected",
  cancel: "Undone",
};

const KIND_VARIANT: Record<ActivityEvent["kind"], BadgeVariant> = {
  list: "down",
  unlist: "default",
  "update-price": "accent",
  sale: "up",
  bid: "accent",
  accept: "up",
  reject: "down",
  cancel: "default",
};

const PAGE = 36;
const ROW = 76;
const MIN_HEIGHT = 240;

function ActivityThumb({ image }: { image?: string }) {
  const [failed, setFailed] = useState(false);
  return (
    <div
      data-testid="activity-thumb"
      aria-hidden="true"
      className="relative h-10 w-10 shrink-0 overflow-hidden rounded-xl bg-[color-mix(in_srgb,var(--foreground)_7%,var(--card))] ring-1 ring-inset ring-border"
    >
      {image && !failed ? (
        <MediaImage
          thumbnail
          src={image}
          alt=""
          className="h-full w-full object-cover"
          onError={() => setFailed(true)}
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
      {showMedia ? <ActivityThumb image={event.image} /> : null}
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm">
          <span className={`kind-dot kind-${event.kind}`} />
          {event.label}
        </p>
        <p className="mt-0.5 text-[11px] text-muted" data-testid="event-ago">
          {event.ago}
        </p>
      </div>
      <div className="activity-chips flex shrink-0 items-center gap-1.5">
        <Badge data-testid="activity-kind" size="m" variant={KIND_VARIANT[event.kind]}>
          {KIND_LABEL[event.kind]}
        </Badge>
        <VenueBadge venue={event.venue} chain={event.chain} size="m" />
      </div>
    </>
  );
  const className =
    "flex items-center justify-between gap-3 px-4 py-3 transition-colors hover:bg-background/40";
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

function documentTop(el: Element): number {
  return el.getBoundingClientRect().top + window.scrollY;
}

function remainingViewportHeight(el: HTMLElement): number {
  const footer = document.querySelector("footer");
  const main = el.closest("main");
  const pad = main
    ? Number.parseFloat(getComputedStyle(main).paddingBottom) || 0
    : 24;
  const top = documentTop(el);
  const bottom = footer
    ? documentTop(footer)
    : window.innerHeight + window.scrollY;
  return Math.max(MIN_HEIGHT, Math.floor(bottom - top - pad));
}

function useFeedHeight(
  frameRef: RefObject<HTMLElement | null>,
  opts: {
    fill?: boolean;
    matchRef?: RefObject<HTMLElement | null>;
    inset: number;
  },
): number {
  const [height, setHeight] = useState(MIN_HEIGHT);

  useLayoutEffect(() => {
    const update = () => {
      const match = opts.matchRef?.current;
      if (match) {
        setHeight(
          Math.max(MIN_HEIGHT, Math.round(match.offsetHeight) + opts.inset * 2),
        );
        return;
      }
      if (opts.fill && frameRef.current) {
        setHeight(remainingViewportHeight(frameRef.current));
      }
    };
    update();
    const ro = new ResizeObserver(update);
    if (opts.matchRef?.current) ro.observe(opts.matchRef.current);
    if (frameRef.current) ro.observe(frameRef.current);
    const footer = document.querySelector("footer");
    if (footer) ro.observe(footer);
    if (opts.fill) ro.observe(document.body);
    window.addEventListener("resize", update);
    return () => {
      ro.disconnect();
      window.removeEventListener("resize", update);
    };
  }, [frameRef, opts.fill, opts.matchRef, opts.inset]);

  return height;
}

export function ActivityFeed({
  events,
  fill = false,
  matchRef,
  inset = 24,
  toolbar,
  heightPx,
  fillParent = false,
  showMedia = true,
  showChain = true,
  showVenue = true,
}: {
  events: ActivityEvent[];
  fill?: boolean;
  matchRef?: RefObject<HTMLElement | null>;
  inset?: number;
  toolbar?: ReactNode;
  heightPx?: number;
  fillParent?: boolean;
  showMedia?: boolean;
  showChain?: boolean;
  showVenue?: boolean;
}) {
  const frameRef = useRef<HTMLDivElement>(null);
  const scrollerRef = useRef<HTMLDivElement>(null);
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
  const measured = useFeedHeight(frameRef, {
    fill: fill && !fillParent,
    matchRef: fillParent ? undefined : matchRef,
    inset,
  });
  const height = fillParent ? undefined : (heightPx ?? measured);
  const [shown, setShown] = useState(() => Math.min(PAGE, events.length));
  const scope = `${String(chain)}:${String(venue)}:${visible.length}`;
  const [seenScope, setSeenScope] = useState(scope);
  if (seenScope !== scope) {
    setSeenScope(scope);
    setShown(Math.min(PAGE, visible.length));
  }

  const slice = visible.slice(0, shown);
  // Activity rows are a long live list; TanStack Virtual is the scroller we chose.
  // eslint-disable-next-line react-hooks/incompatible-library -- @tanstack/react-virtual
  const virtualizer = useVirtualizer({
    count: slice.length,
    getScrollElement: () => scrollerRef.current,
    estimateSize: () => ROW,
    overscan: 10,
  });
  const lastIndex = virtualizer.getVirtualItems().at(-1)?.index ?? 0;
  const nextShown =
    lastIndex >= shown - 8 && shown < visible.length
      ? Math.min(visible.length, shown + PAGE)
      : shown;
  if (nextShown !== shown) setShown(nextShown);

  return (
    <ChainFilterScope chain={chain} setChain={setChain}>
      <div
        ref={frameRef}
        data-testid="activity-feed"
        className={`glass-strong flex flex-col overflow-hidden rounded-2xl${fillParent ? " min-h-0 flex-1" : ""}`}
        style={height == null ? undefined : { height }}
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
        <div
          ref={scrollerRef}
          data-testid="activity-feed-scroller"
          className="min-h-0 flex-1 overflow-y-auto"
        >
          {slice.length === 0 ? (
            <p className="px-4 py-6 text-sm text-muted">No activity match.</p>
          ) : virtualizer.getVirtualItems().length === 0 ? (
            slice.slice(0, 16).map((event) => (
              <div key={event.id} className="border-b border-border">
                <ActivityRow event={event} showMedia={showMedia} />
              </div>
            ))
          ) : (
            <div
              className="relative w-full"
              style={{ height: virtualizer.getTotalSize() }}
            >
              {virtualizer.getVirtualItems().map((row) => {
                const event = slice[row.index];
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
      </div>
    </ChainFilterScope>
  );
}
