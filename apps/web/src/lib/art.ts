import { aggroStockPath, canonicalMediaRef, parseIpfsReference, rewriteMediaUrl, type StockArtKind } from "@aggro/types";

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

/**
 * True for any stored IPFS form: an ipfs:// reference, a bare CID or a gateway
 * URL. Browsers never fetch these directly; media loads by catalogue unit.
 */
export function isIpfsMedia(image: string): boolean {
  const raw = image.trim();
  return Boolean(raw) && (canonicalMediaRef(raw).startsWith("ipfs://") || parseIpfsReference(raw) !== null);
}

/**
 * Browser source for a media reference. IPFS media has no unit-less source and
 * yields stock art (callers with a catalogue unit use apiMediaUrl or apiFileUrl);
 * https, data: and root-relative URLs pass through and ar:// maps to Arweave.
 */
export function mediaSrc(
  image: string | undefined,
  seed: string,
  kind: ArtKind = "token",
): string {
  if (image && isGeneratedArt(image))
    return aggroStockPath(kindFromArtUrl(image, kind));
  if (!image || isIpfsMedia(image)) return artPath(seed, kind);
  const next = rewriteMediaUrl(image);
  if (/^https?:\/\//i.test(next) || next.startsWith("data:") || next.startsWith("/")) return next;
  return artPath(seed, kind);
}
