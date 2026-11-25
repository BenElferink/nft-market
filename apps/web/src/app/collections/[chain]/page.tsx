import { notFound, redirect } from "next/navigation";
import { loadCollectionHead } from "@/lib/collection-desk-loader";
import { chainFromSegment, collectionPath } from "@aggro/types";

export default async function CollectionChainOrLegacy({
  params,
}: {
  params: Promise<{ chain: string }>;
}) {
  const { chain: segment } = await params;
  if (chainFromSegment(segment)) notFound();
  const collection = await loadCollectionHead(segment, "cardano");
  if (!collection) notFound();
  redirect(collectionPath(segment, collection.chain));
}
