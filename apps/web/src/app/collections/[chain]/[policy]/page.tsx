import { notFound } from "next/navigation";
import type { Metadata } from "next";
import { activityForCollection, catalogActivity, loadCollectionDesk } from "@aggro/indexer";
import { collectionPath, resolveCollectionMedia, SITE_DESCRIPTION } from "@aggro/types";
import { CollectionDesk } from "@/components/collection-desk";
import { requireUrlChain } from "@/lib/chain-route";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata({
  params,
}: {
  params: Promise<{ chain: string; policy: string }>;
}): Promise<Metadata> {
  const { chain: chainSegment, policy } = await params;
  const chain = requireUrlChain(chainSegment);
  const { collection, latestMintImage } = await loadCollectionDesk(policy, chain);
  if (!collection) return pageMetadata({ title: "Not found" });
  const media = resolveCollectionMedia(collection, latestMintImage);
  return await pageMetadata({
    title: collection.title,
    description: collection.description || SITE_DESCRIPTION,
    path: collectionPath(collection.policyId, chain),
    images: [media.banner || media.logo],
  });
}

export default async function CollectionPage({
  params,
}: {
  params: Promise<{ chain: string; policy: string }>;
}) {
  const { chain: chainSegment, policy } = await params;
  const chain = requireUrlChain(chainSegment);
  const { collection, listings, offers, sales, latestMintImage } = await loadCollectionDesk(policy, chain);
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
      latestMintImage={latestMintImage}
    />
  );
}
