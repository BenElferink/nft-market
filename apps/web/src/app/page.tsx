import { UnavailableState } from "@/components/ui/unavailable-state";
import { loadLatestMintImages, loadShellCatalog } from "@/lib/catalog-loaders";
import { HomeMarket } from "@/components/home-market";
import { HomeActivityGrid } from "@/components/home-activity-grid";
import { HomeChronologicalFeeds } from "@/components/home-chronological-feeds";
import { HomePageFeeds } from "@/components/home-page-feeds";

export const dynamic = "force-dynamic";

export default async function HomePage() {
  const catalog = await loadShellCatalog();
  if (catalog.loadError) return <UnavailableState title="The market could not be loaded" />;
  const collectionWindows = catalog.topCollections ?? { 1: [], 7: [], 30: [], 90: [] };
  const mintImages = await loadLatestMintImages(
    Object.values(collectionWindows).flatMap(rows => rows.map(row => row.collection)),
  );

  return (
    <div className="space-y-8">
      <HomePageFeeds>
        <HomeMarket salesWindows={catalog.topSold ?? { 1: [], 7: [], 30: [], 90: [] }} windows={collectionWindows} mintImages={mintImages}
          stats={{ volume24hLovelace: catalog.volume24hLovelace ?? null, offerTvlLovelace: catalog.offerTvlLovelace ?? null,
            listingCount: catalog.listingCount ?? null, collectionCount: catalog.collectionCount ?? null }} />
        <HomeChronologicalFeeds />
        <HomeActivityGrid />
      </HomePageFeeds>
    </div>
  );
}
