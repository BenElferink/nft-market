import { browserGatewayUrl } from "@/lib/ipfs-gateway";
import {
  aggroStockPath,
  parseIpfsReference,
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
      image.startsWith("/") ||
      parseIpfsReference(image))
  ) {
    return (parseIpfsReference(image) ? browserGatewayUrl(image) : rewriteMediaUrl(image)) || artPath(seed, kind);
  }
  return artPath(seed, kind);
}
