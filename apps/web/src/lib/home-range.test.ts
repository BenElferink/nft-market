import { describe, expect, it } from "vitest";
import { defaultHomeRange, formatSaleDate } from "./home-range";

const none = { 1: [], 7: [], 30: [], 90: [] };
const one = [1];

describe("defaultHomeRange", () => {
  it("starts on 24h when it has a sale", () => expect(defaultHomeRange({ ...none, 1: one, 30: one }, none)).toBe(1));
  it("widens 7d, 30d, then 90d until a window has a sale", () => {
    expect(defaultHomeRange({ ...none, 7: one, 90: one }, none)).toBe(7);
    expect(defaultHomeRange({ ...none, 30: one }, none)).toBe(30);
    expect(defaultHomeRange({ ...none, 90: one }, none)).toBe(90);
  });
  it("counts a collection with volume the same as a sale", () => expect(defaultHomeRange(none, { ...none, 7: one })).toBe(7));
  it("uses all time only when no rolling window has anything", () => {
    expect(defaultHomeRange({ ...none, 0: one }, { ...none, 0: one })).toBe(0);
    expect(defaultHomeRange({ ...none, 90: one, 0: one }, none)).toBe(90);
  });
  it("stays on 24h with nothing recorded, or an older payload without the all-time window", () => {
    expect(defaultHomeRange(none, none)).toBe(1);
    expect(defaultHomeRange({ ...none, 0: [] }, { ...none, 0: [] })).toBe(1);
  });
});

describe("formatSaleDate", () => {
  it("prints the UTC day", () => expect(formatSaleDate(Date.UTC(2022, 0, 12, 23, 59))).toBe("12 Jan 2022"));
  it("is undefined without a sale", () => { expect(formatSaleDate(undefined)).toBeUndefined(); expect(formatSaleDate(0)).toBeUndefined(); });
});
