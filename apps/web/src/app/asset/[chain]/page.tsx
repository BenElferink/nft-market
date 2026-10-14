import { notFound, redirect } from "next/navigation";
import { loadAssetPage } from "@/lib/catalog-loaders";
import { assetPath, chainFromSegment } from "@aggro/types";

export default async function AssetChainOrLegacy({
  params,
  searchParams,
}: {
  params: Promise<{ chain: string }>;
  searchParams: Promise<{ migrate?: string }>;
}) {
  const { chain: segment } = await params;
  const { migrate } = await searchParams;
  if (chainFromSegment(segment)) notFound();
  const { resolved } = await loadAssetPage(segment);
  if (!resolved) notFound();
  redirect(assetPath(segment, resolved.listing.chain, { migrate }));
}
