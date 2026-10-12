import { describe, expect, it } from "vitest";
import {
  claimMarketIndependent,
  emptyAddr,
  isAbandonedMarketWindow,
  isMarketAddressStalled,
  LEASE_MS,
  MARKET_STALL_MS,
  releaseMarketStallsFromState,
} from "./schedule.ts";

const stableTip = 30_000_000;

describe("isMarketAddressStalled", () => {
  const now = 10_000_000;

  it("flags an active lease with no pending window and stale progress", () => {
    const row = {
      ...emptyAddr(),
      createdSlot: 14_000_000,
      marketStream: "created" as const,
      marketLeaseUntil: now + LEASE_MS,
      marketUpdatedAt: now - MARKET_STALL_MS - 1,
    };
    expect(isMarketAddressStalled(row, now)).toBe(true);
  });

  it("ignores an address that holds no lease", () => {
    const row = {
      ...emptyAddr(),
      marketLeaseUntil: 0,
      marketUpdatedAt: now - MARKET_STALL_MS - 1,
    };
    expect(isMarketAddressStalled(row, now)).toBe(false);
  });

  it("ignores expired leases", () => {
    const row = {
      ...emptyAddr(),
      marketStream: "created" as const,
      marketLeaseUntil: now - 1,
      marketUpdatedAt: now - MARKET_STALL_MS - 1,
    };
    expect(isMarketAddressStalled(row, now)).toBe(false);
  });

  it("ignores venues with pending window workers", () => {
    const row = {
      ...emptyAddr(),
      marketStream: "created" as const,
      marketLeaseUntil: now + LEASE_MS,
      marketUpdatedAt: now - MARKET_STALL_MS - 1,
      marketWindow: { kind: "listings" as const, createdAfter: 1, createdBefore: 2, pending: 3 },
    };
    expect(isMarketAddressStalled(row, now)).toBe(false);
  });
});

describe("isAbandonedMarketWindow", () => {
  const now = 10_000_000;
  const pending = { kind: "listings" as const, createdAfter: 1, createdBefore: 2, pending: 34 };

  it("flags an expired listings or spent window with stale progress", () => {
    for (const kind of ["listings", "spent"] as const) {
      const row = {
        ...emptyAddr(),
        createdSlot: 14_000_000,
        marketLeaseUntil: now - 1,
        marketUpdatedAt: now - MARKET_STALL_MS - 1,
        marketWindow: { ...pending, kind },
      };
      expect(isAbandonedMarketWindow(row, now)).toBe(true);
    }
  });

  it("ignores a pending window updated inside the stall window", () => {
    const row = {
      ...emptyAddr(),
      marketLeaseUntil: 0,
      marketUpdatedAt: now - MARKET_STALL_MS,
      marketWindow: pending,
    };
    expect(isAbandonedMarketWindow(row, now)).toBe(false);
  });

  it("ignores a pending window that still holds a lease", () => {
    const row = {
      ...emptyAddr(),
      marketStream: "spent" as const,
      marketLeaseUntil: now + LEASE_MS,
      marketUpdatedAt: now - MARKET_STALL_MS - 1,
      marketWindow: { ...pending, kind: "spent" as const },
    };
    expect(isAbandonedMarketWindow(row, now)).toBe(false);
  });
});

describe("releaseMarketStallsFromState", () => {
  const now = 10_000_000;

  it("releases a stale lease so the stored created slot can be claimed again", () => {
    const map = {
      stalled: {
        ...emptyAddr(),
        createdSlot: 14_000_000,
        marketStream: "created" as const,
        marketLeaseUntil: now + LEASE_MS,
        marketUpdatedAt: now - MARKET_STALL_MS - 1,
      },
      caughtUp: { ...emptyAddr(), createdSlot: stableTip, spentSlot: stableTip },
    };
    expect(claimMarketIndependent(Object.keys(map), map, now, stableTip).claimed).toBeNull();

    const healed = releaseMarketStallsFromState(Object.keys(map), map, now);
    expect(healed.report).toEqual({ released: 1, addresses: ["stalled"] });
    expect(healed.map.stalled?.marketLeaseUntil).toBe(0);
    expect(healed.map.stalled?.createdSlot).toBe(14_000_000);

    const claimed = claimMarketIndependent(Object.keys(map), healed.map, now, stableTip);
    expect(claimed.claimed).toEqual({
      address: "stalled",
      stream: "created",
      cursor: 14_000_000,
    });
  });

  it("backfills a missing progress timestamp then heals after the stall window", () => {
    const map = {
      legacy: {
        ...emptyAddr(),
        createdSlot: stableTip,
        spentSlot: 2_000_000,
        marketStream: "spent" as const,
        marketLeaseUntil: now + LEASE_MS,
      },
    };
    const anchored = releaseMarketStallsFromState(["legacy"], map, now);
    expect(anchored.report.released).toBe(0);
    expect(anchored.map.legacy?.marketUpdatedAt).toBe(now);

    const stalledAt = now + MARKET_STALL_MS + 1;
    const stalled = releaseMarketStallsFromState(
      ["legacy"],
      {
        ...anchored.map,
        legacy: {
          ...anchored.map.legacy!,
          marketLeaseUntil: stalledAt + LEASE_MS,
        },
      },
      stalledAt,
    );
    expect(stalled.report.released).toBe(1);
    expect(stalled.map.legacy?.marketLeaseUntil).toBe(0);
    expect(stalled.map.legacy?.spentSlot).toBe(2_000_000);
  });

  it("leaves healthy active leases untouched", () => {
    const map = {
      active: {
        ...emptyAddr(),
        createdSlot: 2_000_000,
        marketStream: "created" as const,
        marketLeaseUntil: now + LEASE_MS,
        marketUpdatedAt: now - 60_000,
      },
    };
    const healed = releaseMarketStallsFromState(["active"], map, now);
    expect(healed.report.released).toBe(0);
    expect(healed.map.active?.marketLeaseUntil).toBe(now + LEASE_MS);
  });

  it("clears an expired stale pending window and keeps the created slot", () => {
    const map = {
      stuck: {
        ...emptyAddr(),
        createdSlot: 14_000_000,
        marketLeaseUntil: now - 1,
        marketUpdatedAt: now - MARKET_STALL_MS - 1,
        marketWindow: { kind: "listings" as const, createdAfter: 14_000_000, createdBefore: 15_000_000, pending: 34 },
      },
      caughtUp: { ...emptyAddr(), createdSlot: stableTip, spentSlot: stableTip },
    };
    const healed = releaseMarketStallsFromState(Object.keys(map), map, now);
    expect(healed.report).toEqual({ released: 1, addresses: ["stuck"] });
    expect(healed.map.stuck?.marketLeaseUntil).toBe(0);
    expect(healed.map.stuck?.marketWindow).toBeUndefined();
    expect(healed.map.stuck?.createdSlot).toBe(14_000_000);

    const claimed = claimMarketIndependent(Object.keys(map), healed.map, now, stableTip);
    expect(claimed.claimed).toEqual({
      address: "stuck",
      stream: "created",
      cursor: 14_000_000,
    });
  });

  it("leaves a recently updated pending window in place", () => {
    const window = { kind: "spent" as const, createdAfter: 1, createdBefore: 2, pending: 3 };
    const map = {
      live: {
        ...emptyAddr(),
        spentSlot: 2_000_000,
        marketStream: "spent" as const,
        marketLeaseUntil: now - 1,
        marketUpdatedAt: now - 60_000,
        marketWindow: window,
      },
    };
    const healed = releaseMarketStallsFromState(["live"], map, now);
    expect(healed.report.released).toBe(0);
    expect(healed.map.live?.marketWindow).toEqual(window);
    expect(healed.map.live?.spentSlot).toBe(2_000_000);
  });
});
