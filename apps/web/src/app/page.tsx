import { UnavailableState } from "@/components/ui/unavailable-state";
import { loadCollections, loadLatestMintImages, loadShellCatalog } from "@/lib/catalog-loaders";
import { HomeMarket } from "@/components/home-market";
import { HomeActivityFeeds } from "@/components/home-activity-feeds";
import { HomePageFeeds } from "@/components/home-page-feeds";

export const dynamic = "force-dynamic";

export default async function HomePage() {
  const catalog = await loadShellCatalog();
  if (catalog.loadError) return <UnavailableState title="The market could not be loaded" />;
  let collections = catalog.collections;
  let catalogUnavailable = false;
  // The compact home payload can omit catalog rows even when collections exist.
  // Fetch one existing catalog page only when the home rows cannot supply fallback.
  if (collections.length === 0 && catalog.collectionCount !== 0) {
    try { collections = await loadCollections(10, { sort: "volume", dir: "desc" }); }
    catch { catalogUnavailable = true; }
  }
  const collectionWindows = catalog.topCollections ?? { 1: [], 7: [], 30: [], 90: [] };
  // Keep provider lookups scoped to ranked art. Catalog fallback reuses available
  // collection artwork or NftMedia stock artwork when no image is known.
  const mintImages = await loadLatestMintImages([
    ...Object.values(collectionWindows).flatMap(rows => rows.map(row => row.collection)),
  ]);

  // This dynamic server route serializes one time boundary for consistent hydration.
  // eslint-disable-next-line react-hooks/purity
  const asOf = Date.now();

  return (
    <div className="space-y-5">
      <HomePageFeeds>
        <HomeMarket salesWindows={catalog.topSold ?? { 1: [], 7: [], 30: [], 90: [] }} windows={collectionWindows} collections={collections} mintImages={mintImages} catalogUnavailable={catalogUnavailable}
          stats={{ volume24hLovelace: catalog.volume24hLovelace ?? null, offerTvlLovelace: catalog.offerTvlLovelace ?? null,
            listingCount: catalog.listingCount ?? null, collectionCount: catalog.collectionCount ?? null }} />
        <HomeActivityFeeds sales={catalog.sales} asOf={asOf} />
      </HomePageFeeds>
    </div>
  );
}
