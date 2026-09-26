import { notFound } from "next/navigation";
import type { Metadata } from "next";
import { activityForCollection, catalogActivity, loadCatalog } from "@aggro/indexer";
import { collectionPath, SITE_DESCRIPTION } from "@aggro/types";
import { CollectionDesk } from "@/components/collection-desk";
import { onDesk, requireUrlChain } from "@/lib/chain-route";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata({
  params,
}: {
  params: Promise<{ chain: string; policy: string }>;
}): Promise<Metadata> {
  const { chain: chainSegment, policy } = await params;
  const chain = requireUrlChain(chainSegment);
  const catalog = await loadCatalog();
  const collection = catalog.collections.find((item) => item.policyId === policy && onDesk(item, chain));
  if (!collection) return pageMetadata({ title: "Not found" });
  const image = collection.banner || collection.logo;
  return await pageMetadata({
    title: collection.title,
    description: collection.description || SITE_DESCRIPTION,
    path: collectionPath(collection.policyId, chain),
    images: image ? [image] : undefined,
  });
}

export default async function CollectionPage({
  params,
}: {
  params: Promise<{ chain: string; policy: string }>;
}) {
  const { chain: chainSegment, policy } = await params;
  const chain = requireUrlChain(chainSegment);
  const catalog = await loadCatalog();
  const collection = catalog.collections.find((item) => item.policyId === policy && onDesk(item, chain));
  const listings = catalog.listings.filter((item) => item.collectionPolicyId === policy && onDesk(item, chain));
  const offers = catalog.offers.filter((item) => item.policyId === policy && onDesk(item, chain));
  const sales = (catalog.sales ?? []).filter((item) => item.collectionPolicyId === policy && onDesk(item, chain));
  if (!collection) notFound();
  return (
    <CollectionDesk
      collection={collection}
      listings={listings}
      offers={offers}
      events={activityForCollection(
        catalogActivity({ listings, offers, sales, collections: [collection] }),
        policy,
        chain,
      )}
    />
  );
}
