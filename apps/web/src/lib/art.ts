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

function stockSize(kind: ArtKind): { width: number; height: number } {
  if (kind === "banner") return { width: 1600, height: 640 };
  if (kind === "logo") return { width: 512, height: 512 };
  return { width: 900, height: 900 };
}

function renderStockArtSvg(kind: ArtKind): string {
  const { width, height } = stockSize(kind);
  const iconWidth = Math.min(width, height) * 0.38;
  const iconHeight = iconWidth * 0.78;
  const x = (width - iconWidth) / 2;
  const y = (height - iconHeight) / 2;
  const stroke = Math.max(2, Math.min(width, height) * 0.008);
  return `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${width} ${height}" width="${width}" height="${height}" role="img" aria-label="No image available">
  <g fill="none" stroke="#727984" stroke-linecap="round" stroke-linejoin="round" stroke-width="${stroke}" opacity="0.58">
    <path d="M${x + iconWidth * 0.76} ${y + iconHeight * 0.08}H${x + iconWidth * 0.18}Q${x + iconWidth * 0.08} ${y + iconHeight * 0.08} ${x + iconWidth * 0.08} ${y + iconHeight * 0.18}V${y + iconHeight * 0.82}Q${x + iconWidth * 0.08} ${y + iconHeight * 0.92} ${x + iconWidth * 0.18} ${y + iconHeight * 0.92}H${x + iconWidth * 0.82}Q${x + iconWidth * 0.92} ${y + iconHeight * 0.92} ${x + iconWidth * 0.92} ${y + iconHeight * 0.82}V${y + iconHeight * 0.32}" />
    <path d="m${x + iconWidth * 0.76} ${y + iconHeight * 0.08} ${iconWidth * 0.09} ${iconHeight * 0.09} -${iconWidth * 0.08} ${iconHeight * 0.08} ${iconWidth * 0.08} ${iconHeight * 0.08}" />
    <path d="m${x + iconWidth * 0.13} ${y + iconHeight * 0.7} ${iconWidth * 0.25} -${iconHeight * 0.27} ${iconWidth * 0.16} ${iconHeight * 0.16} ${iconWidth * 0.1} -${iconHeight * 0.1}" />
    <path d="m${x + iconWidth * 0.44} ${y + iconHeight * 0.59} ${iconWidth * 0.12} -${iconHeight * 0.13} ${iconWidth * 0.12} ${iconHeight * 0.12}" />
    <circle cx="${x + iconWidth * 0.35}" cy="${y + iconHeight * 0.3}" r="${iconWidth * 0.065}" />
  </g>
</svg>`;
}

export function renderArtSvg(_seed: string, kind: ArtKind = "token"): string {
  return renderStockArtSvg(kind);
}
