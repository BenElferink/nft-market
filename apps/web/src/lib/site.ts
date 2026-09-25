import type { Metadata } from "next";
import {
  APP_ORIGIN_FALLBACK,
  SITE_DESCRIPTION,
  SITE_HEADLINE,
  SITE_NAME,
} from "@aggro/types";

export function siteOrigin(): string {
  return (process.env.NEXT_PUBLIC_APP_URL ?? APP_ORIGIN_FALLBACK).replace(/\/$/, "");
}

export function siteUrl(path = "/"): string {
  const origin = siteOrigin();
  const suffix = path.startsWith("/") ? path : `/${path}`;
  return `${origin}${suffix === "/" ? "/" : suffix}`;
}

export function pageMetadata({
  title,
  description = SITE_DESCRIPTION,
  path,
  images,
}: {
  title?: string;
  description?: string;
  path?: string;
  images?: string[];
}): Metadata {
  const branded = title ? `${title} · ${SITE_NAME}` : `${SITE_NAME} · ${SITE_HEADLINE}`;
  const url = path ? siteUrl(path) : undefined;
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
