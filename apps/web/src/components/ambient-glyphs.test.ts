import { describe, expect, it } from "vitest";
import { addWave, canvasScale, createGlyphs, dampResponse, hashFragment, mutateFragments, reelFrame, FRAGMENT_TRANSITION_LIFETIME, REEL_DURATION, REEL_STAGGER, MAX_WAVES, TOKEN_COUNT, GLYPH_REST_ALPHA, GLYPH_REST_ALPHA_SPREAD, waveResponse, WAVE_LIFETIME } from "./ambient-glyphs";

describe("decorative hash geometry and bounds", () => {
  it("uses short deterministic hex fiction and a scattered seeded layout", () => {
    const glyphs = createGlyphs(1440, 900);
    expect(glyphs).toEqual(createGlyphs(1440, 900));
    expect(new Set(glyphs.map(glyph => glyph.kind)).size).toBeGreaterThan(30);
    for (let index = 0; index < TOKEN_COUNT; index++) expect(hashFragment(index)).toMatch(/^(0x)?[a-f0-9]{4,7}$/);
    expect(new Set(glyphs.map(glyph => Math.round(glyph.y % 73)) ).size).toBeGreaterThan(20);
    expect(glyphs.every(glyph => glyph.alpha >= GLYPH_REST_ALPHA && glyph.alpha <= GLYPH_REST_ALPHA + GLYPH_REST_ALPHA_SPREAD)).toBe(true);
    expect(createGlyphs(10000, 10000).length).toBeLessThanOrEqual(640);
  });
  it("changes only a sparse bounded subset and preserves fragment geometry", () => {
    const glyphs = createGlyphs(1440, 900), before = glyphs.map(glyph => ({ ...glyph }));
    const transitions = mutateFragments(glyphs, 1, 100);
    const changed = glyphs.filter((glyph, index) => glyph.kind !== before[index].kind);
    expect(changed.length).toBeGreaterThan(0);
    expect(changed.length).toBeLessThanOrEqual(6);
    expect(transitions).toHaveLength(changed.length);
    for (const transition of transitions) {
      expect(transition.from).toBe(hashFragment(before[transition.index].kind));
      expect(transition.to).toBe(hashFragment(glyphs[transition.index].kind));
      expect(transition.to).not.toBe(transition.from);
      expect(transition.born).toBe(100);
    }
    expect(glyphs.every((glyph, index) => glyph.x === before[index].x && glyph.y === before[index].y && glyph.kind < TOKEN_COUNT)).toBe(true);
  });
  it("does not queue duplicate reels when a small layout wraps the mutation stride", () => {
    expect(mutateFragments([], 1, 0)).toEqual([]);
    const glyphs = createGlyphs(1440, 900).slice(0, 17);
    const transitions = mutateFragments(glyphs, 1, 0);
    expect(new Set(transitions.map(transition => transition.index)).size).toBe(transitions.length);
  });
  it("stagger-rolls characters in both directions and lands exactly on longer or shorter text", () => {
    for (const [from, to] of [["0x1234567", "abcd"], ["abcd", "0x1234567"]]) {
      const transition = { index: 0, from, to, born: 100, seed: 3 };
      const directions = new Set<number>();
      for (let column = 0; column < Math.max(from.length, to.length); column++) {
        const start = reelFrame(transition, column, transition.born + column * REEL_STAGGER);
        expect(start.current).toBe(from[column] ?? " ");
        expect(start.offset).toBe(0);
        directions.add(start.direction);
        const end = reelFrame(transition, column, transition.born + FRAGMENT_TRANSITION_LIFETIME);
        expect(end.current).toBe(to[column] ?? " ");
        expect(end.offset).toBe(0);
      }
      expect(directions).toEqual(new Set([-1, 1]));
      expect(reelFrame(transition, 0, transition.born + REEL_DURATION).current).toBe(to[0]);
      expect(reelFrame(transition, 8, transition.born + REEL_DURATION).offset).toBeGreaterThan(0);
    }
  });
  it("passes through deterministic hex symbols with continuous bounded reel offsets", () => {
    const transition = { index: 0, from: "abcd", to: "0123", born: 100, seed: 4 };
    const symbols = new Set<string>();
    for (let elapsed = 20; elapsed < REEL_DURATION; elapsed += 20) {
      const sample = reelFrame(transition, 0, transition.born + elapsed);
      expect(sample).toEqual(reelFrame(transition, 0, transition.born + elapsed));
      expect(sample.offset).toBeGreaterThanOrEqual(0);
      expect(sample.offset).toBeLessThan(1);
      expect(sample.current).toMatch(/^[a-f0-9]$/);
      symbols.add(sample.current);
    }
    expect(symbols.size).toBeGreaterThan(3);
  });
  it("caps backing pixels and device scale even for huge displays", () => {
    for (const [width, height, dpr] of [[390, 844, 3], [3840, 2160, 2], [10000, 10000, 4]]) {
      const scale = canvasScale(width, height, dpr);
      expect(scale).toBeLessThanOrEqual(1.5);
      expect(Math.floor(width * scale) * Math.floor(height * scale)).toBeLessThanOrEqual(3_000_000);
    }
  });
  it("keeps only the newest bounded wave queue", () => {
    let waves = [] as Parameters<typeof addWave>[0];
    for (let born = 0; born < 100; born++) waves = addWave(waves, { x: 0, y: 0, born });
    expect(waves).toHaveLength(MAX_WAVES);
    expect(waves[0].born).toBe(96);
  });
  it("has a smooth deterministic front that differs across directions and expires", () => {
    const waves = [{ x: 0, y: 0, born: 0 }];
    const right = waveResponse({ x: 260, y: 0 }, waves, 760);
    const down = waveResponse({ x: 0, y: 260 }, waves, 760);
    expect(right.strength).toBeGreaterThan(0.1);
    expect(right.strength).not.toBeCloseTo(down.strength, 3);
    expect(right).toEqual(waveResponse({ x: 260, y: 0 }, waves, 760));
    expect(Math.abs(right.strength - waveResponse({ x: 260, y: 0 }, waves, 761).strength)).toBeLessThan(0.01);
    expect(waveResponse({ x: 260, y: 0 }, waves, WAVE_LIFETIME)).toEqual({ x: 0, y: 0, strength: 0 });
  });
  it("damps pointer jumps and returns continuously to rest", () => {
    let value = { x: 0, y: 0, strength: 0 };
    value = dampResponse(value, { x: 14, y: 0, strength: 1 }, 16);
    expect(value.x).toBeGreaterThan(0);
    expect(value.x).toBeLessThan(4);
    for (let i = 0; i < 60; i++) value = dampResponse(value, { x: 0, y: 0, strength: 0 }, 16);
    expect(value.x).toBeLessThan(0.001);
    expect(value.strength).toBeLessThan(0.001);
  });
});
