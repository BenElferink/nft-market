"use client";

import Link from "next/link";
import type { Sale } from "@aggro/types";
import { VENUE_LABEL, assetPath, matchesChain } from "@aggro/types";
import { formatAda, formatAgo } from "@aggro/tx";
import { NftMedia } from "@/components/nft-media";
import { ChainBadge, ListingBadges } from "@/components/venue-badge";
import { RankedDesk, rankClass, rangePhrase, type RankedViewMode } from "@/components/ranked-desk";
import type { FeedRange } from "@/components/home-feed-filters";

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

function SaleListRow({ sale, rank, showChain }: { sale: Sale; rank: number; showChain: boolean }) {
  return (
    <Link
      href={assetPath(sale.asset.unit, sale.chain)}
      data-testid="sale-row"
      className="flex items-center gap-3 px-4 py-3 transition-colors hover:bg-background/40"
    >
      <span className={`w-6 shrink-0 text-xs tabular ${rankClass(rank - 1)}`}>{rank}</span>
      <span className="relative h-10 w-10 shrink-0 overflow-hidden rounded-lg">
        <NftMedia seed={sale.asset.unit} name={sale.name} image={sale.image} />
      </span>
      <span className="min-w-0 flex-1">
        <span className="block min-w-0 truncate text-sm font-medium">{sale.name}</span>
        <span className="text-[11px] text-muted">
          {formatAda(sale.priceLovelace, sale.chain)} • {VENUE_LABEL[sale.venue]}
        </span>
      </span>
      <span className="flex shrink-0 flex-wrap items-center justify-end gap-1.5">
        {showChain ? <ChainBadge chain={sale.chain} /> : null}
        <span className="chip tabular" data-testid="sale-sold-at" suppressHydrationWarning>
          {soldLabel(sale.soldAt)}
        </span>
      </span>
    </Link>
  );
}

export function TopSoldDesk({
  windows,
  defaultView = "carousel",
}: {
  windows: Record<FeedRange, Sale[]>;
  defaultView?: RankedViewMode;
}) {
  return (
    <RankedDesk
      testId="top-sold"
      title="Top sold"
      describeRange={(range) => `Top 10 unique sales by price in ${rangePhrase(range)}.`}
      windows={windows}
      defaultView={defaultView}
      filterItem={(sale, chain) => matchesChain(sale.chain, chain)}
      getKey={(sale) => sale.id}
      emptyMessage="No sales in this range."
      filterTestIdPrefix="top-sold"
      carouselStepLabels={{ prev: "Previous sales", next: "Next sales" }}
      renderCarousel={(sale, index, { showChain }) => (
        <SaleTile sale={sale} rank={index + 1} showChain={showChain} />
      )}
      renderListRow={(sale, index, { showChain }) => (
        <SaleListRow sale={sale} rank={index + 1} showChain={showChain} />
      )}
    />
  );
}
