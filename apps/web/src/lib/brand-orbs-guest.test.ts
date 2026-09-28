import { describe, expect, it } from "vitest";
import {
  buildGuestSpecks,
  GUEST_SPECK_COUNT,
  GUEST_SPECK_MAX_PX,
  GUEST_SPECK_MIN_PX,
} from "./brand-orbs-guest";

describe("buildGuestSpecks", () => {
  it("builds a stable field of varied accent specks", () => {
    const first = buildGuestSpecks();
    const second = buildGuestSpecks();
    expect(first).toEqual(second);
    expect(first).toHaveLength(GUEST_SPECK_COUNT);
    for (const speck of first) {
      expect(speck.size).toBeGreaterThanOrEqual(GUEST_SPECK_MIN_PX);
      expect(speck.size).toBeLessThanOrEqual(GUEST_SPECK_MAX_PX);
      expect(speck.opacity).toBeGreaterThan(0.05);
      expect(speck.opacity).toBeLessThan(0.2);
    }
    expect(new Set(first.map((speck) => speck.size)).size).toBeGreaterThan(6);
  });
});
