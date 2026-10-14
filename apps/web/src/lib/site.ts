import type { Metadata } from "next";
import { SITE_DESCRIPTION, SITE_HEADLINE, SITE_NAME } from "@aggro/types";

/** Trusted canonical origin is versioned; request hosts cannot change SEO links. */
export const STOREFRONT_ORIGIN = "https://aggro.pro";
export async function siteOrigin(): Promise<string> { return STOREFRONT_ORIGIN; }

export function pathOnOrigin(origin: string, path = "/"): string {
  const suffix = path.startsWith("/") ? path : `/${path}`;
  return `${origin}${suffix === "/" ? "/" : suffix}`;
}

export async function siteUrl(path = "/"): Promise<string> {
  return pathOnOrigin(await siteOrigin(), path);
}

export async function pageMetadata({
  title,
  description = SITE_DESCRIPTION,
  path,
  images,
}: {
  title?: string;
  description?: string;
  path?: string;
  images?: string[];
}): Promise<Metadata> {
  const branded = title
    ? `${title} • ${SITE_NAME}`
    : `${SITE_NAME} • ${SITE_HEADLINE}`;
  const url = path ? await siteUrl(path) : undefined;
  const ogImages = images?.map((image) => ({ url: image }));
  return {
    title,
    description,
    alternates: url ? { canonical: url } : undefined,
    openGraph: {
      title: branded,
      description,
      url,
      siteName: SITE_NAME,
      type: "website",
      locale: "en_US",
      images: ogImages,
    },
    twitter: {
      card: "summary_large_image",
      title: branded,
      description,
      images,
    },
  };
}
