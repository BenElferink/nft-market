import {
  loadLatestMintImages,
  loadShellCatalog,
  rankCollectionsBySales,
} from "@aggro/indexer";
import { TopCollectionsDesk } from "@/components/top-collections-desk";

export async function TopCollectionsSection() {
  const catalog = await loadShellCatalog();
  const sales = catalog.sales ?? [];
  const windows = {
    1: rankCollectionsBySales(catalog.collections, sales, { limit: 10, windowDays: 1 }),
    7: rankCollectionsBySales(catalog.collections, sales, { limit: 10, windowDays: 7 }),
    30: rankCollectionsBySales(catalog.collections, sales, { limit: 10, windowDays: 30 }),
    90: rankCollectionsBySales(catalog.collections, sales, { limit: 10, windowDays: 90 }),
    ...catalog.topCollections,
  };
  const mintImages = await loadLatestMintImages(
    Object.values(windows).flatMap((rows) => rows.map((entry) => entry.collection)),
  );

  return <TopCollectionsDesk windows={windows} mintImages={mintImages} />;
}
