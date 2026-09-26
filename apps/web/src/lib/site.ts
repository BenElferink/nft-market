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

function vercelDeploymentOrigin(): string {
  const url = process.env.VERCEL_URL?.trim();
  if (!url) return "http://localhost:3000";
  return url.startsWith("http://") || url.startsWith("https://")
    ? trimSlash(url)
    : `https://${url}`;
}

/**
 * Same value as `window.location.origin`.
 * On the server: `Host` / `x-forwarded-*`, then this Vercel deployment, then localhost.
 */
export async function siteOrigin(): Promise<string> {
  if (typeof window !== "undefined") {
    return trimSlash(window.location.origin);
  }
  try {
    const h = await headers();
    const host = h.get("x-forwarded-host") ?? h.get("host");
    if (host) {
      const proto =
        h.get("x-forwarded-proto") ??
        (host.includes("localhost") || host.startsWith("127.0.0.1")
          ? "http"
          : "https");
      return originFromHost(host, proto);
    }
  } catch {
    // Tests, `next build`, or any call outside a request.
  }
  return vercelDeploymentOrigin();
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
    ? `${title} · ${SITE_NAME}`
    : `${SITE_NAME} · ${SITE_HEADLINE}`;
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
