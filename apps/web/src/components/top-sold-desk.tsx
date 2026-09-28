"use client";

import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import type { Sale } from "@aggro/types";
import { assetPath, matchesChain } from "@aggro/types";
import { formatAda } from "@aggro/tx";
import { NftMedia } from "@/components/nft-media";
import { ChainFilter, useChainFilter } from "@/components/chain-filter";
import { VenueFilter } from "@/components/venue-filter";
import type { Venue } from "@aggro/types";
import { matchesVenue } from "@aggro/types";
import { ListingBadges } from "@/components/venue-badge";

const RANGES = [
  { days: 1, label: "24h" },
  { days: 7, label: "7d" },
  { days: 30, label: "30d" },
] as const;

type SaleRange = (typeof RANGES)[number]["days"];

function rangePhrase(days: SaleRange): string {
  if (days === 1) return "the last 24 hours";
  if (days === 7) return "the last 7 days";
  return "the last 30 days";
}

const ROTATE_MS = 5500;

function soldLabel(soldAt: string): string {
  const at = Date.parse(soldAt);
  if (!Number.isFinite(at)) return "Sold";
  return new Date(at).toISOString().slice(0, 10);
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

export function TopSoldDesk({ windows }: { windows: Record<SaleRange, Sale[]> }) {
  const [range, setRange] = useState<SaleRange>(1);
  const [chain, setChain] = useChainFilter();
  const [venue, setVenue] = useState<Venue | undefined>();
  const [paused, setPaused] = useState(false);
  const scroller = useRef<HTMLDivElement>(null);
  const sales = windows[range].filter(
    (sale) => matchesChain(sale.chain, chain) && matchesVenue(sale.venue, venue),
  );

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
        <div className="flex flex-wrap items-center gap-2">
          <ChainFilter value={chain} onChange={setChain} />
          <VenueFilter value={venue} onChange={setVenue} />
          <div className="seg" role="radiogroup" aria-label="Sale range">
            {RANGES.map((item) => (
              <button
                key={item.days}
                type="button"
                role="radio"
                aria-checked={range === item.days}
                data-active={range === item.days}
                onClick={() => setRange(item.days)}
              >
                {item.label}
              </button>
            ))}
          </div>
        </div>
      </div>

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
