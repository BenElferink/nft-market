"use client";

import Link from "next/link";
import {
  collectionPath,
  matchesChain,
} from "@aggro/types";
import { compactNumber } from "@aggro/tx";
import type { RankedCollection } from "@/lib/catalog-types";
import { NftMedia } from "@/components/nft-media";
import { CollectionQuotes } from "@/components/collection-quotes";
import { Badge } from "@/components/badge";
import { ChainListQuote } from "@/components/ranked-list-quote";
import { ChainBadge } from "@/components/venue-badge";
import {
  RankedDesk,
  rankClass,
  rangePhrase,
  type RankedViewMode,
} from "@/components/ranked-desk";
import type { FeedRange } from "@/components/home-feed-filters";
import { collectionArt } from "@/lib/collection-art";

function CollectionCarouselTile({
  row,
  rank,
  showChain,
  mintImage,
}: {
  row: RankedCollection;
  rank: number;
  showChain: boolean;
  mintImage?: string;
}) {
  const { collection } = row;
  const { banner, logo, bannerDelivery, logoDelivery } = collectionArt(collection, mintImage);

  return (
    <Link
      href={collectionPath(collection.policyId, collection.chain)}
      data-testid="collection-carousel-card"
      className="card-hover group glass market-card flex h-full flex-col overflow-hidden rounded-2xl"
    >
      <div className="relative aspect-[16/10]">
        <NftMedia
          seed={`${collection.policyId}-banner`}
          name={collection.title}
          image={banner}
          delivery={bannerDelivery}
          sizes="(max-width: 639px) 50vw, 280px"
          kind="banner"
        />
        <span className="absolute left-2 top-2 z-10">
          <Badge size="s" variant="accent" className="tabular">
            #{rank}
          </Badge>
        </span>
        {showChain ? (
          <span className="absolute right-2 top-2 z-10">
            <ChainBadge chain={collection.chain} />
          </span>
        ) : null}
      </div>
      <div className="px-3 py-2.5">
        <div className="flex items-center gap-2">
          <div className="relative h-8 w-8 shrink-0 overflow-hidden rounded-lg border border-border">
            <NftMedia
              seed={collection.policyId}
              name={`${collection.title} logo`}
              image={logo}
              delivery={logoDelivery}
              sizes="32px"
              kind="logo"
            />
          </div>
          <span className="min-w-0 truncate text-sm font-semibold tracking-tight">
            {collection.title}
          </span>
        </div>
        <p className="mt-1 text-[11px] uppercase tracking-[0.12em] text-muted">
          {compactNumber(row.salesCount)}{" "}
          {row.salesCount === 1 ? "sale" : "sales"}
        </p>
        <div className="mt-2">
          <CollectionQuotes
            collection={collection}
            size="market"
            volumeLovelace={row.volumeLovelace}
            showRoyalty={false}
          />
        </div>
      </div>
    </Link>
  );
}

function CollectionListRow({
  row,
  rank,
  showChain,
  mintImage,
}: {
  row: RankedCollection;
  rank: number;
  showChain: boolean;
  mintImage?: string;
}) {
  const { collection } = row;
  const { logo, logoDelivery } = collectionArt(collection, mintImage);

  return (
    <Link
      href={collectionPath(collection.policyId, collection.chain)}
      data-testid="collection-row"
      className="market-list-row flex items-center gap-3 px-4 py-3 transition-colors hover:bg-background/40"
    >
      <span className={`w-6 shrink-0 text-xs tabular ${rankClass()}`}>
        {rank}
      </span>
      <span className="relative h-10 w-10 shrink-0 overflow-hidden rounded-lg">
        <NftMedia
          seed={collection.policyId}
          name={`${collection.title} logo`}
          image={logo}
          delivery={logoDelivery}
          sizes="40px"
          kind="logo"
        />
      </span>
      <span className="min-w-0 flex-1">
        <span className="block min-w-0 truncate text-sm font-medium">
          {collection.title}
        </span>
        <span className="text-[11px] uppercase tracking-[0.12em] text-muted">
          {compactNumber(row.salesCount)}{" "}
          {row.salesCount === 1 ? "sale" : "sales"}
        </span>
      </span>
      <span className="flex shrink-0 items-stretch gap-1.5">
        <span className="w-32 shrink-0 sm:w-40 lg:w-44">
          <CollectionQuotes
            collection={collection}
            size="market"
            volumeLovelace={row.volumeLovelace}
            showRoyalty={false}
          />
        </span>
        {showChain ? <ChainListQuote chain={collection.chain} /> : null}
      </span>
    </Link>
  );
}

export function TopCollectionsDesk({
  windows,
  mintImages = {},
  defaultView = "carousel",
  showAllLink = false,
  testId = "top-collections",
  filterTestIdPrefix = "top-collections",
  listTestId,
  carouselTestId,
}: {
  windows: Record<FeedRange, RankedCollection[]>;
  mintImages?: Record<string, string>;
  defaultView?: RankedViewMode;
  showAllLink?: boolean;
  testId?: string;
  filterTestIdPrefix?: string;
  listTestId?: string;
  carouselTestId?: string;
}) {
  return (
    <RankedDesk
      testId={testId}
      title="Top collections"
      describeRange={(range) => `Top 10 by volume in ${rangePhrase(range)}.`}
      windows={windows}
      defaultView={defaultView}
      filterItem={(row, chain) => matchesChain(row.collection.chain, chain)}
      getKey={(row) => row.collection.policyId}
      emptyMessage="No collections sold in this range."
      filterTestIdPrefix={filterTestIdPrefix}
      listTestId={listTestId}
      carouselTestId={carouselTestId}
      carouselStepLabels={{
        prev: "Previous collections",
        next: "Next collections",
      }}
      headerExtra={
        showAllLink ? (
          <>
            <Link
              href="/collections"
              className="text-sm text-muted hover:text-foreground sm:hidden"
            >
              All
            </Link>
            <Link
              href="/collections"
              className="hidden text-sm text-muted hover:text-foreground sm:inline"
            >
              All
            </Link>
          </>
        ) : undefined
      }
      renderCarousel={(row, index, { showChain }) => (
        <CollectionCarouselTile
          row={row}
          rank={index + 1}
          showChain={showChain}
          mintImage={mintImages[row.collection.policyId]}
        />
      )}
      renderListRow={(row, index, { showChain }) => (
        <CollectionListRow
          row={row}
          rank={index + 1}
          showChain={showChain}
          mintImage={mintImages[row.collection.policyId]}
        />
      )}
    />
  );
}
