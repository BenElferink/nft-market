import { notFound, redirect } from "next/navigation";
import { loadCatalog } from "@aggro/indexer";
import { chainFromSegment, collectionPath } from "@aggro/types";

export default async function CollectionChainOrLegacy({
  params,
}: {
  params: Promise<{ chain: string }>;
}) {
  const { chain: segment } = await params;
  if (chainFromSegment(segment)) notFound();
  const catalog = await loadCatalog();
  const collection = catalog.collections.find((item) => item.policyId === segment);
  if (!collection) notFound();
  redirect(collectionPath(segment, collection.chain));
}
