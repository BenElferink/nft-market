import { notFound } from "next/navigation";
import type { Metadata } from "next";
import { loadCollectionPage } from "@/lib/collection-desk-loader";
import { collectionHasNfts, collectionPath, resolveCollectionMedia, SITE_DESCRIPTION } from "@aggro/types";
import { CollectionDiscovery } from "@/components/collection-discovery";
import { requireUrlChain } from "@/lib/chain-route";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata({
  params,
}: {
  params: Promise<{ chain: string; policy: string }>;
}): Promise<Metadata> {
  const { chain: chainSegment, policy } = await params;
  const chain = requireUrlChain(chainSegment);
  const { collection, latestMintImage } = await loadCollectionPage(policy, chain);
  if (!collection || !collectionHasNfts(collection)) return pageMetadata({ title: "Not found" });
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
  const { collection, listings, offers, latestMintImage, events, hasMoreAssets, hasMoreOffers, facets } = await loadCollectionPage(policy, chain);
  if (!collection || !collectionHasNfts(collection)) notFound();
  return (
    <CollectionDiscovery
      key={`${chain}:${collection.policyId}`}
      collection={collection}
      listings={listings}
      offers={offers}
      events={events}
      latestMintImage={latestMintImage}
      infinite={{ hasMoreAssets: hasMoreAssets ?? false, hasMoreOffers: hasMoreOffers ?? false, facets: facets ?? [] }}
    />
  );
}
