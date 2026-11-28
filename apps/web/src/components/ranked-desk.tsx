"use client";

import { useEffect, useRef, useState, type ReactNode } from "react";
import type { ChainId } from "@aggro/types";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { IconButton } from "@/components/ui/button";
import {
  useFeedChainFilter,
  useFeedRange,
  HomeRankingFilters,
  type FeedRange,
  type FeedWindows,
} from "@/components/home-feed-filters";
import { ChainFilter, ChainFilterScope } from "@/components/chain-filter";
import {
  FilterButton,
  FilterDrawer,
  TimeRangeFilter,
} from "@/components/filter-drawer";

export type RankedViewMode = "carousel" | "list";

const ROTATE_MS = 5500;

/** The all-time window names what it covers: the recorded sales, up to the latest one we hold. */
export function allTimePhrase(through?: string): string {
  return `All recorded sales${through ? ` (through ${through})` : ""}`;
}

export function rangePhrase(days: FeedRange): string {
  if (days === 0) return "all recorded sales";
  if (days === 1) return "the last 24 hours";
  if (days === 7) return "the last 7 days";
  if (days === 30) return "the last 30 days";
  return "the last 90 days";
}

export function rankClass(): string {
  return "text-muted";
}

export function ViewModeToggle({
  value,
  onChange,
  testId = "ranked-view",
}: {
  value: RankedViewMode;
  onChange: (mode: RankedViewMode) => void;
  testId?: string;
}) {
  return (
    <div className="seg shrink-0" role="radiogroup" aria-label="View" data-testid={testId}>
      <button
        type="button"
        role="radio"
        aria-checked={value === "carousel"}
        data-active={value === "carousel"}
        onClick={() => onChange("carousel")}
      >
        Carousel
      </button>
      <button
        type="button"
        role="radio"
        aria-checked={value === "list"}
        data-active={value === "list"}
        onClick={() => onChange("list")}
      >
        List
      </button>
    </div>
  );
}

export function RankedDesk<T>({
  testId,
  title,
  describeRange,
  dataThrough,
  windows,
  defaultView,
  filterItem,
  getKey,
  renderCarousel,
  renderListRow,
  emptyMessage,
  filterTestIdPrefix,
  headerExtra,
  listTestId,
  carouselTestId,
  viewTestId,
  carouselStepLabels,
  presentation,
  homepage = false,
}: {
  testId: string;
  title: string;
  describeRange: (range: FeedRange, through?: string) => string;
  /** The date the latest recorded sale is from, for the all-time label. */
  dataThrough?: string;
  windows: FeedWindows<T>;
  defaultView: RankedViewMode;
  filterItem: (item: T, chain?: ChainId) => boolean;
  getKey: (item: T) => string;
  renderListRow: (item: T, index: number, ctx: { showChain: boolean; firstItem: T }) => ReactNode;
  emptyMessage: string;
  filterTestIdPrefix: string;
  headerExtra?: ReactNode;
  listTestId?: string;
  carouselTestId?: string;
  viewTestId?: string;
  carouselStepLabels?: { prev: string; next: string };
  homepage?: boolean;
} & (
  | { presentation: "collections"; renderCarousel?: never }
  | { presentation?: "sales"; renderCarousel: (item: T, index: number, ctx: { showChain: boolean }) => ReactNode }
)) {
  const [pickedView, setView] = useState<RankedViewMode>(defaultView);
  const view = presentation ? (presentation === "sales" ? "carousel" : "list") : pickedView;
  const [range, setRange] = useFeedRange();
  const [chain, setChain] = useFeedChainFilter();
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [paused, setPaused] = useState(false);
  const scroller = useRef<HTMLDivElement>(null);
  const filteredItems = (windows[range] ?? []).filter((item) => filterItem(item, chain));
  const items = presentation ? filteredItems.slice(0, 10) : filteredItems;
  const [position, setPosition] = useState({ atStart: true, atEnd: false });
  const activeFilters = [chain !== undefined, range !== 1].filter(Boolean).length;
  const showChain = !chain;
  const resolvedCarouselTestId = carouselTestId ?? `${testId}-carousel`;
  const resolvedListTestId = listTestId ?? `${testId}-list`;
  const stepLabels = carouselStepLabels ?? { prev: "Previous", next: "Next" };

  useEffect(() => {
    if (view !== "carousel") return;
    const el = scroller.current;
    if (el && typeof el.scrollTo === "function") el.scrollTo({ left: 0 });
  }, [chain, range, view]);

  useEffect(() => {
    if (presentation !== "sales" || view !== "carousel") return;
    const el = scroller.current;
    if (!el) return;
    const update = () => {
      const next = {
        atStart: el.scrollLeft <= 8,
        atEnd: el.scrollLeft + el.clientWidth >= el.scrollWidth - 8,
      };
      setPosition((current) => current.atStart === next.atStart && current.atEnd === next.atEnd ? current : next);
    };
    const frame = window.requestAnimationFrame(update);
    el.addEventListener("scroll", update, { passive: true });
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(update);
    observer?.observe(el);
    window.addEventListener("resize", update);
    return () => {
      window.cancelAnimationFrame(frame);
      el.removeEventListener("scroll", update);
      observer?.disconnect();
      window.removeEventListener("resize", update);
    };
  }, [chain, presentation, items.length, range, view]);

  useEffect(() => {
    if (view !== "carousel" || items.length < 3 || paused) return;
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const timer = window.setInterval(() => {
      const el = scroller.current;
      if (!el) return;
      if (typeof el.scrollTo !== "function") return;
      const atEnd = el.scrollLeft + el.clientWidth >= el.scrollWidth - 8;
      el.scrollTo({
        left: atEnd ? 0 : el.scrollLeft + el.clientWidth * 0.85,
        behavior: "smooth",
      });
    }, ROTATE_MS);
    return () => window.clearInterval(timer);
  }, [items.length, paused, range, view]);

  const step = (dir: -1 | 1) => {
    const el = scroller.current;
    if (!el || typeof el.scrollBy !== "function") return;
    el.scrollBy({ left: dir * el.clientWidth * 0.85, behavior: window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" });
  };

  // Auto-rotation stops while a pointer or keyboard focus is on the cards or their arrows.
  const pauseHandlers = {
    onMouseEnter: () => setPaused(true),
    onMouseLeave: () => setPaused(false),
    onFocus: () => setPaused(true),
    onBlur: () => setPaused(false),
  };

  return (
    <ChainFilterScope chain={chain} setChain={setChain}>
      <section data-testid={testId} className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h2 className="text-xl font-semibold tracking-tight">{title}</h2>
          <p className="mt-1 max-w-lg text-sm text-muted">{describeRange(range, dataThrough)}</p>
        </div>
        <div className="flex min-w-0 flex-wrap items-center gap-2 sm:justify-end">
          {headerExtra}
          {homepage && presentation === "sales" ? <HomeRankingFilters /> : null}
          {!presentation ? <ViewModeToggle
            value={view}
            onChange={setView}
            testId={viewTestId ?? `${filterTestIdPrefix}-view`}
          /> : null}
          {presentation === "sales" && items.length > 0 ? (
            <div className="flex items-center gap-1" data-testid="top-sold-steps" {...pauseHandlers}>
              <IconButton type="button" label={stepLabels.prev} disabled={position.atStart} onClick={() => step(-1)}>
                <ChevronLeft className="size-[18px]" aria-hidden="true" />
              </IconButton>
              <IconButton type="button" label={stepLabels.next} disabled={position.atEnd || items.length < 2} onClick={() => step(1)}>
                <ChevronRight className="size-[18px]" aria-hidden="true" />
              </IconButton>
            </div>
          ) : null}
          {!homepage ? <FilterButton
            onClick={() => setFiltersOpen(true)}
            activeCount={activeFilters}
            testId={`${filterTestIdPrefix}-filters-open`}
          /> : null}
        </div>
      </div>

      {!homepage ? <FilterDrawer
        open={filtersOpen}
        onClose={() => setFiltersOpen(false)}
        testId={`${filterTestIdPrefix}-filters-drawer`}
        clearDisabled={activeFilters === 0}
        onClear={() => {
          setChain(undefined);
          setRange(1);
          setView(defaultView);
        }}
      >
        <ChainFilter value={chain} onChange={setChain} stacked />
        <TimeRangeFilter value={range} onChange={setRange} />
      </FilterDrawer> : null}

      {items.length === 0 ? (
        <p className="text-sm text-muted">{emptyMessage}</p>
      ) : view === "carousel" ? (
        <div {...pauseHandlers}>
          <div ref={scroller} data-testid={resolvedCarouselTestId} className="sale-carousel" role={presentation ? "region" : undefined} aria-label={presentation ? "Top sold assets carousel" : undefined} aria-roledescription={presentation ? "carousel" : undefined} tabIndex={presentation ? 0 : undefined} onKeyDown={presentation ? (event) => {
            if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
              event.preventDefault();
              step(event.key === "ArrowLeft" ? -1 : 1);
            }
          } : undefined}>
            {items.map((item, index) => (
              <div key={getKey(item)} className="sale-carousel-item">
                {renderCarousel?.(item, index, { showChain })}
              </div>
            ))}
          </div>
          {!presentation && items.length > 3 ? (
            <div className="mt-3 flex items-center justify-end gap-2">
              <button
                type="button"
                className="btn-ghost h-9 w-9 rounded-full p-0 text-lg"
                aria-label={stepLabels.prev}
                onClick={() => step(-1)}
              >
                ‹
              </button>
              <button
                type="button"
                className="btn-ghost h-9 w-9 rounded-full p-0 text-lg"
                aria-label={stepLabels.next}
                onClick={() => step(1)}
              >
                ›
              </button>
            </div>
          ) : null}
        </div>
      ) : (
        <ol
          data-testid={resolvedListTestId}
          className={presentation === "collections" ? "collection-leaderboard" : "market-list divide-y divide-border"}
        >
          {items.map((item, index) => (
            <li key={getKey(item)}>{renderListRow(item, index, { showChain, firstItem: items[0] })}</li>
          ))}
        </ol>
      )}
      </section>
    </ChainFilterScope>
  );
}
