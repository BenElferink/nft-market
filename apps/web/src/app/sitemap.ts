import type { MetadataRoute } from "next";
import { loadCollections, loadRecentListings } from "@/lib/catalog-loaders";
import { assetPath, collectionPath } from "@aggro/types";
import { pathOnOrigin, siteOrigin } from "@/lib/site";
import { listingsForSitemap } from "@/lib/catalog-shell";

export const dynamic = "force-dynamic";

export default async function sitemap(): Promise<MetadataRoute.Sitemap> {
  const [collections, listings] = await Promise.all([loadCollections(500).catch(() => []), loadRecentListings(500).catch(() => [])]);
  const origin = await siteOrigin();
  const now = new Date();
  return [
    { url: pathOnOrigin(origin, "/"), lastModified: now, changeFrequency: "hourly", priority: 1 },
    { url: pathOnOrigin(origin, "/collections"), lastModified: now, changeFrequency: "hourly", priority: 0.8 },
    ...collections.map((collection) => ({
      url: pathOnOrigin(origin, collectionPath(collection.policyId, collection.chain)),
      lastModified: now,
      changeFrequency: "hourly" as const,
      priority: 0.7,
    })),
    ...listingsForSitemap(listings).map((listing) => ({
      url: pathOnOrigin(origin, assetPath(listing.asset.unit, listing.chain)),
      lastModified: now,
      changeFrequency: "hourly" as const,
      priority: 0.6,
    })),
  ];
}
