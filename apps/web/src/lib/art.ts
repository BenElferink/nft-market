import { collectionStockPath, rewriteMediaUrl } from "@aggro/types";

export type ArtKind = "token" | "banner" | "logo";

export function fnv1a(input: string): number {
  let hash = 2166136261;
  for (let i = 0; i < input.length; i += 1) {
    hash ^= input.charCodeAt(i);
    hash = Math.imul(hash, 16777619);
  }
  return hash >>> 0;
}

const TOKEN_PALETTES = [
  ["#0d0a14", "#8b6dff", "#f4f0ff", "#2a2048", "#5ce1ff"],
  ["#0a1014", "#22d3ee", "#eef8fb", "#123038", "#a78bff"],
  ["#140a10", "#fb7185", "#fff1f3", "#3a1824", "#c4b5fd"],
  ["#0b0e14", "#38bdf8", "#eef4ff", "#122038", "#818cf8"],
  ["#100c16", "#c084fc", "#f6f0ff", "#2c1848", "#67e8f9"],
  ["#0e0c12", "#f43f5e", "#fff5f5", "#2c1420", "#a78bfa"],
];

function pick<T>(items: T[], n: number): T {
  return items[n % items.length]!;
}

function byte(hash: number, shift: number): number {
  return (hash >>> shift) & 255;
}

export function artPath(seed: string, kind: ArtKind = "token"): string {
  if (kind === "logo" || kind === "banner") return collectionStockPath(kind);
  return `/api/art/${encodeURIComponent(seed)}?kind=${kind}`;
}

export function mediaSrc(image: string | undefined, seed: string, kind: ArtKind = "token"): string {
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

/** One locked purple Aggro placeholder for collection logo and banner. */
function renderStockArtSvg(kind: "logo" | "banner"): string {
  const bg = "#0d0a14";
  const accent = "#6d4aff";
  const ivory = "#f4f0ff";
  const deep = "#45309e";
  const glow = "#8b6dff";
  const width = kind === "banner" ? 1600 : 512;
  const height = kind === "banner" ? 640 : 512;
  const cx = width * 0.42;
  const cy = height * 0.46;
  const r1 = Math.min(width, height) * 0.38;
  const r2 = r1 * 0.58;
  const ringPaths = Array.from({ length: 4 }, (_, i) => {
    const rr = r1 * (0.38 + i * 0.16);
    const op = (0.14 + i * 0.05).toFixed(2);
    return `<circle cx="${cx.toFixed(1)}" cy="${cy.toFixed(1)}" r="${rr.toFixed(1)}" fill="none" stroke="${ivory}" stroke-opacity="${op}" stroke-width="${3 + i}" />`;
  }).join("");

  return `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${width} ${height}" width="${width}" height="${height}" role="img">
  <defs>
    <radialGradient id="g" cx="35%" cy="30%">
      <stop offset="0%" stop-color="${glow}" stop-opacity="0.9" />
      <stop offset="42%" stop-color="${deep}" stop-opacity="0.95" />
      <stop offset="100%" stop-color="${bg}" />
    </radialGradient>
    <linearGradient id="slash" x1="0" y1="1" x2="1" y2="0">
      <stop offset="0%" stop-color="${accent}" stop-opacity="0" />
      <stop offset="50%" stop-color="${accent}" stop-opacity="0.95" />
      <stop offset="100%" stop-color="${ivory}" stop-opacity="0.2" />
    </linearGradient>
    <filter id="grain">
      <feTurbulence type="fractalNoise" baseFrequency="0.85" numOctaves="2" seed="7" />
      <feColorMatrix type="saturate" values="0" />
      <feComponentTransfer>
        <feFuncA type="table" tableValues="0 0.18 0 0.12" />
      </feComponentTransfer>
    </filter>
  </defs>
  <rect width="100%" height="100%" fill="url(#g)" />
  <ellipse cx="${(cx + r1 * 0.35).toFixed(1)}" cy="${(cy - r1 * 0.18).toFixed(1)}" rx="${(r1 * 1.1).toFixed(1)}" ry="${(r2 * 1.35).toFixed(1)}" fill="${accent}" fill-opacity="0.16" />
  <circle cx="${cx.toFixed(1)}" cy="${cy.toFixed(1)}" r="${r1.toFixed(1)}" fill="${deep}" fill-opacity="0.55" />
  ${ringPaths}
  <path d="M ${width * 0.08} ${height * 0.82} L ${width * 0.92} ${height * 0.18}" stroke="url(#slash)" stroke-width="${kind === "banner" ? 28 : 18}" stroke-linecap="round" />
  <rect width="100%" height="100%" filter="url(#grain)" opacity="0.35" />
  <text x="${width * 0.07}" y="${height * 0.93}" fill="${ivory}" fill-opacity="0.7" font-family="ui-sans-serif, system-ui, sans-serif" font-size="${kind === "banner" ? 28 : 22}" letter-spacing="0.28em">AGGRO</text>
</svg>`;
}

export function renderArtSvg(seed: string, kind: ArtKind = "token"): string {
  if (kind === "logo" || kind === "banner") return renderStockArtSvg(kind);
  const hash = fnv1a(seed);
  const palette = pick(TOKEN_PALETTES, hash);
  const [bg, accent, ivory, deep, glow] = palette;
  const width = 900;
  const height = 900;
  const cx = width * (0.32 + (byte(hash, 8) / 255) * 0.36);
  const cy = height * (0.28 + (byte(hash, 16) / 255) * 0.4);
  const r1 = Math.min(width, height) * (0.28 + (byte(hash, 24) / 255) * 0.22);
  const r2 = r1 * (0.45 + (byte(hash, 4) / 255) * 0.3);
  const rot = byte(hash, 12) % 360;
  const rings = 3 + (hash % 4);
  const label = seed.replace(/[^a-zA-Z0-9]/g, "").slice(-8).toUpperCase() || "AGGRO";
  const safeLabel = label.slice(0, 10);

  const ringPaths = Array.from({ length: rings }, (_, i) => {
    const rr = r1 * (0.35 + i * 0.18);
    const op = (0.12 + i * 0.06).toFixed(2);
    return `<circle cx="${cx.toFixed(1)}" cy="${cy.toFixed(1)}" r="${rr.toFixed(1)}" fill="none" stroke="${ivory}" stroke-opacity="${op}" stroke-width="${3 + i}" />`;
  }).join("");

  const shards = Array.from({ length: 5 }, (_, i) => {
    const a = ((hash >> (i * 3)) % 360) * (Math.PI / 180);
    const x = cx + Math.cos(a) * r1 * 0.9;
    const y = cy + Math.sin(a) * r1 * 0.7;
    const s = 18 + ((hash >> i) % 40);
    return `<rect x="${(x - s / 2).toFixed(1)}" y="${(y - s / 2).toFixed(1)}" width="${s}" height="${s * 0.38}" rx="2" fill="${i % 2 ? accent : glow}" fill-opacity="0.85" transform="rotate(${(rot + i * 18) % 360} ${x.toFixed(1)} ${y.toFixed(1)})" />`;
  }).join("");

  return `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${width} ${height}" width="${width}" height="${height}" role="img">
  <defs>
    <radialGradient id="g" cx="35%" cy="30%">
      <stop offset="0%" stop-color="${glow}" stop-opacity="0.9" />
      <stop offset="42%" stop-color="${deep}" stop-opacity="0.95" />
      <stop offset="100%" stop-color="${bg}" />
    </radialGradient>
    <linearGradient id="slash" x1="0" y1="1" x2="1" y2="0">
      <stop offset="0%" stop-color="${accent}" stop-opacity="0" />
      <stop offset="50%" stop-color="${accent}" stop-opacity="0.95" />
      <stop offset="100%" stop-color="${ivory}" stop-opacity="0.2" />
    </linearGradient>
    <filter id="grain">
      <feTurbulence type="fractalNoise" baseFrequency="0.85" numOctaves="2" seed="${hash % 99}" />
      <feColorMatrix type="saturate" values="0" />
      <feComponentTransfer>
        <feFuncA type="table" tableValues="0 0.18 0 0.12" />
      </feComponentTransfer>
    </filter>
  </defs>
  <rect width="100%" height="100%" fill="url(#g)" />
  <ellipse cx="${(cx + r1 * 0.4).toFixed(1)}" cy="${(cy - r1 * 0.2).toFixed(1)}" rx="${(r1 * 1.15).toFixed(1)}" ry="${(r2 * 1.4).toFixed(1)}" fill="${accent}" fill-opacity="0.16" />
  <circle cx="${cx.toFixed(1)}" cy="${cy.toFixed(1)}" r="${r1.toFixed(1)}" fill="${deep}" fill-opacity="0.55" />
  ${ringPaths}
  <path d="M ${width * 0.08} ${height * 0.82} L ${width * 0.92} ${height * 0.18}" stroke="url(#slash)" stroke-width="18" stroke-linecap="round" />
  ${shards}
  <rect width="100%" height="100%" filter="url(#grain)" opacity="0.35" />
  <text x="${width * 0.07}" y="${height * 0.93}" fill="${ivory}" fill-opacity="0.7" font-family="ui-sans-serif, system-ui, sans-serif" font-size="22" letter-spacing="0.28em">${safeLabel}</text>
</svg>`;
}
