import { loadCollections } from "@aggro/indexer";
import { CollectionExplorer } from "@/components/catalog-desks";

export async function AllCollectionsSection() {
  const collections = await loadCollections();
  return <CollectionExplorer collections={collections} />;
}
