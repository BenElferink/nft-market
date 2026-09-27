import { aggroStockPath, rewriteMediaUrl, type StockArtKind } from "@aggro/types";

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

export function mediaSrc(image: string | undefined, seed: string, kind: ArtKind = "token"): string {
  if (image && isGeneratedArt(image)) return aggroStockPath(kindFromArtUrl(image, kind));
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

const BG = "#0d0a14";
const ACCENT = "#6d4aff";
const IVORY = "#f4f0ff";
const DEEP = "#45309e";
const GLOW = "#8b6dff";

function stockSize(kind: ArtKind): { width: number; height: number } {
  if (kind === "banner") return { width: 1600, height: 640 };
  if (kind === "logo") return { width: 512, height: 512 };
  return { width: 900, height: 900 };
}

function chainBlock(x: number, y: number, size: number, dim = 1): string {
  const r = (size * 0.2).toFixed(1);
  const d = size * 0.1;
  const tickW = size * 0.58;
  const tickH = Math.max(2.5, size * 0.075);
  const left = x + size * 0.2;
  return `
    <rect x="${(x + d).toFixed(1)}" y="${(y + d).toFixed(1)}" width="${size}" height="${size}" rx="${r}" fill="${DEEP}" fill-opacity="${(0.7 * dim).toFixed(2)}" />
    <rect x="${x.toFixed(1)}" y="${y.toFixed(1)}" width="${size}" height="${size}" rx="${r}" fill="${ACCENT}" fill-opacity="${(0.98 * dim).toFixed(2)}" stroke="${IVORY}" stroke-opacity="${(0.22 * dim).toFixed(2)}" stroke-width="${Math.max(1.5, size * 0.03).toFixed(1)}" />
    <rect x="${left.toFixed(1)}" y="${(y + size * 0.28).toFixed(1)}" width="${tickW.toFixed(1)}" height="${tickH.toFixed(1)}" rx="1.5" fill="${IVORY}" fill-opacity="${(0.55 * dim).toFixed(2)}" />
    <rect x="${left.toFixed(1)}" y="${(y + size * 0.46).toFixed(1)}" width="${(tickW * 0.62).toFixed(1)}" height="${tickH.toFixed(1)}" rx="1.5" fill="${IVORY}" fill-opacity="${(0.32 * dim).toFixed(2)}" />
    <rect x="${left.toFixed(1)}" y="${(y + size * 0.64).toFixed(1)}" width="${(tickW * 0.84).toFixed(1)}" height="${tickH.toFixed(1)}" rx="1.5" fill="${IVORY}" fill-opacity="${(0.24 * dim).toFixed(2)}" />`;
}

function chainLink(
  x1: number,
  y1: number,
  x2: number,
  y2: number,
  width: number,
  dim = 1,
): string {
  return `
    <line x1="${x1.toFixed(1)}" y1="${y1.toFixed(1)}" x2="${x2.toFixed(1)}" y2="${y2.toFixed(1)}" stroke="${GLOW}" stroke-width="${width}" stroke-linecap="round" stroke-opacity="${(0.98 * dim).toFixed(2)}" />
    <line x1="${x1.toFixed(1)}" y1="${y1.toFixed(1)}" x2="${x2.toFixed(1)}" y2="${y2.toFixed(1)}" stroke="${IVORY}" stroke-width="${(width * 0.38).toFixed(1)}" stroke-linecap="round" stroke-opacity="${(0.55 * dim).toFixed(2)}" />`;
}

function blockchain(kind: ArtKind, width: number, height: number): string {
  const count = kind === "banner" ? 8 : kind === "logo" ? 4 : 6;
  const size = Math.min(width, height) * (kind === "banner" ? 0.22 : 0.16);
  const dx = size * (kind === "banner" ? 1.05 : 0.78);
  const dy = size * (kind === "banner" ? 0.18 : 0.46);
  const x0 = width * (kind === "banner" ? 0.08 : 0.16);
  const y0 = height * (kind === "banner" ? 0.42 : 0.58);
  const parts: string[] = [];
  const centers: { x: number; y: number }[] = [];
  for (let i = 0; i < count; i += 1) {
    const x = x0 + i * dx;
    const y = y0 - i * dy;
    centers.push({ x: x + size / 2, y: y + size / 2 });
    parts.push(chainBlock(x, y, size, 0.88 + i * 0.02));
  }
  const links = centers
    .slice(0, -1)
    .map((from, i) => {
      const to = centers[i + 1]!;
      return chainLink(from.x, from.y, to.x, to.y, size * 0.28, 0.88 + i * 0.02);
    })
    .join("");
  const ghost = centers
    .map((c, i) => {
      const s = size * 0.42;
      const x = c.x + size * 1.15;
      const y = c.y + size * 0.55;
      if (i % 2 === 1) return "";
      return chainBlock(x - s / 2, y - s / 2, s, 0.2);
    })
    .join("");
  return `${ghost}${links}${parts.join("")}`;
}

function renderStockArtSvg(kind: ArtKind): string {
  const { width, height } = stockSize(kind);
  const word = kind === "banner" ? 28 : kind === "logo" ? 20 : 24;
  return `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${width} ${height}" width="${width}" height="${height}" role="img">
  <defs>
    <radialGradient id="g" cx="38%" cy="28%">
      <stop offset="0%" stop-color="${GLOW}" stop-opacity="0.88" />
      <stop offset="46%" stop-color="${DEEP}" stop-opacity="0.96" />
      <stop offset="100%" stop-color="${BG}" />
    </radialGradient>
    <filter id="grain">
      <feTurbulence type="fractalNoise" baseFrequency="0.85" numOctaves="2" seed="7" />
      <feColorMatrix type="saturate" values="0" />
      <feComponentTransfer>
        <feFuncA type="table" tableValues="0 0.18 0 0.12" />
      </feComponentTransfer>
    </filter>
  </defs>
  <rect width="100%" height="100%" fill="url(#g)" />
  <ellipse cx="${width * 0.62}" cy="${height * 0.38}" rx="${width * 0.42}" ry="${height * 0.34}" fill="${ACCENT}" fill-opacity="0.14" />
  ${blockchain(kind, width, height)}
  <rect width="100%" height="100%" filter="url(#grain)" opacity="0.32" />
  <text x="${width * 0.07}" y="${height * 0.93}" fill="${IVORY}" fill-opacity="0.7" font-family="ui-sans-serif, system-ui, sans-serif" font-size="${word}" letter-spacing="0.28em">AGGRO</text>
</svg>`;
}

export function renderArtSvg(_seed: string, kind: ArtKind = "token"): string {
  return renderStockArtSvg(kind);
}
