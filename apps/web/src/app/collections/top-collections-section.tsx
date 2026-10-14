import {
  loadLatestMintImages,
  loadShellCatalog,
} from "@/lib/catalog-loaders";
import { TopCollectionsDesk } from "@/components/top-collections-desk";

export async function TopCollectionsSection() {
  const catalog = await loadShellCatalog();
  const windows = catalog.topCollections ?? { 1: [], 7: [], 30: [], 90: [] };
  const mintImages = await loadLatestMintImages(
    Object.values(windows).flatMap((rows) => rows.map((entry) => entry.collection)),
  );

  return <TopCollectionsDesk windows={windows} mintImages={mintImages} />;
}
