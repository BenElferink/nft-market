export const GUEST_SPECK_COUNT = 32;
export const GUEST_SPECK_MIN_PX = 10;
export const GUEST_SPECK_MAX_PX = 52;

export type GuestSpeck = {
  id: number;
  x: number;
  y: number;
  size: number;
  opacity: number;
  blur: number;
  duration: number;
  delay: number;
  dx: number;
  dy: number;
};

function seeded(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function lerp(min: number, max: number, t: number): number {
  return min + (max - min) * t;
}

/** Stable guest specks so SSR and hydration match. */
export function buildGuestSpecks(
  count = GUEST_SPECK_COUNT,
  seed = 0x61676772,
): GuestSpeck[] {
  const rand = seeded(seed);
  return Array.from({ length: count }, (_, id) => {
    const sizeT = rand() ** 1.6;
    const size = lerp(GUEST_SPECK_MIN_PX, GUEST_SPECK_MAX_PX, sizeT);
    const blur = lerp(18, 36, size / GUEST_SPECK_MAX_PX);
    return {
      id,
      x: lerp(-8, 92, rand()),
      y: lerp(-6, 96, rand()),
      size,
      opacity: lerp(0.06, 0.16, rand()),
      blur,
      duration: lerp(34, 58, rand()),
      delay: lerp(-40, 0, rand()),
      dx: lerp(-4.5, 4.5, rand()),
      dy: lerp(-3.5, 3.5, rand()),
    };
  });
}
