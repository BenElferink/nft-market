import Link from "next/link";
import {
  catalogActivity,
  loadLatestMintImages,
  loadShellCatalog,
  rankCollectionsBySales,
  topSoldSales,
} from "@aggro/indexer";
import { compactNumber } from "@aggro/tx";
import { SITE_BLURB, SITE_HEADLINE } from "@aggro/types";
import { ListingExplorer } from "@/components/catalog-desks";
import { HeroBand } from "@/components/hero-band";
import { HomeCollectionsDesk } from "@/components/home-collections-desk";
import { TopSoldDesk } from "@/components/top-sold-desk";
import { ActivityToggle } from "@/components/activity-drawer";
import { ActivityFeed } from "@/components/activity-feed";
import { SiteActions } from "@/components/wordmark";
import { catalogForShell } from "@/lib/catalog-shell";

export const dynamic = "force-dynamic";

export default async function HomePage() {
  const catalog = await loadShellCatalog();
  const shell = catalogForShell(catalog);
  const listings = shell.listings;
  const collections = catalog.collections;
  const activity = catalogActivity(shell);
  const sales = catalog.sales ?? [];
  const windows = catalog.topSold ?? {
    1: topSoldSales(sales, { limit: 10, windowDays: 1 }).sales,
    7: topSoldSales(sales, { limit: 10, windowDays: 7 }).sales,
    30: topSoldSales(sales, { limit: 10, windowDays: 30 }).sales,
  };
  const collectionWindows = catalog.topCollections ?? {
    1: rankCollectionsBySales(collections, sales, { limit: 10, windowDays: 1 }),
    7: rankCollectionsBySales(collections, sales, { limit: 10, windowDays: 7 }),
    30: rankCollectionsBySales(collections, sales, {
      limit: 10,
      windowDays: 30,
    }),
  };
  const mintImages = await loadLatestMintImages(
    Object.values(collectionWindows).flatMap((rows) => rows.map((row) => row.collection)),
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
          <span className="chip">
            {compactNumber(catalog.listingCount ?? catalog.listings.length)} listings
          </span>
          <span className="chip">
            {compactNumber(
              catalog.collectionBidCount ??
                catalog.offers.filter((offer) => offer.kind === "collection").length,
            )}{" "}
            collection bids
          </span>
        </dl>
      </HeroBand>

      <TopSoldDesk windows={windows} />

      <HomeCollectionsDesk windows={collectionWindows} mintImages={mintImages} />

      <section>
        <div className="mb-4">
          <h2 className="text-xl font-semibold tracking-tight">
            Live listings
          </h2>
        </div>
        <ListingExplorer
          listings={listings}
          showMigrate
          tools={false}
          columns={{ min: 2, mid: 3, max: 5 }}
          maxHeightClass="max-h-[42rem]"
        />
      </section>

      <section data-testid="home-activity" className="space-y-4">
        <div className="flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
          <div className="min-w-0">
            <h2 className="text-xl font-semibold tracking-tight">
              Recent activity
            </h2>
            <p className="mt-1 max-w-lg text-sm text-muted">
              Listings, bids, and sales from Aggro and third-party contracts.
            </p>
          </div>
          <ActivityToggle className="btn-ghost px-3 py-1.5 text-sm">
            Full
          </ActivityToggle>
        </div>
        <ActivityFeed events={activity} heightPx={360} />
      </section>
    </div>
  );
}
