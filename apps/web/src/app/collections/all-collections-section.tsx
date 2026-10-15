import { loadCollections } from "@/lib/catalog-loaders";
import { CollectionExplorer } from "@/components/catalog-desks";

export async function AllCollectionsSection() {
  const rows = await loadCollections(101, { sort: "volume", dir: "desc" });
  const collections = rows.slice(0, 100);
  return <CollectionExplorer collections={collections} hasMore={rows.length > 100} />;
}
