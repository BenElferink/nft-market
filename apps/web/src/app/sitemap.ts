import type { MetadataRoute } from "next";
import { loadCatalog } from "@aggro/indexer";
import { assetPath, collectionPath } from "@aggro/types";
import { siteUrl } from "@/lib/site";

export const dynamic = "force-dynamic";

export default async function sitemap(): Promise<MetadataRoute.Sitemap> {
  const catalog = await loadCatalog();
  const now = new Date();
  return [
    { url: siteUrl("/"), lastModified: now, changeFrequency: "hourly", priority: 1 },
    { url: siteUrl("/collections"), lastModified: now, changeFrequency: "hourly", priority: 0.8 },
    ...catalog.collections.map((collection) => ({
      url: siteUrl(collectionPath(collection.policyId, collection.chain)),
      lastModified: now,
      changeFrequency: "hourly" as const,
      priority: 0.7,
    })),
    ...catalog.listings.map((listing) => ({
      url: siteUrl(assetPath(listing.asset.unit, listing.chain)),
      lastModified: now,
      changeFrequency: "hourly" as const,
      priority: 0.6,
    })),
  ];
}
