"use client";

import { useEffect, useRef, useState, type ReactNode } from "react";
import type { ChainId } from "@aggro/types";
import {
  useFeedChainFilter,
  useFeedRange,
  useFeedRangeClear,
  type FeedRange,
} from "@/components/home-feed-filters";
import { ChainFilter, ChainFilterScope } from "@/components/chain-filter";
import {
  FilterButton,
  FilterDrawer,
  TimeRangeFilter,
} from "@/components/filter-drawer";

export type RankedViewMode = "carousel" | "list";

const ROTATE_MS = 5500;

export function rangePhrase(days: FeedRange): string {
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
}: {
  testId: string;
  title: string;
  describeRange: (range: FeedRange) => string;
  windows: Record<FeedRange, T[]>;
  defaultView: RankedViewMode;
  filterItem: (item: T, chain?: ChainId) => boolean;
  getKey: (item: T) => string;
  renderCarousel: (item: T, index: number, ctx: { showChain: boolean }) => ReactNode;
  renderListRow: (item: T, index: number, ctx: { showChain: boolean }) => ReactNode;
  emptyMessage: string;
  filterTestIdPrefix: string;
  headerExtra?: ReactNode;
  listTestId?: string;
  carouselTestId?: string;
  viewTestId?: string;
  carouselStepLabels?: { prev: string; next: string };
}) {
  const [view, setView] = useState<RankedViewMode>(defaultView);
  const [range, setRange] = useFeedRange();
  const [chain, setChain] = useFeedChainFilter();
  const clearShared = useFeedRangeClear();
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [paused, setPaused] = useState(false);
  const scroller = useRef<HTMLDivElement>(null);
  const items = (windows[range] ?? []).filter((item) => filterItem(item, chain));
  const activeFilters = [chain !== undefined, range !== 1].filter(Boolean).length;
  const showChain = !chain;
  const resolvedCarouselTestId = carouselTestId ?? `${testId}-carousel`;
  const resolvedListTestId = listTestId ?? `${testId}-list`;
  const stepLabels = carouselStepLabels ?? { prev: "Previous", next: "Next" };

  useEffect(() => {
    if (view !== "carousel") return;
    const el = scroller.current;
    if (el && typeof el.scrollTo === "function") el.scrollTo({ left: 0 });
  }, [range, view]);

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
    el.scrollBy({ left: dir * el.clientWidth * 0.85, behavior: "smooth" });
  };

  return (
    <ChainFilterScope chain={chain} setChain={setChain}>
      <section data-testid={testId} className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h2 className="text-xl font-semibold tracking-tight">{title}</h2>
          <p className="mt-1 max-w-lg text-sm text-muted">{describeRange(range)}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {headerExtra}
          <ViewModeToggle
            value={view}
            onChange={setView}
            testId={viewTestId ?? `${filterTestIdPrefix}-view`}
          />
          <FilterButton
            onClick={() => setFiltersOpen(true)}
            activeCount={activeFilters}
            testId={`${filterTestIdPrefix}-filters-open`}
          />
        </div>
      </div>

      <FilterDrawer
        open={filtersOpen}
        onClose={() => setFiltersOpen(false)}
        testId={`${filterTestIdPrefix}-filters-drawer`}
        clearDisabled={activeFilters === 0}
        onClear={() => {
          clearShared();
          setView(defaultView);
        }}
      >
        <ChainFilter value={chain} onChange={setChain} stacked />
        <TimeRangeFilter value={range} onChange={setRange} />
      </FilterDrawer>

      {items.length === 0 ? (
        <p className="text-sm text-muted">{emptyMessage}</p>
      ) : view === "carousel" ? (
        <div onMouseEnter={() => setPaused(true)} onMouseLeave={() => setPaused(false)}>
          <div ref={scroller} data-testid={resolvedCarouselTestId} className="sale-carousel">
            {items.map((item, index) => (
              <div key={getKey(item)} className="sale-carousel-item">
                {renderCarousel(item, index, { showChain })}
              </div>
            ))}
          </div>
          {items.length > 3 ? (
            <div className="mt-3 flex justify-end gap-2">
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
          className="glass market-list divide-y divide-border overflow-hidden rounded-2xl"
        >
          {items.map((item, index) => (
            <li key={getKey(item)}>{renderListRow(item, index, { showChain })}</li>
          ))}
        </ol>
      )}
      </section>
    </ChainFilterScope>
  );
}
