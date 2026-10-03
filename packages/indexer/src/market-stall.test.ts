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

describe("isMarketAddressStalled", () => {
  const now = 10_000_000;

  it("flags active lease with no pending window and stale progress", () => {
    const row = {
      ...emptyAddr(),
      market: "listings" as const,
      marketCursor: 14_000_000,
      marketLeaseUntil: now + LEASE_MS,
      marketUpdatedAt: now - MARKET_STALL_MS - 1,
    };
    expect(isMarketAddressStalled(row, now)).toBe(true);
  });

  it("ignores wait and done venues", () => {
    const row = {
      ...emptyAddr(),
      market: "wait" as const,
      marketLeaseUntil: now + LEASE_MS,
      marketUpdatedAt: now - MARKET_STALL_MS - 1,
    };
    expect(isMarketAddressStalled(row, now)).toBe(false);
  });

  it("ignores expired leases", () => {
    const row = {
      ...emptyAddr(),
      market: "listings" as const,
      marketLeaseUntil: now - 1,
      marketUpdatedAt: now - MARKET_STALL_MS - 1,
    };
    expect(isMarketAddressStalled(row, now)).toBe(false);
  });

  it("ignores venues with pending window workers", () => {
    const row = {
      ...emptyAddr(),
      market: "listings" as const,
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

  it("flags an expired listings, sales, or activity window with stale progress", () => {
    for (const market of ["listings", "sales", "activity"] as const) {
      const row = {
        ...emptyAddr(),
        market,
        marketCursor: 14_000_000,
        marketLeaseUntil: now - 1,
        marketUpdatedAt: now - MARKET_STALL_MS - 1,
        marketWindow: { ...pending, kind: market },
      };
      expect(isAbandonedMarketWindow(row, now)).toBe(true);
    }
  });

  it("ignores a pending window updated inside the stall window", () => {
    const row = {
      ...emptyAddr(),
      market: "listings" as const,
      marketLeaseUntil: 0,
      marketUpdatedAt: now - MARKET_STALL_MS,
      marketWindow: pending,
    };
    expect(isAbandonedMarketWindow(row, now)).toBe(false);
  });

  it("ignores a pending window that still holds a lease", () => {
    const row = {
      ...emptyAddr(),
      market: "activity" as const,
      marketLeaseUntil: now + LEASE_MS,
      marketUpdatedAt: now - MARKET_STALL_MS - 1,
      marketWindow: { ...pending, kind: "activity" as const },
    };
    expect(isAbandonedMarketWindow(row, now)).toBe(false);
  });
});

describe("releaseMarketStallsFromState", () => {
  const now = 10_000_000;

  it("releases stale lease so resume-first claim can reclaim the venue", () => {
    const map = {
      stalled: {
        ...emptyAddr(),
        market: "listings" as const,
        marketCursor: 14_000_000,
        marketLeaseUntil: now + LEASE_MS,
        marketUpdatedAt: now - MARKET_STALL_MS - 1,
      },
      w1: { ...emptyAddr(), market: "wait" as const },
    };
    expect(claimMarketIndependent(Object.keys(map), map, now).claimed).toEqual({
      address: "w1",
      kind: "listings",
      cursor: 1,
    });

    const healed = releaseMarketStallsFromState(Object.keys(map), map, now);
    expect(healed.report).toEqual({ released: 1, addresses: ["stalled"] });
    expect(healed.map.stalled?.marketLeaseUntil).toBe(0);

    const claimed = claimMarketIndependent(Object.keys(map), healed.map, now);
    expect(claimed.claimed).toEqual({
      address: "stalled",
      kind: "listings",
      cursor: 14_000_000,
    });
  });

  it("backfills legacy rows on first pass then heals after stall window", () => {
    const map = {
      legacy: {
        ...emptyAddr(),
        market: "sales" as const,
        marketCursor: 2_000_000,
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
  });

  it("leaves healthy active leases untouched", () => {
    const map = {
      active: {
        ...emptyAddr(),
        market: "listings" as const,
        marketCursor: 2_000_000,
        marketLeaseUntil: now + LEASE_MS,
        marketUpdatedAt: now - 60_000,
      },
    };
    const healed = releaseMarketStallsFromState(["active"], map, now);
    expect(healed.report.released).toBe(0);
    expect(healed.map.active?.marketLeaseUntil).toBe(now + LEASE_MS);
  });

  it("clears an expired stale pending window and leaves the same phase claimable", () => {
    const map = {
      stuck: {
        ...emptyAddr(),
        market: "listings" as const,
        marketCursor: 14_000_000,
        marketLeaseUntil: now - 1,
        marketUpdatedAt: now - MARKET_STALL_MS - 1,
        marketWindow: { kind: "listings" as const, createdAfter: 1, createdBefore: 2, pending: 34 },
      },
      w1: { ...emptyAddr(), market: "wait" as const },
    };
    const healed = releaseMarketStallsFromState(Object.keys(map), map, now);
    expect(healed.report).toEqual({ released: 1, addresses: ["stuck"] });
    expect(healed.map.stuck?.marketLeaseUntil).toBe(0);
    expect(healed.map.stuck?.marketWindow).toBeUndefined();
    expect(healed.map.stuck?.market).toBe("listings");
    expect(healed.map.stuck?.marketCursor).toBe(14_000_000);

    const claimed = claimMarketIndependent(Object.keys(map), healed.map, now);
    expect(claimed.claimed).toEqual({
      address: "stuck",
      kind: "listings",
      cursor: 14_000_000,
    });
  });

  it("leaves a recently updated pending window in place", () => {
    const window = { kind: "sales" as const, createdAfter: 1, createdBefore: 2, pending: 3 };
    const map = {
      live: {
        ...emptyAddr(),
        market: "sales" as const,
        marketCursor: 2_000_000,
        marketLeaseUntil: now - 1,
        marketUpdatedAt: now - 60_000,
        marketWindow: window,
      },
    };
    const healed = releaseMarketStallsFromState(["live"], map, now);
    expect(healed.report.released).toBe(0);
    expect(healed.map.live?.marketWindow).toEqual(window);
    expect(healed.map.live?.market).toBe("sales");
    expect(healed.map.live?.marketCursor).toBe(2_000_000);
  });
});
