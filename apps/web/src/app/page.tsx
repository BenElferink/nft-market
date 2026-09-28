import Link from "next/link";
import {
  loadLatestMintImages,
  loadShellCatalog,
  rankCollectionsBySales,
  sumOfferTvlLovelace,
  sumSaleVolumeLovelace,
  topSoldSales,
} from "@aggro/indexer";
import { formatAda } from "@aggro/tx";
import { SITE_BLURB, SITE_HEADLINE } from "@aggro/types";
import { ListingExplorer } from "@/components/catalog-desks";
import { HeroBand } from "@/components/hero-band";
import { HomeCollectionsDesk } from "@/components/home-collections-desk";
import { HomePageFeeds } from "@/components/home-page-feeds";
import { TopSoldDesk } from "@/components/top-sold-desk";
import { ActivityToggle } from "@/components/activity-drawer";
import { SiteActions } from "@/components/wordmark";
import { catalogForShell } from "@/lib/catalog-shell";

export const dynamic = "force-dynamic";

export default async function HomePage() {
  const catalog = await loadShellCatalog();
  const shell = catalogForShell(catalog);
  const listings = shell.listings;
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

  return (
    <div className="space-y-10">
      <HeroBand>
        <p className="chip chip-up">
          <span className="pulse-dot inline-block h-1.5 w-1.5 rounded-full bg-up" />
          Live
        </p>
        <h1 className="headline-feed mt-4 max-w-sm text-5xl font-semibold tracking-tight sm:text-6xl">
          {SITE_HEADLINE}
        </h1>
        <p className="mt-4 max-w-sm text-base text-muted">
          <SiteActions />
          <br />
          {SITE_BLURB}
        </p>
        <div className="mt-6 flex flex-wrap gap-2">
          <Link href="/collections" className="btn-primary px-4 py-2 text-sm">
            Collections
          </Link>
          <ActivityToggle className="btn-ghost px-4 py-2 text-sm" />
        </div>
        <dl className="mt-8 flex flex-wrap gap-2">
          <span className="chip">{formatAda(volume24hLovelace)} volume (24h)</span>
          <span className="chip">{formatAda(offerTvlLovelace)} TVL</span>
        </dl>
      </HeroBand>

      <HomePageFeeds>
        <TopSoldDesk windows={windows} />

        <HomeCollectionsDesk windows={collectionWindows} mintImages={mintImages} />

        <section>
          <ListingExplorer
            listings={listings}
            showMigrate
            tools={false}
            title="Live listings"
            columns={{ min: 2, mid: 3, max: 5 }}
            height="42rem"
          />
        </section>
      </HomePageFeeds>
    </div>
  );
}
