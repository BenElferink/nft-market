import {
  loadCollections,
  loadLatestMintImages,
  loadShellCatalog,
  rankCollectionsBySales,
} from "@aggro/indexer";
import { CollectionExplorer } from "@/components/catalog-desks";
import { TopCollectionsDesk } from "@/components/top-collections-desk";
import { pageMetadata } from "@/lib/site";

export const dynamic = "force-dynamic";

export async function generateMetadata() {
  return pageMetadata({ title: "Collections", path: "/collections" });
}

export default async function CollectionsPage() {
  const [collections, catalog] = await Promise.all([loadCollections(), loadShellCatalog()]);
  const sales = catalog.sales ?? [];
  const windows = {
    1: rankCollectionsBySales(collections, sales, { limit: 10, windowDays: 1 }),
    7: rankCollectionsBySales(collections, sales, { limit: 10, windowDays: 7 }),
    30: rankCollectionsBySales(collections, sales, { limit: 10, windowDays: 30 }),
    90: rankCollectionsBySales(collections, sales, { limit: 10, windowDays: 90 }),
    ...catalog.topCollections,
  };
  const mintImages = await loadLatestMintImages(
    Object.values(windows).flatMap((rows) => rows.map((entry) => entry.collection)),
  );

  return (
    <div className="space-y-8">
      <TopCollectionsDesk windows={windows} mintImages={mintImages} />
      <CollectionExplorer collections={collections} mintImages={mintImages} />
    </div>
  );
}
