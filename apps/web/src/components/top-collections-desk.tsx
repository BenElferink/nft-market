"use client";

import Link from "next/link";
import type { CSSProperties } from "react";
import {
  collectionPath,
  matchesChain,
} from "@aggro/types";
import { compactNumber, formatAda } from "@aggro/tx";
import type { LatestMint, RankedCollection } from "@/lib/catalog-types";
import { NftMedia } from "@/components/nft-media";
import {
  RankedDesk,
  rangePhrase,
  allTimePhrase,
} from "@/components/ranked-desk";
import type { FeedWindows } from "@/components/home-feed-filters";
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
  mintImage?: LatestMint;
  topVolume: string;
}) {
  const { collection } = row;
  const { logo } = collectionArt(collection, mintImage?.image, mintImage?.unit);
  const volume = nonnegativeLovelace(row.volumeLovelace);
  const maxVolume = nonnegativeLovelace(topVolume);
  const share = maxVolume > 0n ? Math.min(100, Number(volume * 10_000n / maxVolume) / 100) : 0;
  const floorAmount = nonnegativeLovelace(collection.floorLovelace);
  const floor = floorAmount > 0n ? formatAda(floorAmount.toString(), collection.chain) : "—";
  return (
    <Link href={collectionPath(collection.policyId, collection.chain)} data-testid="collection-row" className="collection-leader card-hover glass" style={{ "--volume-share": `${share}%` } as CSSProperties}>
      <span className="text-xs tabular text-muted" aria-label={`Rank ${rank}`}>{rank}</span>
      <span className="relative h-11 w-11 shrink-0 overflow-hidden rounded-xl">
        <NftMedia seed={collection.policyId} name={`${collection.title} logo`} image={logo} sizes="44px" kind="logo" />
      </span>
      <span className="min-w-0">
        <span data-testid="collection-row-title" className="block truncate text-sm font-semibold tracking-tight">{collection.title}</span>
        <span className="mt-0.5 block text-[11px] text-muted">{compactNumber(row.salesCount)} {row.salesCount === 1 ? "sale" : "sales"} <span aria-hidden="true">·</span> Floor {floor}</span>
      </span>
      <span className="collection-volume min-w-0 text-right">
        <span className="block break-words text-sm font-semibold tabular">{formatAda(volume.toString(), collection.chain)}</span>
        <span className="block text-[10px] uppercase tracking-wide text-muted">Volume</span>
      </span>
    </Link>
  );
}

export function TopCollectionsDesk({
  windows,
  mintImages = {},
  showAllLink = false,
  testId = "top-collections",
  filterTestIdPrefix = "top-collections",
  listTestId,
  homepage = false,
  dataThrough,
}: {
  windows: FeedWindows<RankedCollection>;
  dataThrough?: string;
  mintImages?: Record<string, LatestMint>;
  showAllLink?: boolean;
  testId?: string;
  filterTestIdPrefix?: string;
  listTestId?: string;
  homepage?: boolean;
}) {
  return (
    <RankedDesk
      testId={testId}
      title="Top 10 collections"
      dataThrough={dataThrough}
      describeRange={(range, through) => range === 0 ? `Top 10 by volume. ${allTimePhrase(through)}.` : `Top 10 by volume in ${rangePhrase(range)}.`}
      windows={windows}
      defaultView="list"
      presentation="collections"
      homepage={homepage}
      filterItem={(row, chain) => matchesChain(row.collection.chain, chain)}
      getKey={(row) => `${row.collection.chain}:${row.collection.policyId}`}
      emptyMessage="No collections sold in this range."
      filterTestIdPrefix={filterTestIdPrefix}
      listTestId={listTestId}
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
      renderListRow={(row, index, { firstItem }) => (
        <CollectionLeaderboardRow row={row} rank={index + 1} mintImage={mintImages[row.collection.policyId]} topVolume={firstItem.volumeLovelace} />
      )}
    />
  );
}
