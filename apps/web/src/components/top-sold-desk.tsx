"use client";

import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { useFeedChainFilter, useFeedRange, useFeedRangeClear, type FeedRange } from "@/components/home-feed-filters";
import type { Sale } from "@aggro/types";
import { assetPath, matchesChain } from "@aggro/types";
import { formatAda, formatAgo } from "@aggro/tx";
import { NftMedia } from "@/components/nft-media";
import { ChainFilter } from "@/components/chain-filter";
import { ListingBadges } from "@/components/venue-badge";
import {
  FilterButton,
  FilterDrawer,
  TimeRangeFilter,
} from "@/components/filter-drawer";

function rangePhrase(days: FeedRange): string {
  if (days === 1) return "the last 24 hours";
  if (days === 7) return "the last 7 days";
  if (days === 30) return "the last 30 days";
  return "the last 90 days";
}

const ROTATE_MS = 5500;

function soldLabel(soldAt: string): string {
  const at = Date.parse(soldAt);
  if (!Number.isFinite(at)) return "recently";
  return formatAgo(at);
}

function SaleTile({ sale, rank, showChain }: { sale: Sale; rank: number; showChain: boolean }) {
  return (
    <Link
      href={assetPath(sale.asset.unit, sale.chain)}
      data-testid="sale-card"
      className="card-hover group glass flex h-full flex-col overflow-hidden rounded-2xl"
    >
      <div className="relative aspect-square">
        <NftMedia seed={sale.asset.unit} name={sale.name} image={sale.image} />
        <span className="absolute left-2 top-2 z-10">
          <span className="chip chip-accent tabular">#{rank}</span>
        </span>
        <span className="absolute right-2 top-2 z-10 max-w-[70%]">
          <ListingBadges venue={sale.venue} chain={sale.chain} stacked showChain={showChain} />
        </span>
      </div>
      <div className="flex items-baseline justify-between gap-2 px-3 py-2.5">
        <span className="truncate text-sm font-semibold tracking-tight">{sale.name}</span>
        <span className="shrink-0 tabular text-sm">{formatAda(sale.priceLovelace, sale.chain)}</span>
      </div>
      <p
        data-testid="sale-sold-at"
        className="px-3 pb-3 text-[11px] uppercase tracking-[0.12em] text-muted"
        suppressHydrationWarning
      >
        Sold {soldLabel(sale.soldAt)}
      </p>
    </Link>
  );
}

export function TopSoldDesk({ windows }: { windows: Record<FeedRange, Sale[]> }) {
  const [range, setRange] = useFeedRange();
  const [chain, setChain] = useFeedChainFilter();
  const clearShared = useFeedRangeClear();
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [paused, setPaused] = useState(false);
  const scroller = useRef<HTMLDivElement>(null);
  const sales = (windows[range] ?? []).filter((sale) => matchesChain(sale.chain, chain));
  const activeFilters = [chain !== undefined, range !== 1].filter(Boolean).length;

  useEffect(() => {
    const el = scroller.current;
    if (el && typeof el.scrollTo === "function") el.scrollTo({ left: 0 });
  }, [range]);

  useEffect(() => {
    if (sales.length < 3 || paused) return;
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
  }, [sales.length, paused, range]);

  const step = (dir: -1 | 1) => {
    const el = scroller.current;
    if (!el || typeof el.scrollBy !== "function") return;
    el.scrollBy({ left: dir * el.clientWidth * 0.85, behavior: "smooth" });
  };

  return (
    <section data-testid="top-sold" className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h2 className="text-xl font-semibold tracking-tight">Top sold</h2>
          <p className="mt-1 max-w-lg text-sm text-muted">
            Top 10 unique sales by price in {rangePhrase(range)}.
          </p>
        </div>
        <FilterButton
          onClick={() => setFiltersOpen(true)}
          activeCount={activeFilters}
          testId="top-sold-filters-open"
        />
      </div>

      <FilterDrawer
        open={filtersOpen}
        onClose={() => setFiltersOpen(false)}
        testId="top-sold-filters-drawer"
        clearDisabled={activeFilters === 0}
        onClear={clearShared}
      >
        <ChainFilter value={chain} onChange={setChain} stacked />
        <TimeRangeFilter value={range} onChange={setRange} />
      </FilterDrawer>

      {sales.length === 0 ? (
        <p className="text-sm text-muted">No sales in this range.</p>
      ) : (
        <div onMouseEnter={() => setPaused(true)} onMouseLeave={() => setPaused(false)}>
          <div ref={scroller} data-testid="top-sold-carousel" className="sale-carousel">
            {sales.map((sale, index) => (
              <div key={sale.id} className="sale-carousel-item">
                <SaleTile sale={sale} rank={index + 1} showChain={!chain} />
              </div>
            ))}
          </div>
          {sales.length > 3 ? (
            <div className="mt-3 flex justify-end gap-2">
              <button
                type="button"
                className="btn-ghost h-9 w-9 rounded-full p-0 text-lg"
                aria-label="Previous sales"
                onClick={() => step(-1)}
              >
                ‹
              </button>
              <button
                type="button"
                className="btn-ghost h-9 w-9 rounded-full p-0 text-lg"
                aria-label="Next sales"
                onClick={() => step(1)}
              >
                ›
              </button>
            </div>
          ) : null}
        </div>
      )}
    </section>
  );
}
