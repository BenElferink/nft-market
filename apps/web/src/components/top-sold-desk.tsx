"use client";

import Link from "next/link";
import type { Sale } from "@aggro/types";
import { VENUE_LABEL, assetPath, matchesChain } from "@aggro/types";
import { NftMedia } from "@/components/nft-media";
import { Badge } from "@/components/badge";
import {
  ChainListQuote,
  SalePriceQuote,
  SoldAgoQuote,
} from "@/components/ranked-list-quote";
import { ListingBadges } from "@/components/venue-badge";
import {
  RankedDesk,
  rankClass,
  rangePhrase,
  type RankedViewMode,
} from "@/components/ranked-desk";
import type { FeedRange } from "@/components/home-feed-filters";

export function SaleTile({ sale, rank }: { sale: Sale; rank?: number }) {
  return (
    <Link
      href={assetPath(sale.asset.unit, sale.chain)}
      data-testid="sale-card"
      className="card-hover group glass market-card flex h-full flex-col overflow-hidden rounded-2xl"
    >
      <div className="relative aspect-square">
        <NftMedia seed={sale.asset.unit} name={sale.name} image={sale.image} sizes="(max-width: 639px) 50vw, 280px" />
        {rank !== undefined ? <span className="absolute left-2 top-2 z-10">
          <Badge size="s" variant="accent" className="tabular">
            #{rank}
          </Badge>
        </span> : null}
        <span className="absolute right-2 top-2 z-10 max-w-[70%]">
          <ListingBadges venue={sale.venue} chain={sale.chain} quantity={sale.asset.quantity} stacked />
        </span>
      </div>
      <div className="px-3 pt-2.5">
        <p className="truncate text-sm font-semibold tracking-tight">
          {sale.name}
        </p>
      </div>
      <div className="sale-card-footer mt-auto px-3 pb-3 pt-3">
        <div className="market-quotes sale-quote-group">
          <SalePriceQuote
            priceLovelace={sale.priceLovelace}
            chain={sale.chain}
            featured
          />
          <SoldAgoQuote soldAt={sale.soldAt} />
        </div>
      </div>
    </Link>
  );
}

function SaleListRow({
  sale,
  rank,
  showChain,
}: {
  sale: Sale;
  rank: number;
  showChain: boolean;
}) {
  return (
    <Link
      href={assetPath(sale.asset.unit, sale.chain)}
      data-testid="sale-row"
      className="market-list-row grid grid-cols-[1.5rem_2.5rem_minmax(0,1fr)] items-center gap-x-3 gap-y-2 px-3 py-3 transition-colors hover:bg-background/40 sm:flex sm:gap-3 sm:px-4"
    >
      <span className={`w-6 shrink-0 text-xs tabular ${rankClass()}`}>
        {rank}
      </span>
      <span className="relative h-10 w-10 shrink-0 overflow-hidden rounded-lg">
        <NftMedia seed={sale.asset.unit} name={sale.name} image={sale.image} sizes="40px" compact />
      </span>
      <span className="min-w-0 flex-1">
        <span data-testid="sale-row-title" className="block min-w-0 truncate text-sm font-medium">
          {sale.name}
        </span>
        <span data-testid="sale-vendor" className="text-[11px] text-muted">
          {VENUE_LABEL[sale.venue]}
        </span>
      </span>
      <div className="col-span-2 col-start-2 flex min-w-0 items-stretch gap-1.5 sm:shrink-0">
        <div className="market-quotes sale-quote-group sale-quote-group-compact">
          <SalePriceQuote
            priceLovelace={sale.priceLovelace}
            chain={sale.chain}
          />
          <SoldAgoQuote soldAt={sale.soldAt} />
        </div>
        {showChain ? <ChainListQuote chain={sale.chain} /> : null}
      </div>
    </Link>
  );
}

export function TopSoldDesk({
  windows,
  defaultView = "carousel",
  homepage = false,
}: {
  windows: Record<FeedRange, Sale[]>;
  defaultView?: RankedViewMode;
  homepage?: boolean;
}) {
  return (
    <RankedDesk
      testId="top-sold"
      title={homepage ? "Top 10 sold assets" : "Top sold"}
      describeRange={(range) =>
        `Top 10 unique sales by price in ${rangePhrase(range)}.`
      }
      windows={windows}
      defaultView={defaultView}
      presentation={homepage ? "sales" : undefined}
      homepage={homepage}
      filterItem={(sale, chain) => matchesChain(sale.chain, chain)}
      getKey={(sale) => sale.id}
      emptyMessage="No sales in this range."
      filterTestIdPrefix="top-sold"
      carouselStepLabels={{ prev: "Previous sales", next: "Next sales" }}
      renderCarousel={(sale, index) => (
        <SaleTile sale={sale} rank={index + 1} />
      )}
      renderListRow={(sale, index, { showChain }) => (
        <SaleListRow sale={sale} rank={index + 1} showChain={showChain} />
      )}
    />
  );
}
