"use client";

import Link from "next/link";
import { ArrowRight } from "lucide-react";
import { assetPath, collectionPath, matchesChain, VENUE_LABEL, type CollectionRecord, type ChainId, type Sale } from "@aggro/types";
import { compactNumber, formatAda } from "@aggro/tx";
import type { RankedCollection } from "@/lib/catalog-types";
import { collectionArt } from "@/lib/collection-art";
import { NftMedia } from "@/components/nft-media";
import { HomeMarketIntro } from "@/components/home-market-intro";
import { ChainFilter } from "@/components/chain-filter";
import { TIME_RANGES } from "@/components/filter-drawer";
import { choiceKeyboard } from "@/components/ui/choice-keyboard";
import { useFeedChainFilter, useFeedRange, type FeedRange } from "@/components/home-feed-filters";
import styles from "./home-market.module.css";

function floorLabel(value: string | undefined, chain?: ChainId) {
  try { return value && BigInt(value) > 0n ? formatAda(value, chain) : "—"; } catch { return "—"; }
}

type MarketEntry = { collection: CollectionRecord; ranking?: RankedCollection };

/** The API supplies price-ranked sales and volume-ranked collections per window. */
export function HomeMarket({ windows, salesWindows, collections, mintImages, stats, catalogUnavailable = false }: {
  windows: Record<FeedRange, RankedCollection[]>;
  salesWindows: Record<FeedRange, Sale[]>;
  collections: CollectionRecord[];
  catalogUnavailable?: boolean;
  mintImages: Record<string, string>;
  stats: { volume24hLovelace: string | null; offerTvlLovelace: string | null; listingCount: number | null; collectionCount: number | null };
}) {
  const [range, setRange] = useFeedRange();
  const [chain, setChain] = useFeedChainFilter();
  const ranked = windows[range].filter(row => matchesChain(row.collection.chain, chain)).slice(0, 10);
  const sales = salesWindows[range].filter(sale => matchesChain(sale.chain, chain)).slice(0, 10);
  const entries: MarketEntry[] = ranked.length
    ? ranked.map(ranking => ({ collection: ranking.collection, ranking }))
    : collections.filter(collection => matchesChain(collection.chain, chain)).slice(0, 10).map(collection => ({ collection }));
  const rangeLabel = TIME_RANGES.find(item => item.days === range)!.label;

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
          <div className={styles.controls}>
            <div role="radiogroup" aria-label="Market ranking range" className={styles.ranges} onKeyDown={choiceKeyboard}>
              {TIME_RANGES.map(item => <button key={item.days} type="button" role="radio" aria-checked={range === item.days}
                tabIndex={range === item.days ? 0 : -1} onClick={() => setRange(item.days)}>{item.label}</button>)}
            </div>
            <ChainFilter value={chain} onChange={setChain} className={styles.chains} />
          </div>
        </div>
      </div>
      <div className={styles.desks}>
        <section className={`market-glass ${styles.desk}`} aria-label={ranked.length ? "Top collections" : "Collections"} data-testid="home-collections">
          <div className={styles.deskHeading}><h2>{ranked.length ? "Top collections" : "Collections"}</h2>
            <Link href="/collections">View all <ArrowRight aria-hidden="true" /></Link>
          </div>
          {entries.length ? <>
            <div className={`${styles.columns} ${styles.collectionGrid}`} aria-hidden="true"><span className={styles.nameColumn}>{ranked.length ? `${rangeLabel} by volume` : "Collection"}</span><span>Floor</span><span>{ranked.length ? "Volume" : ""}</span><span>{ranked.length ? "Sales" : ""}</span></div>
            <ol className={styles.list} aria-label={ranked.length ? `${rangeLabel} collection rankings` : "Collections"}>
              {entries.map(({ collection, ranking }, index) => <li key={`${collection.chain}:${collection.policyId}`}>
                <Link href={collectionPath(collection.policyId, collection.chain)} data-testid="home-collection-link" className={`${styles.row} ${styles.collectionGrid}`}>
                  <span className={styles.rank}>{ranking ? String(index + 1).padStart(2, "0") : ""}</span>
                  <span className={styles.thumbnail}><NftMedia seed={collection.policyId} name={`${collection.title} logo`} image={collectionArt(collection, mintImages[collection.policyId]).logo} kind="logo" sizes="40px" /></span>
                  <span className={styles.identity}><span>{collection.title}</span></span>
                  <span className={styles.number} aria-label={`Floor ${floorLabel(collection.floorLovelace, collection.chain)}`}>{floorLabel(collection.floorLovelace, collection.chain)}</span>
                  <span className={styles.number} aria-label={ranking ? `Volume ${formatAda(ranking.volumeLovelace, collection.chain)}` : undefined}>{ranking ? formatAda(ranking.volumeLovelace, collection.chain) : ""}</span>
                  <span className={styles.number} aria-label={ranking ? `${ranking.salesCount} sales` : undefined}>{ranking ? compactNumber(ranking.salesCount) : ""}</span>
                </Link>
              </li>)}
            </ol>
          </> : <div className={styles.empty} role={catalogUnavailable ? "alert" : undefined}>
            <p>{catalogUnavailable ? "Collections are temporarily unavailable." : "No collections available for this chain."}</p>
            <div className={styles.recovery}>{catalogUnavailable ? <button type="button" onClick={() => window.location.reload()}>Try again</button> : null}<Link href="/collections">Explore collections <ArrowRight aria-hidden="true" /></Link></div>
          </div>}
        </section>
        <section className={`market-glass ${styles.desk}`} aria-label="Top sales" data-testid="home-top-sales">
          <div className={styles.deskHeading}><h2>Top sales</h2><span>{rangeLabel} · by price</span></div>
          {sales.length ? <>
            <div className={`${styles.columns} ${styles.saleGrid}`} aria-hidden="true"><span className={styles.nameColumn}>Asset</span><span>Price</span></div>
            <ol className={styles.list} aria-label={`${rangeLabel} top sales`}>
              {sales.map((sale, index) => <li key={sale.id}>
                <Link href={assetPath(sale.asset.unit, sale.chain)} data-testid="home-sale-link" className={`${styles.row} ${styles.saleGrid}`}>
                  <span className={styles.rank}>{String(index + 1).padStart(2, "0")}</span>
                  <span className={styles.thumbnail}><NftMedia seed={sale.asset.unit} name={sale.name} image={sale.image} sizes="40px" compact /></span>
                  <span className={styles.identity}><span>{sale.name}</span><small>{VENUE_LABEL[sale.venue]}</small></span>
                  <span className={styles.price}>{formatAda(sale.priceLovelace, sale.chain)}</span>
                </Link>
              </li>)}
            </ol>
          </> : <p className={styles.empty}>No sales in this range.</p>}
        </section>
      </div>
    </section>
  );
}
