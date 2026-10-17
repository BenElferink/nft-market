import { describe, expect, it } from "vitest";
import { downsample, extent } from "@/lib/series";

describe("series", () => {
  it("keeps nulls null and preserves a spike while downsampling", () => {
    expect(extent([null, 0, null, 4])).toEqual({ min: 0, max: 4, latest: 4 });
    expect(extent([null, null])).toEqual({ min: null, max: null, latest: null });

    const points = Array.from({ length: 200 }, (_, index) => ({
      t: `t-${index}`,
      value: index === 50 ? 100 : index < 20 ? null : 1,
    }));
    const sampled = downsample(points, 20);
    expect(sampled.some((point) => point.value === 100)).toBe(true);
    expect(sampled.some((point) => point.value === null)).toBe(true);
    expect(sampled.every((point) => point.value !== 0)).toBe(true);
  });
});
