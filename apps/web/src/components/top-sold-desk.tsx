"use client";

import Link from "next/link";
import type { Sale } from "@aggro/types";
import { VENUE_LABEL, assetPath, defaultCollectionTitle, matchesChain } from "@aggro/types";
import { NftMedia } from "@/components/nft-media";
import { Badge } from "@/components/badge";
import {
  ChainListQuote,
  SalePriceQuote,
  SoldAgo,
  SoldAgoQuote,
} from "@/components/ranked-list-quote";
import { AssetKindBadge, VenueBadge } from "@/components/venue-badge";
import { ActivityKindBadge } from "@/components/activity-kind-badge";
import { AssetCard, AssetCardPrice } from "@/components/asset-card";
import { NativeAssets, nativeSummary } from "@/components/native-assets";
import {
  RankedDesk,
  rankClass,
  rangePhrase,
  allTimePhrase,
  type RankedViewMode,
} from "@/components/ranked-desk";
import type { FeedWindows } from "@/components/home-feed-filters";

export function SaleTile({ sale, rank, collectionTitle }: { sale: Sale; rank?: number; collectionTitle?: string }) {
  const at = Date.parse(sale.soldAt);
  const policy = sale.collectionPolicyId || sale.asset.policyId;
  const collection = policy ? collectionTitle || defaultCollectionTitle(policy) : "Unknown collection";
  return <AssetCard
    href={assetPath(sale.asset.unit, sale.chain)}
    linkWholeCard
    data-testid="sale-card"
    title={sale.name || "Unnamed asset"}
    mediaSeed={sale.asset.unit}
    image={sale.image}
    unit={sale.asset.unit}
    sizes="(max-width: 639px) 50vw, 280px"
    badge={<ActivityKindBadge kind="sale" size="s" />}
    cornerBadge={rank !== undefined ? <Badge size="s" variant="accent" className="tabular">#{rank}</Badge> : undefined}
    subtitle={<><p className="truncate" title={collection}>{collection}</p><AssetKindBadge quantity={sale.asset.quantity} truncate /></>}
    aside={<VenueBadge venue={sale.venue} chain={sale.chain} />}
    quote={<AssetCardPrice
      label="Sold for"
      age={<time data-testid="sale-sold-at" className="tabular" dateTime={Number.isFinite(at) ? sale.soldAt : undefined}><SoldAgo soldAt={sale.soldAt} /></time>}
      amount={sale.priceLovelace}
      summary={nativeSummary({ assets: sale.priceAssets, lovelace: sale.priceLovelace, chain: sale.chain })}
      chain={sale.chain}
      amountTestId="sale-card-amount"
    />}
  />;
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
        <NftMedia seed={sale.asset.unit} name={sale.name} image={sale.image} unit={sale.asset.unit} sizes="40px" compact />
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
          {sale.priceAssets?.length ? <div className="min-w-0"><NativeAssets assets={sale.priceAssets} />{/^[1-9][0-9]*$/.test(sale.priceLovelace) ? <SalePriceQuote priceLovelace={sale.priceLovelace} chain={sale.chain} /> : null}</div> : <SalePriceQuote
            priceLovelace={sale.priceLovelace}
            chain={sale.chain}
          />}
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
  dataThrough,
  collectionTitles,
}: {
  windows: FeedWindows<Sale>;
  dataThrough?: string;
  defaultView?: RankedViewMode;
  homepage?: boolean;
  collectionTitles?: Record<string, string>;
}) {
  return (
    <RankedDesk
      testId="top-sold"
      title={homepage ? "Top 10 sold assets" : "Top sold"}
      dataThrough={dataThrough}
      describeRange={(range, through) => range === 0
        ? `Top 10 unique sales by price. ${allTimePhrase(through)}.`
        : `Top 10 unique sales by price in ${rangePhrase(range)}.`}
      windows={windows}
      defaultView={defaultView}
      presentation={homepage ? "sales" : undefined}
      homepage={homepage}
      filterItem={(sale, chain) => sale.priceScope !== "order" && matchesChain(sale.chain, chain)}
      getKey={(sale) => sale.projectionId ?? sale.id}
      emptyMessage="No sales in this range."
      filterTestIdPrefix="top-sold"
      carouselStepLabels={{ prev: "Previous sales", next: "Next sales" }}
      renderCarousel={(sale, index) => (
        <SaleTile sale={sale} rank={index + 1} collectionTitle={collectionTitles?.[sale.collectionPolicyId || sale.asset.policyId]} />
      )}
      renderListRow={(sale, index, { showChain }) => (
        <SaleListRow sale={sale} rank={index + 1} showChain={showChain} />
      )}
    />
  );
}
