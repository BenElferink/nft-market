import { notFound, redirect } from "next/navigation";
import { catalogAsset, loadCatalog } from "@aggro/indexer";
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
  const catalog = await loadCatalog();
  const resolved = catalogAsset(catalog, segment);
  if (!resolved) notFound();
  redirect(assetPath(segment, resolved.listing.chain, { migrate }));
}
