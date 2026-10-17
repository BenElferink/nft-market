import { describe, expect, it } from "vitest";
import { formatBytes, formatCount, formatCpu, formatPercent, formatTime } from "@/lib/format";

describe("formatters", () => {
  it("renders null as unknown and zero as zero", () => {
    expect(formatBytes(null)).toBe("Unknown");
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(1536)).toBe("1.5 KiB");
    expect(formatCpu(null)).toBe("Unknown");
    expect(formatCpu(0)).toBe("0 m");
    expect(formatCpu(1500)).toBe("1.50 cores");
    expect(formatCount(null)).toBe("Unknown");
    expect(formatCount(0)).toBe("0");
    expect(formatPercent(null)).toBe("Unknown");
    expect(formatPercent(0)).toBe("0%");
    expect(formatPercent(1.5)).toBe("150%");
  });

  it("formats a real timestamp without inventing one for an empty value", () => {
    expect(formatTime(null)).toBe("Unknown");
    expect(formatTime("2026-06-15T12:00:00.000Z")).toMatch(/Jun/);
    expect(formatTime("2026-06-15T12:00:00.000Z")).toMatch(/15/);
    expect(formatTime("not-a-time")).toBe("not-a-time");
  });
});
