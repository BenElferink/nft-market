/** Decorative invented fragments only: never hashes of wallet, chain, or user data. */
export type Glyph = { x: number; y: number; size: number; kind: number; alpha: number };
export type Wave = { x: number; y: number; born: number };
export type Response = { x: number; y: number; strength: number };
export const WAVE_LIFETIME = 1900;
export const MAX_WAVES = 4;
export const GLYPH_TILE = 160;
export const GLYPH_HEIGHT = 32;
export const ATLAS_COLUMNS = 8;
export const TOKEN_COUNT = 64;

export function seeded(index: number, salt = 0) {
  const value = Math.sin(index * 127.1 + salt * 311.7) * 43758.5453;
  return value - Math.floor(value);
}
export function hashFragment(index: number) {
  const length = 4 + Math.floor(seeded(index, 4) * 4);
  let text = index % 4 === 0 ? "0x" : "";
  for (let i = 0; i < length; i++) text += "0123456789abcdef"[Math.floor(seeded(index * 9 + i, 2) * 16)];
  return text;
}
export function canvasScale(width: number, height: number, dpr: number) {
  return Math.min(dpr || 1, 1.5, Math.sqrt(3_000_000 / Math.max(1, width * height)));
}
export function createGlyphs(width: number, height: number): Glyph[] {
  const glyphs: Glyph[] = [];
  const scale = Math.max(1, Math.sqrt(width * height / 3_500_000));
  const gapX = 116 * scale, gapY = 73 * scale;
  for (let row = 0; row * gapY < height && glyphs.length < 640; row++) {
    for (let column = 0; column * gapX < width && glyphs.length < 640; column++) {
      const id = row * 4099 + column;
      if (seeded(id, 5) < 0.17) continue;
      glyphs.push({
        x: column * gapX + seeded(id, 1) * gapX * 0.88,
        y: row * gapY + seeded(id, 2) * gapY * 0.88,
        size: 10 + seeded(id, 3) * 3,
        kind: Math.floor(seeded(id, 4) * TOKEN_COUNT),
        alpha: 0.19 + seeded(id, 6) * 0.09,
      });
    }
  }
  return glyphs;
}
export function mutateFragments(glyphs: Glyph[], tick: number) {
  const count = Math.min(6, Math.max(1, Math.ceil(glyphs.length * 0.025)));
  if (!glyphs.length) return;
  const start = Math.floor(seeded(tick, 9) * glyphs.length);
  for (let i = 0; i < count; i++) {
    const glyph = glyphs[(start + i * 17) % glyphs.length];
    glyph.kind = (glyph.kind + 1 + Math.floor(seeded(tick + i, 10) * (TOKEN_COUNT - 1))) % TOKEN_COUNT;
  }
}
export function addWave(waves: Wave[], wave: Wave) {
  return [...waves.slice(-(MAX_WAVES - 1)), wave];
}
/** A softly asymmetric water front: ellipse plus stable angular harmonics. */
export function waveResponse(glyph: Pick<Glyph, "x" | "y">, waves: Wave[], now: number): Response {
  const response = { x: 0, y: 0, strength: 0 };
  for (const wave of waves) {
    const age = Math.max(0, now - wave.born) / WAVE_LIFETIME;
    if (age >= 1) continue;
    const dx = glyph.x - wave.x, dy = glyph.y - wave.y;
    const angle = Math.atan2(dy, dx);
    const phase = seeded(wave.x + wave.y, 7) * Math.PI * 2;
    const distance = Math.hypot(dx * 0.93, dy * 1.08);
    const radius = age * 650 * (1 + 0.065 * Math.sin(angle * 3 + phase) + 0.035 * Math.cos(angle * 5 - phase));
    const offset = (distance - radius) / 58;
    const band = Math.exp(-offset * offset * 0.5);
    const envelope = Math.sin(Math.PI * age) * Math.exp(-age * 1.4);
    // Smooth attack, then a long decay; no sharp edges or random frame noise.
    const strength = band * (1 - Math.exp(-age * 18)) * (1 - age) ** 1.2;
    const push = band * Math.sin(offset * 1.2) * 13 * (1 - age) + band * envelope * 2;
    response.x += Math.cos(angle) * push;
    response.y += Math.sin(angle) * push;
    response.strength = Math.max(response.strength, strength);
  }
  return response;
}
export function dampResponse(current: Response, target: Response, delta: number): Response {
  const mix = 1 - Math.exp(-Math.min(64, Math.max(0, delta)) / 85);
  return { x: current.x + (target.x - current.x) * mix, y: current.y + (target.y - current.y) * mix,
    strength: current.strength + (target.strength - current.strength) * mix };
}
/** Text rasterization is cached; the interaction loop only blits fixed atlas cells. */
export function createGlyphAtlas(ink: string) {
  const atlas = document.createElement("canvas");
  atlas.width = GLYPH_TILE * ATLAS_COLUMNS;
  atlas.height = GLYPH_HEIGHT * Math.ceil(TOKEN_COUNT / ATLAS_COLUMNS);
  const context = atlas.getContext("2d");
  if (!context) return null;
  context.fillStyle = ink;
  context.font = "22px ui-monospace, SFMono-Regular, Menlo, monospace";
  context.textBaseline = "middle";
  for (let index = 0; index < TOKEN_COUNT; index++) {
    context.fillText(hashFragment(index), index % ATLAS_COLUMNS * GLYPH_TILE + 2,
      Math.floor(index / ATLAS_COLUMNS) * GLYPH_HEIGHT + GLYPH_HEIGHT / 2);
  }
  return atlas;
}
