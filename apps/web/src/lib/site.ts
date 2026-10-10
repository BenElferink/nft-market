import type { Metadata } from "next";
import { headers } from "next/headers";
import { SITE_DESCRIPTION, SITE_HEADLINE, SITE_NAME } from "@aggro/types";

function trimSlash(value: string): string {
  return value.replace(/\/$/, "");
}

function originFromHost(host: string, proto: string): string {
  const hostname = host.split(",")[0]!.trim();
  const protocol = proto.split(",")[0]!.trim();
  return trimSlash(`${protocol}://${hostname}`);
}

function hostOf(value: string | null | undefined): string | null {
  const raw = value?.trim();
  if (!raw) return null;
  try {
    const withProto = raw.includes("://") ? raw : `https://${raw}`;
    return new URL(withProto).host.toLowerCase();
  } catch {
    return null;
  }
}

function configuredOrigin(value: string | null | undefined): string | null {
  const raw = value?.trim();
  if (!raw) return null;
  const withProto = raw.startsWith("http://") || raw.startsWith("https://") ? raw : `https://${raw}`;
  try {
    return trimSlash(new URL(withProto).origin);
  } catch {
    return null;
  }
}

export function resolveSiteOrigin(input: {
  host?: string | null;
  proto?: string | null;
  configured?: string | null;
  vercelUrl?: string | null;
  productionUrl?: string | null;
}): string {
  const configured = configuredOrigin(input.configured);
  if (configured) return configured;
  const allowed = new Set<string>(["localhost:3000", "127.0.0.1:3000", "localhost", "127.0.0.1"]);
  for (const candidate of [input.vercelUrl, input.productionUrl]) {
    const host = hostOf(candidate);
    if (host) allowed.add(host);
  }
  const host = input.host?.split(",")[0]?.trim().toLowerCase();
  if (host && allowed.has(host)) {
    const proto =
      input.proto?.split(",")[0]?.trim() ||
      (host.startsWith("localhost") || host.startsWith("127.0.0.1") ? "http" : "https");
    return originFromHost(host, proto);
  }
  const vercel = configuredOrigin(input.vercelUrl);
  if (vercel) return vercel;
  return "http://localhost:3000";
}

/**
 * Canonical origin for metadata. A configured site URL wins.
 * Request hosts are used only when they match that URL, this Vercel deployment, or localhost.
 */
export async function siteOrigin(): Promise<string> {
  if (typeof window !== "undefined") {
    return trimSlash(window.location.origin);
  }
  let host: string | null = null;
  let proto: string | null = null;
  try {
    const h = await headers();
    host = h.get("x-forwarded-host") ?? h.get("host");
    proto = h.get("x-forwarded-proto");
  } catch {
    // Tests, `next build`, or any call outside a request.
  }
  return resolveSiteOrigin({
    host,
    proto,
    configured: process.env.NEXT_PUBLIC_SITE_URL,
    vercelUrl: process.env.VERCEL_URL,
    productionUrl: process.env.VERCEL_PROJECT_PRODUCTION_URL,
  });
}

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
