"use client";

import type { Sale } from "@aggro/types";
import { compactNumber, formatAda } from "@aggro/tx";
import type { LatestMint, RankedCollection } from "@/lib/catalog-types";
import { HomeMarketIntro } from "@/components/home-market-intro";
import { TopSoldDesk } from "@/components/top-sold-desk";
import { TopCollectionsDesk } from "@/components/top-collections-desk";
import type { FeedRange } from "@/components/home-feed-filters";
import styles from "./home-market.module.css";

/** Preserve the compact hero while presenting price and volume rankings below it. */
export function HomeMarket({ windows, salesWindows, mintImages, stats }: {
  windows: Record<FeedRange, RankedCollection[]>;
  salesWindows: Record<FeedRange, Sale[]>;
  mintImages: Record<string, LatestMint>;
  stats: { volume24hLovelace: string | null; offerTvlLovelace: string | null; listingCount: number | null; collectionCount: number | null };
}) {
  return (
    <section className={styles.market} aria-label="Market rankings" data-testid="home-market">
      <div className={`glass market-glass ${styles.hero}`} data-testid="home-market-hero">
        <HomeMarketIntro />
        <div className={styles.heading}>
          <dl className={styles.summary} aria-label="Global market totals">
            <div><dt>24h volume</dt><dd>{stats.volume24hLovelace === null ? "—" : formatAda(stats.volume24hLovelace)}</dd></div>
            <div><dt>Offer TVL</dt><dd>{stats.offerTvlLovelace === null ? "—" : formatAda(stats.offerTvlLovelace)}</dd></div>
            <div><dt>Listings</dt><dd>{stats.listingCount === null ? "—" : compactNumber(stats.listingCount)}</dd></div>
            <div><dt>Collections</dt><dd>{stats.collectionCount === null ? "—" : compactNumber(stats.collectionCount)}</dd></div>
          </dl>
        </div>
      </div>
      <div className="space-y-8">
        <TopSoldDesk windows={salesWindows} homepage />
        <TopCollectionsDesk windows={windows} mintImages={mintImages} homepage showAllLink testId="collection-discovery" filterTestIdPrefix="home-collections" listTestId="home-collections-list" />
      </div>
    </section>
  );
}
