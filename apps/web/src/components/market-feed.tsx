"use client";

import { useDeferredValue, useMemo, useState, type ReactNode } from "react";
import type { Venue } from "@aggro/types";
import { RefreshCw } from "lucide-react";
import { ChainFilter } from "@/components/chain-filter";
import { DeskTools } from "@/components/desk-tools";
import {
  FilterButton,
  FilterDrawer,
  TIME_RANGES,
  FilterField,
  stackedSegClass,
} from "@/components/filter-drawer";
import {
  useFeedChainFilter,
  useActivityRange,
  useActivityRangeClear,
} from "@/components/home-feed-filters";
import { VenueFilter } from "@/components/venue-filter";
import { VirtualList } from "@/components/virtual-grid";
import { IconButton } from "@/components/ui/button";
import { choiceKeyboard } from "@/components/ui/choice-keyboard";
import {
  filterMarketFeed,
  marketFeedTime,
  type MarketFeedItem,
} from "@/lib/market-feed";
import styles from "./market-feed.module.css";

export function MarketFeed<T extends MarketFeedItem>({
  title,
  testId,
  items,
  asOf,
  loading = false,
  error = false,
  onRefresh,
  source,
  empty,
  render,
}: {
  title: string;
  testId: string;
  items: T[];
  asOf: number;
  loading?: boolean;
  error?: boolean;
  onRefresh: () => void;
  source: string;
  empty: string;
  render: (item: T) => ReactNode;
}) {
  const [query, setQuery] = useState("");
  const [venue, setVenue] = useState<Venue>();
  const [chain, setChain] = useFeedChainFilter();
  const [range, setRange] = useActivityRange();
  const clearShared = useActivityRangeClear(() => {
    setChain(undefined);
    setRange("all");
  });
  const [open, setOpen] = useState(false);
  const deferred = useDeferredValue(query);
  const visible = useMemo(
    () =>
      filterMarketFeed(items, { query: deferred, venue, chain, range, asOf }),
    [items, deferred, venue, chain, range, asOf],
  );
  const excludedDates =
    range === "all"
      ? 0
      : items.filter((item) => !Number.isFinite(marketFeedTime(item))).length;
  const label =
    range === "all"
      ? "All time"
      : `Last ${TIME_RANGES.find((item) => item.days === range)!.label}`;
  const localFilters = Boolean(query.trim() || venue);
  const activeCount = [
    Boolean(query.trim()),
    venue !== undefined,
    chain !== undefined,
    range !== "all",
  ].filter(Boolean).length;

  return (
    <section
      className={`market-glass ${styles.panel}`}
      data-testid={testId}
      aria-label={title}
      aria-busy={loading}
    >
      <div className="space-y-3 p-3">
        <div className="flex items-center justify-between gap-2">
          <h2 className="min-w-0 text-base font-semibold tracking-tight">
            {title}
          </h2>
          <div className="flex shrink-0 items-center gap-1">
            <IconButton
              label={`Refresh ${title.toLowerCase()}`}
              disabled={loading}
              onClick={onRefresh}
            >
              <RefreshCw className="h-4 w-4" aria-hidden="true" />
            </IconButton>
            <FilterButton
              testId={`${testId}-filters-open`}
              label={`${title} filters`}
              activeCount={activeCount}
              onClick={() => setOpen(true)}
            />
          </div>
        </div>
        <DeskTools
          query={query}
          onQuery={setQuery}
          placeholder={`Search ${title.toLowerCase()}`}
          maxLength={200}
        />
        <div className="flex flex-wrap items-center justify-between gap-1 text-xs text-muted">
          <span aria-live="polite">
            {loading
              ? "Loading…"
              : error
                ? "Update unavailable"
                : `${visible.length} matching · ${items.length} available`}
          </span>
          <span>{label}</span>
        </div>
      </div>
      <FilterDrawer
        open={open}
        onClose={() => setOpen(false)}
        title={`${title} filters`}
        testId={`${testId}-filters-drawer`}
        onClear={() => {
          setQuery("");
          setVenue(undefined);
          clearShared();
        }}
        clearDisabled={activeCount === 0}
      >
        <p className="text-sm text-muted">
          Chain applies to the whole market. Time applies to both activity
          panels. Search and venue apply here. Clear resets these filters, not
          the ranking window.
        </p>
        <ChainFilter value={chain} onChange={setChain} stacked />
        <FilterField label="Activity time range">
          <div
            className={`${stackedSegClass} flex-wrap`}
            role="radiogroup"
            aria-label="Activity time range"
            onKeyDown={choiceKeyboard}
            data-testid={`${testId}-range`}
          >
            {[{ days: "all" as const, label: "All time" }, ...TIME_RANGES].map(
              (item) => (
                <button
                  key={item.days}
                  type="button"
                  role="radio"
                  aria-checked={range === item.days}
                  tabIndex={range === item.days ? 0 : -1}
                  data-active={range === item.days}
                  onClick={() => setRange(item.days)}
                >
                  {item.label}
                </button>
              ),
            )}
          </div>
        </FilterField>
        <VenueFilter
          value={venue}
          onChange={setVenue}
          testId={`${testId}-venue`}
          stacked
        />
      </FilterDrawer>
      <div className={styles.viewport}>
        {error ? (
          <div
            role="alert"
            className={items.length ? "px-3 py-2 text-xs" : styles.state}
          >
            <p>
              {items.length
                ? "Could not refresh. Showing previous results."
                : `${title} are temporarily unavailable.`}
            </p>
            <button
              type="button"
              className="btn-ghost mt-2 px-3 py-2"
              onClick={onRefresh}
            >
              Retry {title.toLowerCase()}
            </button>
          </div>
        ) : null}
        {loading && items.length === 0 ? (
          <div
            role="status"
            aria-label={`Loading ${title.toLowerCase()}`}
            className={styles.state}
          >
            <span className="sr-only">Loading {title.toLowerCase()}</span>
            {Array.from({ length: 4 }, (_, index) => (
              <div
                key={index}
                className="mb-3 flex items-center gap-3"
                aria-hidden="true"
              >
                <div className="skeleton h-10 w-10 rounded-lg" />
                <div className="skeleton h-4 flex-1 rounded" />
              </div>
            ))}
          </div>
        ) : null}
        {items.length > 0 || (!loading && !error) ? (
          <div className={styles.results}>
            <VirtualList
              key={`${deferred}:${venue}:${chain}:${range}`}
              label={`${title} results`}
              items={visible}
              getKey={(item) => item.id}
              estimateRowHeight={108}
              height="100%"
              empty={
                <div className={styles.state}>
                  <p>
                    {items.length ? "No results match these filters." : empty}
                  </p>
                  {localFilters ? (
                    <button
                      type="button"
                      className="btn-ghost mt-3 px-3 py-2"
                      onClick={() => {
                        setQuery("");
                        setVenue(undefined);
                      }}
                    >
                      Clear panel filters
                    </button>
                  ) : null}
                </div>
              }
              render={render}
            />
          </div>
        ) : null}
      </div>
      <footer className="space-y-1 border-t border-border px-3 py-2 text-[11px] text-muted">
        {!loading && !error ? (
          <p data-testid={`${testId}-end`}>
            All available results shown · {visible.length}{" "}
            {visible.length === 1 ? "result" : "results"}.
          </p>
        ) : null}
        <p>{source}</p>
        {excludedDates ? (
          <p>
            {excludedDates} undated {excludedDates === 1 ? "result" : "results"}{" "}
            omitted.
          </p>
        ) : null}
      </footer>
    </section>
  );
}
