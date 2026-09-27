import { loadCollections, loadLatestMintImages } from "@aggro/indexer";
import { CollectionExplorer } from "@/components/catalog-desks";
import { PageIntro } from "@/components/page-intro";
import { pageMetadata } from "@/lib/site";

export const dynamic = "force-dynamic";

export async function generateMetadata() {
  return pageMetadata({ title: "Collections", path: "/collections" });
}

export default async function CollectionsPage() {
  const collections = await loadCollections();
  const mintImages = await loadLatestMintImages(collections);
  return (
    <div className="space-y-5">
      <PageIntro kicker="Catalog" title="Collections" />
      <CollectionExplorer collections={collections} mintImages={mintImages} />
    </div>
  );
}
