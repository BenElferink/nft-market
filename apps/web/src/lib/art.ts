import {
  aggroStockPath,
  rewriteMediaUrl,
  type StockArtKind,
} from "@aggro/types";

export type ArtKind = StockArtKind;

export function artPath(_seed: string, kind: ArtKind = "token"): string {
  return aggroStockPath(kind);
}

function isGeneratedArt(image: string): boolean {
  return image.startsWith("/api/art/");
}

function kindFromArtUrl(image: string, fallback: ArtKind): ArtKind {
  try {
    const kind = new URL(image, "http://aggro.local").searchParams.get("kind");
    if (kind === "banner" || kind === "logo" || kind === "token") return kind;
  } catch {
    /* keep fallback */
  }
  return fallback;
}

export function mediaSrc(
  image: string | undefined,
  seed: string,
  kind: ArtKind = "token",
): string {
  if (image && isGeneratedArt(image))
    return aggroStockPath(kindFromArtUrl(image, kind));
  if (
    image &&
    (image.startsWith("http") ||
      image.startsWith("ipfs:") ||
      image.startsWith("data:") ||
      image.startsWith("/"))
  ) {
    return rewriteMediaUrl(image);
  }
  return artPath(seed, kind);
}

export function thumbnailSrc(src: string, width = 512): string {
  try {
    const url = new URL(src);
    if (url.protocol === "https:" && url.hostname === "gateway.pinata.cloud" && url.pathname.startsWith("/ipfs/")) {
      return `/_next/image?url=${encodeURIComponent(src)}&w=${width}&q=75`;
    }
  } catch { /* Local stock art is already small. */ }
  return src;
}
