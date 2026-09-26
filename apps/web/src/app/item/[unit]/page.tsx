import { notFound, redirect } from "next/navigation";
import { loadAssetPage } from "@aggro/indexer";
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
  const { resolved } = await loadAssetPage(unit);
  if (!resolved) notFound();
  redirect(assetPath(unit, resolved.listing.chain, { migrate }));
}
