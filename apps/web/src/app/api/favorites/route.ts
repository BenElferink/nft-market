import { NextResponse } from "next/server";
import { dedupeFavorites, loadCollectionsByPolicyIds, loadFavoriteAssets, type FavoriteRef } from "@aggro/indexer";
import { parseChainParam } from "@aggro/types";

export const runtime = "nodejs";

export async function POST(req: Request) {
  const body = (await req.json().catch(() => null)) as { assets?: unknown } | null;
  const assets: FavoriteRef[] = [];
  if (Array.isArray(body?.assets)) {
    for (const row of body.assets) {
      if (!row || typeof row !== "object") continue;
      const record = row as { chain?: unknown; unit?: unknown };
      const chain = typeof record.chain === "string" ? parseChainParam(record.chain) : undefined;
      const unit = typeof record.unit === "string" ? record.unit : "";
      if (!chain || !unit) continue;
      assets.push({ chain, unit });
    }
  }
  const refs = dedupeFavorites(assets);
  const listings = await loadFavoriteAssets(refs);
  const collections = await loadCollectionsByPolicyIds(
    listings.map((listing) => listing.collectionPolicyId),
  );
  return NextResponse.json({ listings, collections });
}
