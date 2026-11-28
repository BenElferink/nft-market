"use client";

import type { Sale } from "@aggro/types";
import { compactNumber, formatAda } from "@aggro/tx";
import type { LatestMint, RankedCollection } from "@/lib/catalog-types";
import { ChainCoverage } from "@/components/site-about";
import { HomeMarketIntro } from "@/components/home-market-intro";
import { TopSoldDesk } from "@/components/top-sold-desk";
import { TopCollectionsDesk } from "@/components/top-collections-desk";
import type { FeedWindows } from "@/components/home-feed-filters";
import { formatSaleDate } from "@/lib/home-range";
import styles from "./home-market.module.css";

type Stats = { volume24hLovelace: string | null; offerTvlLovelace: string | null; listingCount: number | null; collectionCount: number | null; lastSaleAt?: number | null };

/** Preserve the compact hero while presenting price and volume rankings below it. */
export function HomeMarket({ windows, salesWindows, mintImages, stats, collectionTitles }: {
  windows: FeedWindows<RankedCollection>;
  salesWindows: FeedWindows<Sale>;
  mintImages: Record<string, LatestMint>;
  stats: Stats;
  collectionTitles?: Record<string, string>;
}) {
  const through = formatSaleDate(stats.lastSaleAt);
  return (
    <section className={styles.market} aria-label="Market rankings" data-testid="home-market">
      <div className={`glass market-glass ${styles.hero}`} data-testid="home-market-hero">
        <HomeMarketIntro />
        <div className={styles.heading}>
          <div className={styles.chains} data-testid="market-chains"><ChainCoverage /></div>
          <dl className={styles.summary} aria-label="Global market totals">
            <div><dt>24h volume</dt><dd>{stats.volume24hLovelace === null ? "—" : formatAda(stats.volume24hLovelace)}</dd></div>
            <div><dt>Offer TVL</dt><dd>{stats.offerTvlLovelace === null ? "—" : formatAda(stats.offerTvlLovelace)}</dd></div>
            <div><dt>Listings</dt><dd>{stats.listingCount === null ? "—" : compactNumber(stats.listingCount)}</dd></div>
            <div><dt>Collections</dt><dd>{stats.collectionCount === null ? "—" : compactNumber(stats.collectionCount)}</dd></div>
          </dl>
        </div>
      </div>
      <div className="space-y-8">
        <TopSoldDesk windows={salesWindows} collectionTitles={collectionTitles} homepage dataThrough={through} />
        <TopCollectionsDesk windows={windows} mintImages={mintImages} homepage dataThrough={through} testId="collection-discovery" filterTestIdPrefix="home-collections" listTestId="home-collections-list" />
      </div>
    </section>
  );
}
