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
  const size = Math.min(width, height);
  const iconWidth = size * 0.42;
  const iconHeight = iconWidth * 0.82;
  const left = (width - iconWidth) / 2;
  const top = (height - iconHeight) / 2;
  const right = left + iconWidth;
  const bottom = top + iconHeight;
  const radius = iconWidth * 0.12;
  const fold = iconWidth * 0.2;
  const stroke = Math.max(2.25, size * 0.0075);
  const n = (value: number) => Number(value.toFixed(2));
  const cx = width / 2;
  const cy = height / 2;
  const washR = size * 0.3;
  // Closed paper silhouette with a dog-ear cut at the top-right.
  const paper = [
    `M${n(left + radius)} ${n(top)}`,
    `H${n(right - fold)}`,
    `L${n(right)} ${n(top + fold)}`,
    `V${n(bottom - radius)}`,
    `Q${n(right)} ${n(bottom)} ${n(right - radius)} ${n(bottom)}`,
    `H${n(left + radius)}`,
    `Q${n(left)} ${n(bottom)} ${n(left)} ${n(bottom - radius)}`,
    `V${n(top + radius)}`,
    `Q${n(left)} ${n(top)} ${n(left + radius)} ${n(top)}`,
    "Z",
  ].join("");
  const flap = [
    `M${n(right - fold)} ${n(top)}`,
    `L${n(right)} ${n(top + fold)}`,
    `L${n(right - fold)} ${n(top + fold)}`,
    "Z",
  ].join("");
  const groundY = bottom - iconHeight * 0.2;
  const mountains = [
    `M${n(left + iconWidth * 0.13)} ${n(groundY)}`,
    `L${n(left + iconWidth * 0.31)} ${n(top + iconHeight * 0.5)}`,
    `L${n(left + iconWidth * 0.45)} ${n(top + iconHeight * 0.64)}`,
    `L${n(left + iconWidth * 0.64)} ${n(top + iconHeight * 0.4)}`,
    `L${n(right - iconWidth * 0.13)} ${n(groundY)}`,
    "Z",
  ].join("");
  const sunCx = left + iconWidth * 0.33;
  const sunCy = top + iconHeight * 0.34;
  const sunR = iconWidth * 0.07;
  return `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${width} ${height}" width="${width}" height="${height}" role="img" aria-label="No image available">
  <circle cx="${n(cx)}" cy="${n(cy)}" r="${n(washR)}" fill="#727984" opacity="0.06" />
  <path d="${paper}" fill="#727984" opacity="0.08" />
  <path d="${flap}" fill="#727984" opacity="0.14" />
  <path d="${mountains}" fill="#727984" opacity="0.1" />
  <g fill="none" stroke="#727984" stroke-linecap="round" stroke-linejoin="round" stroke-width="${n(stroke)}" opacity="0.62">
    <path d="${paper}" />
    <path d="${flap}" />
    <path d="${mountains}" />
    <circle cx="${n(sunCx)}" cy="${n(sunCy)}" r="${n(sunR)}" />
  </g>
</svg>`;
}

export function renderArtSvg(_seed: string, kind: ArtKind = "token"): string {
  return renderStockArtSvg(kind);
}
