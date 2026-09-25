import { notFound, redirect } from "next/navigation";
import { catalogAsset, loadCatalog } from "@aggro/indexer";
import { assetPath } from "@aggro/types";

export default async function ItemRedirect({
  params,
  searchParams,
}: {
  params: Promise<{ unit: string }>;
  searchParams: Promise<{ migrate?: string }>;
}) {
  const { unit } = await params;
  const { migrate } = await searchParams;
  const catalog = await loadCatalog();
  const resolved = catalogAsset(catalog, unit);
  if (!resolved) notFound();
  redirect(assetPath(unit, resolved.listing.chain, { migrate }));
}
