import {
  loadLatestMintImages,
  loadShellCatalog,
} from "@/lib/catalog-loaders";
import { compactNumber, formatAda } from "@aggro/tx";
import { SITE_HEADLINE } from "@aggro/types";
import { HeroIntro } from "@/components/hero-intro";
import { HeroBand } from "@/components/hero-band";
import { HeroVenueBanner } from "@/components/hero-venue-banner";
import { TopCollectionsDesk } from "@/components/top-collections-desk";
import { HomeLiveListings } from "@/components/home-live-listings";
import { HomePageFeeds } from "@/components/home-page-feeds";
import { TopSoldDesk } from "@/components/top-sold-desk";

export const dynamic = "force-dynamic";

export default async function HomePage() {
  const catalog = await loadShellCatalog();
  if (catalog.loadError) return <div role="alert" className="glass rounded-2xl p-6 text-danger">The market could not be loaded. Refresh and try again.</div>;
  const collections = catalog.collections;
  const windows = catalog.topSold ?? { 1: [], 7: [], 30: [], 90: [] };
  const collectionWindows = catalog.topCollections ?? { 1: [], 7: [], 30: [], 90: [] };
  const offerTvlLovelace =
    catalog.offerTvlLovelace ?? "0";
  const volume24hLovelace =
    catalog.volume24hLovelace ?? "0";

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
        <HeroIntro headline={SITE_HEADLINE} />

        <HeroVenueBanner />

        <dl className="mt-3 grid grid-cols-2 gap-2 sm:grid-cols-4">
          <div className="home-stat rounded-xl border px-3 py-2">
            <dt className="text-[10px] font-semibold uppercase tracking-[0.12em] text-muted">
              24h volume
            </dt>
            <dd className="mt-0.5 text-sm font-semibold tabular">
              {formatAda(volume24hLovelace)}
            </dd>
          </div>
          <div
            className="home-stat rounded-xl border px-3 py-2"
          >
            <dt className="text-[10px] font-semibold uppercase tracking-[0.12em] text-muted">
              Offer TVL
            </dt>
            <dd className="mt-0.5 text-sm font-semibold tabular">
              {formatAda(offerTvlLovelace)}
            </dd>
          </div>
          <div className="home-stat rounded-xl border px-3 py-2">
            <dt className="text-[10px] font-semibold uppercase tracking-[0.12em] text-muted">
              Listings
            </dt>
            <dd className="mt-0.5 text-sm font-semibold tabular">
              {compactNumber(listingCount)}
            </dd>
          </div>
          <div
            className="home-stat rounded-xl border px-3 py-2"
          >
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
