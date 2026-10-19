"use client";

import Link from "next/link";
import type { CSSProperties } from "react";
import {
  collectionPath,
  matchesChain,
} from "@aggro/types";
import { compactNumber, formatAda } from "@aggro/tx";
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

function nonnegativeLovelace(value?: string): bigint {
  try {
    const amount = BigInt(value ?? "0");
    return amount > 0n ? amount : 0n;
  } catch {
    return 0n;
  }
}

function CollectionLeaderboardRow({ row, rank, mintImage, topVolume }: {
  row: RankedCollection;
  rank: number;
  mintImage?: string;
  topVolume: string;
}) {
  const { collection } = row;
  const { logo } = collectionArt(collection, mintImage);
  const volume = nonnegativeLovelace(row.volumeLovelace);
  const maxVolume = nonnegativeLovelace(topVolume);
  const share = maxVolume > 0n ? Math.min(100, Number(volume * 10_000n / maxVolume) / 100) : 0;
  const floorAmount = nonnegativeLovelace(collection.floorLovelace);
  const floor = floorAmount > 0n ? formatAda(floorAmount.toString(), collection.chain) : "—";
  return (
    <Link href={collectionPath(collection.policyId, collection.chain)} data-testid="collection-row" className="home-collection-leader card-hover glass" style={{ "--volume-share": `${share}%` } as CSSProperties}>
      <span className="text-xs tabular text-muted" aria-label={`Rank ${rank}`}>{rank}</span>
      <span className="relative h-11 w-11 shrink-0 overflow-hidden rounded-xl">
        <NftMedia seed={collection.policyId} name={`${collection.title} logo`} image={logo} sizes="44px" kind="logo" />
      </span>
      <span className="min-w-0">
        <span className="block truncate text-sm font-semibold tracking-tight">{collection.title}</span>
        <span className="mt-0.5 block text-[11px] text-muted">{compactNumber(row.salesCount)} {row.salesCount === 1 ? "sale" : "sales"} <span aria-hidden="true">·</span> Floor {floor}</span>
      </span>
      <span className="home-collection-volume min-w-0 text-right">
        <span className="block break-words text-sm font-semibold tabular">{formatAda(volume.toString(), collection.chain)}</span>
        <span className="block text-[10px] uppercase tracking-wide text-muted">Volume</span>
      </span>
    </Link>
  );
}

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
  const { banner, logo } = collectionArt(collection, mintImage);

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
  const { logo } = collectionArt(collection, mintImage);

  return (
    <Link
      href={collectionPath(collection.policyId, collection.chain)}
      data-testid="collection-row"
      className="market-list-row grid grid-cols-[1.5rem_2.5rem_minmax(0,1fr)] items-center gap-x-3 gap-y-2 px-3 py-3 transition-colors hover:bg-background/40 sm:flex sm:gap-3 sm:px-4"
    >
      <span className={`w-6 shrink-0 text-xs tabular ${rankClass()}`}>
        {rank}
      </span>
      <span className="relative h-10 w-10 shrink-0 overflow-hidden rounded-lg">
        <NftMedia
          seed={collection.policyId}
          name={`${collection.title} logo`}
          image={logo}
          sizes="40px"
          kind="logo"
        />
      </span>
      <span className="min-w-0 flex-1">
        <span data-testid="collection-row-title" className="block min-w-0 truncate text-sm font-medium">
          {collection.title}
        </span>
        <span className="text-[11px] uppercase tracking-[0.12em] text-muted">
          {compactNumber(row.salesCount)}{" "}
          {row.salesCount === 1 ? "sale" : "sales"}
        </span>
      </span>
      <span className="col-span-2 col-start-2 flex min-w-0 items-stretch gap-1.5 sm:shrink-0">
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
  homepage = false,
}: {
  windows: Record<FeedRange, RankedCollection[]>;
  mintImages?: Record<string, string>;
  defaultView?: RankedViewMode;
  showAllLink?: boolean;
  testId?: string;
  filterTestIdPrefix?: string;
  listTestId?: string;
  carouselTestId?: string;
  homepage?: boolean;
}) {
  return (
    <RankedDesk
      testId={testId}
      title={homepage ? "Top 10 collections" : "Top collections"}
      describeRange={(range) => `Top 10 by volume in ${rangePhrase(range)}.`}
      windows={windows}
      defaultView={defaultView}
      homePresentation={homepage ? "collections" : undefined}
      filterItem={(row, chain) => matchesChain(row.collection.chain, chain)}
      getKey={(row) => `${row.collection.chain}:${row.collection.policyId}`}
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
      renderListRow={(row, index, { showChain, firstItem }) => homepage ? (
        <CollectionLeaderboardRow row={row} rank={index + 1} mintImage={mintImages[row.collection.policyId]} topVolume={firstItem.volumeLovelace} />
      ) : (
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
