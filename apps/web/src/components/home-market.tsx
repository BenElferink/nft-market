"use client";

import type { Sale } from "@aggro/types";
import { compactNumber, formatAda } from "@aggro/tx";
import type { LatestMint, RankedCollection } from "@/lib/catalog-types";
import { HomeMarketIntro } from "@/components/home-market-intro";
import { TradingOpensSoon } from "@/components/market-heartbeat";
import { useTradingUnavailable } from "@/components/trading-context";
import { TopSoldDesk } from "@/components/top-sold-desk";
import { TopCollectionsDesk } from "@/components/top-collections-desk";
import type { FeedRange } from "@/components/home-feed-filters";
import styles from "./home-market.module.css";

type Stats = { volume24hLovelace: string | null; offerTvlLovelace: string | null; listingCount: number | null; collectionCount: number | null };

const noAmount = (value: string | null) => value === null || /^0*$/.test(value);
const noRows = (windows: Record<FeedRange, readonly unknown[]>) => Object.values(windows).every(rows => rows.length === 0);

/** Preserve the compact hero while presenting price and volume rankings below it. */
export function HomeMarket({ windows, salesWindows, mintImages, stats }: {
  windows: Record<FeedRange, RankedCollection[]>;
  salesWindows: Record<FeedRange, Sale[]>;
  mintImages: Record<string, LatestMint>;
  stats: Stats;
}) {
  const readiness = useTradingUnavailable();
  // While trading is not available and nothing has sold, zero totals and two empty
  // rankings say nothing a guest can use. One panel replaces them; it returns to the
  // full hero as soon as trading is available or any sale or volume exists.
  const quiet = readiness !== null && noAmount(stats.volume24hLovelace) && noAmount(stats.offerTvlLovelace) && noRows(windows) && noRows(salesWindows);
  if (quiet) return (
    <section className={styles.market} aria-label="Market" data-testid="home-market">
      <div className={`glass market-glass ${styles.hero}`} data-testid="home-market-hero" data-state="quiet">
        <HomeMarketIntro status={<TradingOpensSoon message={readiness} />} />
        <p className="max-w-prose text-sm text-muted">Browse the catalog and external listings now. Sales, volume and rankings appear here once trading opens.</p>
        <dl className={`${styles.summary} ${styles.summaryCatalog}`} aria-label="Catalog totals">
          <div><dt>Listings</dt><dd>{stats.listingCount === null ? "—" : compactNumber(stats.listingCount)}</dd></div>
          <div><dt>Collections</dt><dd>{stats.collectionCount === null ? "—" : compactNumber(stats.collectionCount)}</dd></div>
        </dl>
      </div>
    </section>
  );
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
