import { describe, expect, it } from "vitest";
import { diskLogicalRatio, diskUsedRatio, progressFraction, streamFraction, usageFraction } from "@/lib/coverage";
import type { PostgresDisk } from "@/lib/types";

const disk = (overrides: Partial<PostgresDisk> = {}): PostgresDisk => ({
  logicalBytes: 50,
  pvcCapacityBytes: 100,
  volumeUsedBytes: 40,
  coverage: "ok",
  ...overrides,
});

describe("coverage math", () => {
  it("keeps null usage distinct from zero", () => {
    expect(usageFraction(null, 100)).toBeNull();
    expect(usageFraction(0, 100)).toBe(0);
    expect(usageFraction(50, null)).toBeNull();
    expect(usageFraction(50, 0)).toBeNull();
  });

  it("withholds disk percents unless coverage is ok and both bytes exist", () => {
    expect(diskUsedRatio(disk())).toBe(0.4);
    expect(diskLogicalRatio(disk())).toBe(0.5);
    expect(diskUsedRatio(disk({ coverage: "partial" }))).toBeNull();
    expect(diskUsedRatio(disk({ coverage: "unavailable", volumeUsedBytes: 0 }))).toBeNull();
    expect(diskUsedRatio(disk({ volumeUsedBytes: null }))).toBeNull();
    expect(diskLogicalRatio(disk({ logicalBytes: null }))).toBeNull();
  });

  it("does not treat a missing window as zero progress", () => {
    expect(progressFraction(null, null, null)).toBeNull();
    expect(progressFraction(0, null, null)).toBe(0);
    expect(progressFraction(null, 0, 0)).toBe(1);
    expect(progressFraction(null, 1, 3)).toBe(0.25);
    expect(streamFraction(null, 10)).toBeNull();
    expect(streamFraction(0, 10)).toBe(0);
    expect(streamFraction(5, null)).toBeNull();
  });
});
