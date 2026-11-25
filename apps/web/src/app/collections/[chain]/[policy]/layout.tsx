import type { ReactNode } from "react";
import { notFound } from "next/navigation";
import { collectionHasNfts } from "@aggro/types";
import { requireUrlChain } from "@/lib/chain-route";
import { loadCollectionHead } from "@/lib/collection-desk-loader";

/**
 * Resolves the collection above the segment's loading boundary: a not-found
 * thrown here is still a real HTTP 404, while one thrown inside a streamed
 * page would arrive after the 200 status was sent. A backend outage throws
 * instead and reaches the retryable error boundary.
 */
export default async function CollectionLayout({
  children,
  params,
}: {
  children: ReactNode;
  params: Promise<{ chain: string; policy: string }>;
}) {
  const { chain: chainSegment, policy } = await params;
  const chain = requireUrlChain(chainSegment);
  const collection = await loadCollectionHead(policy, chain);
  if (!collection || !collectionHasNfts(collection)) notFound();
  return children;
}
