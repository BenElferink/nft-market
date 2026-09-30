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
import { Badge } from "@/components/badge";
import { SiteActions } from "@/components/wordmark";
import { HeroBand } from "@/components/hero-band";
import { HeroVenueBanner } from "@/components/hero-venue-banner";
import { TopCollectionsDesk } from "@/components/top-collections-desk";
import { HomeLiveListings } from "@/components/home-live-listings";
import { HomePageFeeds } from "@/components/home-page-feeds";
import { TopSoldDesk } from "@/components/top-sold-desk";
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
        <div>
          <Badge variant="up" size="m" className="w-fit">
            <span className="pulse-dot inline-block h-1.5 w-1.5 rounded-full bg-up" />
            Live
          </Badge>
          <h1 className="mt-2 text-3xl font-semibold tracking-tight sm:text-4xl">
            <span className="headline-feed">{SITE_HEADLINE}</span>{" "}
            <SiteActions showSuffix={false} className="text-sm sm:text-base" />
          </h1>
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
