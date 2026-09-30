import { describe, expect, it } from "vitest";
import {
  claimMarketIndependent,
  emptyAddr,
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
});
