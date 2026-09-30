import Link from "next/link";
import {
  loadLatestMintImages,
  loadShellCatalog,
  rankCollectionsBySales,
  sumOfferTvlLovelace,
  sumSaleVolumeLovelace,
  topSoldSales,
} from "@aggro/indexer";
import { compactNumber, formatAda } from "@aggro/tx";
import { SITE_HEADLINE } from "@aggro/types";
import { HeroBand } from "@/components/hero-band";
import { HeroVenueBanner } from "@/components/hero-venue-banner";
import { TopCollectionsDesk } from "@/components/top-collections-desk";
import { HomeLiveListings } from "@/components/home-live-listings";
import { HomePageFeeds } from "@/components/home-page-feeds";
import { TopSoldDesk } from "@/components/top-sold-desk";
import { ActivityToggle } from "@/components/activity-drawer";
export const dynamic = "force-dynamic";

export default async function HomePage() {
  const catalog = await loadShellCatalog();
  const collections = catalog.collections;
  const sales = catalog.sales ?? [];
  const windows = {
    1: topSoldSales(sales, { limit: 10, windowDays: 1 }).sales,
    7: topSoldSales(sales, { limit: 10, windowDays: 7 }).sales,
    30: topSoldSales(sales, { limit: 10, windowDays: 30 }).sales,
    90: topSoldSales(sales, { limit: 10, windowDays: 90 }).sales,
    ...catalog.topSold,
  };
  const collectionWindows = {
    1: rankCollectionsBySales(collections, sales, { limit: 10, windowDays: 1 }),
    7: rankCollectionsBySales(collections, sales, { limit: 10, windowDays: 7 }),
    30: rankCollectionsBySales(collections, sales, { limit: 10, windowDays: 30 }),
    90: rankCollectionsBySales(collections, sales, { limit: 10, windowDays: 90 }),
    ...catalog.topCollections,
  };
  const offerTvlLovelace =
    catalog.offerTvlLovelace ?? sumOfferTvlLovelace(catalog.offers);
  const volume24hLovelace =
    catalog.volume24hLovelace ?? sumSaleVolumeLovelace(sales, 1);

  const mintImages = await loadLatestMintImages(
    Object.values(collectionWindows).flatMap((rows) =>
      rows.map((row) => row.collection),
    ),
  );

  const listingCount = catalog.listingCount ?? catalog.listings.length;
  const collectionCount = catalog.collectionCount ?? collections.length;

  return (
    <div className="space-y-8">
      <HeroBand>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0">
            <p className="chip chip-up w-fit">
              <span className="pulse-dot inline-block h-1.5 w-1.5 rounded-full bg-up" />
              Live
            </p>
            <h1 className="headline-feed mt-2 text-3xl font-semibold tracking-tight sm:text-4xl">
              {SITE_HEADLINE}
            </h1>
          </div>
          <div className="flex shrink-0 flex-wrap gap-2">
            <Link href="/collections" prefetch className="btn-primary px-3 py-1.5 text-sm">
              Collections
            </Link>
            <ActivityToggle className="btn-ghost px-3 py-1.5 text-sm" />
          </div>
        </div>

        <HeroVenueBanner />

        <dl className="mt-3 grid grid-cols-2 gap-2 sm:grid-cols-4">
          <div className="glass rounded-xl px-3 py-2">
            <dt className="text-[10px] font-semibold uppercase tracking-[0.12em] text-muted">
              24h volume
            </dt>
            <dd className="mt-0.5 text-sm font-semibold tabular">
              {formatAda(volume24hLovelace)}
            </dd>
          </div>
          <div className="glass rounded-xl px-3 py-2">
            <dt className="text-[10px] font-semibold uppercase tracking-[0.12em] text-muted">
              Offer TVL
            </dt>
            <dd className="mt-0.5 text-sm font-semibold tabular">
              {formatAda(offerTvlLovelace)}
            </dd>
          </div>
          <div className="glass rounded-xl px-3 py-2">
            <dt className="text-[10px] font-semibold uppercase tracking-[0.12em] text-muted">
              Listings
            </dt>
            <dd className="mt-0.5 text-sm font-semibold tabular">
              {compactNumber(listingCount)}
            </dd>
          </div>
          <div className="glass rounded-xl px-3 py-2">
            <dt className="text-[10px] font-semibold uppercase tracking-[0.12em] text-muted">
              Collections
            </dt>
            <dd className="mt-0.5 text-sm font-semibold tabular">
              {compactNumber(collectionCount)}
            </dd>
          </div>
        </dl>
      </HeroBand>

      <HomePageFeeds>
        <TopSoldDesk windows={windows} />

        <TopCollectionsDesk
          windows={collectionWindows}
          mintImages={mintImages}
          defaultView="list"
          showAllLink
          testId="collection-discovery"
          filterTestIdPrefix="home-collections"
          listTestId="home-collections-list"
        />

        <HomeLiveListings />
      </HomePageFeeds>
    </div>
  );
}
