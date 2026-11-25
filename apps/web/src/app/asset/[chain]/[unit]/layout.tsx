import type { ReactNode } from "react";
import { notFound } from "next/navigation";
import { requireUrlChain } from "@/lib/chain-route";
import { loadAssetPage } from "@/lib/catalog-loaders";
import { marketAssetRouteAvailable } from "@/lib/market-asset-route";

/**
 * Resolves the asset above the segment's loading boundary so an unknown unit is
 * a real HTTP 404 (see the collection layout). A load failure falls through to
 * the page, which renders its unavailable state.
 */
export default async function AssetLayout({
  children,
  params,
}: {
  children: ReactNode;
  params: Promise<{ chain: string; unit: string }>;
}) {
  const { chain: chainSegment, unit } = await params;
  const chain = requireUrlChain(chainSegment);
  const { catalog, resolved, story } = await loadAssetPage(unit, chain);
  if (!catalog.loadError && (!resolved || !marketAssetRouteAvailable(resolved.listing, catalog.offers, story.events))) notFound();
  return children;
}
