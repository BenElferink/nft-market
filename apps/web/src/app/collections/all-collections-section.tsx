import { loadCollections } from "@/lib/catalog-loaders";
import { CollectionExplorer } from "@/components/catalog-desks";
import { DESK_PAGE_SIZE } from "@/lib/desk-page";

export async function AllCollectionsSection() {
  // One row more than a page says whether the feed has a next page to read.
  const rows = await loadCollections(DESK_PAGE_SIZE + 1, { sort: "volume", dir: "desc" });
  const collections = rows.slice(0, DESK_PAGE_SIZE);
  return <CollectionExplorer collections={collections} hasMore={rows.length > DESK_PAGE_SIZE} />;
}
