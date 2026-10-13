import { notFound, redirect } from "next/navigation";
import { loadCollectionByPolicy } from "@/lib/catalog-loaders";
import { chainFromSegment, collectionPath } from "@aggro/types";

export const metadata = {
  robots: { index: false, follow: false },
};

export default async function CollectionSettingsOrLegacy({
  params,
}: {
  params: Promise<{ chain: string }>;
}) {
  const { chain: segment } = await params;
  if (chainFromSegment(segment)) notFound();
  const collection = await loadCollectionByPolicy(segment);
  if (!collection) notFound();
  redirect(collectionPath(segment, collection.chain));
}
