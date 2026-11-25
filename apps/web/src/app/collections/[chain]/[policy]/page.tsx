import { Suspense } from "react";
import { notFound } from "next/navigation";
import type { Metadata } from "next";
import { collectionHasNfts, collectionPath, SITE_DESCRIPTION } from "@aggro/types";
import { CollectionMarket } from "@/components/collection-market";
import { requireUrlChain } from "@/lib/chain-route";
import { collectionOgImage } from "@/lib/collection-art";
import { loadCollectionDeskPart, loadCollectionHead } from "@/lib/collection-desk-loader";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata({
  params,
}: {
  params: Promise<{ chain: string; policy: string }>;
}): Promise<Metadata> {
  const { chain: chainSegment, policy } = await params;
  const chain = requireUrlChain(chainSegment);
  const collection = await loadCollectionHead(policy, chain);
  if (!collection || !collectionHasNfts(collection)) return pageMetadata({ title: "Not found" });
  return await pageMetadata({
    title: collection.title,
    description: collection.description || SITE_DESCRIPTION,
    path: collectionPath(collection.policyId, chain),
    images: [collectionOgImage(collection, collection.latestMintImage)],
  });
}

/**
 * Streams in behind the header; a failed read becomes a retryable panel, never a
 * failed page. Activity is shown only in its drawer, which reads it on open, so
 * the grid never waits for it and the page never carries it.
 */
async function CollectionMarketData({ policy, chain }: { policy: string; chain: ReturnType<typeof requireUrlChain> }) {
  const collection = await loadCollectionHead(policy, chain);
  if (!collection) return null;
  const desk = await loadCollectionDeskPart(policy, chain);
  return (
    <CollectionMarket
      key={`${chain}:${collection.policyId}`}
      collection={collection}
      initial={{ desk: desk.ok ? desk.data : undefined }}
    />
  );
}

export default async function CollectionPage({
  params,
}: {
  params: Promise<{ chain: string; policy: string }>;
}) {
  const { chain: chainSegment, policy } = await params;
  const chain = requireUrlChain(chainSegment);
  const collection = await loadCollectionHead(policy, chain);
  if (!collection || !collectionHasNfts(collection)) notFound();
  return (
    <Suspense fallback={<CollectionMarket key={`${chain}:${collection.policyId}`} collection={collection} />}>
      <CollectionMarketData policy={policy} chain={chain} />
    </Suspense>
  );
}
