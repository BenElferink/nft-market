import { describe, expect, it } from "vitest";
import { actionLabel, formatLovelaceAda, formatObservedAge, formatShare, formatSlot, formatSlotDistance, mainnetSlotDate } from "./protocol";

describe("protocol formatting", () => {
  it("groups slots exactly beyond the float-safe range and keeps null unknown", () => {
    expect(formatSlot("9007199254740993")).toBe("9,007,199,254,740,993");
    expect(formatSlot("0")).toBe("0");
    expect(formatSlot(null)).toBe("—");
    expect(formatSlot("12abc")).toBe("—");
    expect(formatSlotDistance("1500")).toBe("1,500 slots");
    expect(formatSlotDistance(null)).toBe("—");
  });
  it("formats lovelace to ADA exactly without compacting", () => {
    expect(formatLovelaceAda("0")).toBe("₳0");
    expect(formatLovelaceAda("1234567890123")).toBe("₳1,234,567.890123");
    expect(formatLovelaceAda(5_000_000n)).toBe("₳5");
    expect(formatLovelaceAda("9007199254740993000001")).toBe("₳9,007,199,254,740,993.000001");
    expect(formatLovelaceAda(null)).toBe("—");
    expect(formatLovelaceAda("not-a-number")).toBe("—");
  });
  it("formats age and rejects future or invalid timestamps", () => {
    const now = Date.parse("2026-11-20T12:00:00Z");
    expect(formatObservedAge("2026-11-20T11:59:48Z", now)).toBe("Observed 12 s ago");
    expect(formatObservedAge("2026-11-20T11:55:00Z", now)).toBe("Observed 5 min ago");
    expect(formatObservedAge("2026-11-20T12:00:05Z", now)).toBeNull();
    expect(formatObservedAge("2026-11-20T12:00:04.999Z", now)).toBe("Observed 0 s ago");
    expect(formatObservedAge(null, now)).toBeNull();
    expect(formatObservedAge("nope", now)).toBeNull();
  });
  it("humanises actions and shares", () => {
    expect(actionLabel("acceptOffer")).toBe("Accept offer");
    expect(actionLabel("settleAuction")).toBe("Settle auction");
    expect(actionLabel("some_new-action")).toBe("Some new action");
    expect(formatShare(null)).toBe("—");
    expect(formatShare(755)).toBe("75.5%");
  });
});

describe("mainnetSlotDate", () => {
  it("dates Shelley and Byron slots in UTC", () => {
    expect(mainnetSlotDate("51707081")).toBe("27 Jan 2022");
    expect(mainnetSlotDate("4492800")).toBe("29 Jul 2020");
    expect(mainnetSlotDate("1000000")).toBe("13 May 2018");
  });
  it("keeps missing and malformed slots unknown", () => {
    expect(mainnetSlotDate(null)).toBeNull();
    expect(mainnetSlotDate(undefined)).toBeNull();
    expect(mainnetSlotDate("-1")).toBeNull();
    expect(mainnetSlotDate("1e9")).toBeNull();
  });
});
