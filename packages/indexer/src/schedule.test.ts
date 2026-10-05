import { describe, expect, it } from "vitest";
import {
  advanceDiscover,
  advanceMarket,
  bisectSlotWindow,
  claimDiscover,
  claimMarketIndependent,
  claimMarketsParallel,
  discoverCandidates,
  emptyAddr,
  pickMarketClaim,
  pickMarketClaims,
  ensureMarketAddresses,
  FILL_DELAY_MS,
  fillerDelayMs,
  indexerTopic,
  KUPO_MIN_SLOT_WINDOW,
  narrowSlotWindow,
  nextMarketSlotSpan,
  KUPO_SLOT_WINDOW,
  MARKET_PARALLEL,
  marketIndexerAtCapacity,
  marketIndexerInProcess,
  restartMarketIfIdle,
  pickPolicy,
  policyShard,
  shardContains,
} from "./schedule.ts";

describe("fill delays", () => {
  it("uses one 60s filler interval for chain and market", () => {
    expect(FILL_DELAY_MS).toBe(60_000);
    expect(fillerDelayMs(true)).toBe(60_000);
    expect(fillerDelayMs(false)).toBe(5 * 60_000);
  });
});

describe("Kupo slot windows", () => {
  it("defaults to 1M slots per window", () => {
    expect(KUPO_SLOT_WINDOW).toBe(1_000_000);
  });

  it("bisects oversized windows until min span", () => {
    const halves = bisectSlotWindow(1, 1 + KUPO_SLOT_WINDOW)!;
    expect(halves).toEqual([
      [1, 500_001],
      [500_001, 1_000_001],
    ]);
    expect(bisectSlotWindow(1, 1 + KUPO_MIN_SLOT_WINDOW)).toBeNull();
    expect(bisectSlotWindow(0, 500_000)).toEqual([
      [0, 250_000],
      [250_000, 500_000],
    ]);
  });

  it("narrows wide timeouts to a 250k slice and stops at the park floor", () => {
    expect(narrowSlotWindow(0, 1_000_000)).toEqual([0, 250_000]);
    expect(narrowSlotWindow(0, 200_000)).toEqual([0, 100_000]);
    expect(narrowSlotWindow(0, KUPO_MIN_SLOT_WINDOW)).toBeNull();
  });

  it("doubles empty market windows and shrinks after a hit", () => {
    expect(nextMarketSlotSpan(1_000_000, true)).toBe(2_000_000);
    expect(nextMarketSlotSpan(8_000_000, true)).toBe(8_000_000);
    expect(nextMarketSlotSpan(4_000_000, false)).toBe(1_000_000);
  });
});

describe("indexer topics", () => {
  it("routes one object kind to its own queue", () => {
    expect(indexerTopic("discover-mints")).toBe("chain-indexer-discover");
    expect(indexerTopic("discover-blocks")).toBe("chain-indexer-discover");
    expect(indexerTopic("finish-policy")).toBe("chain-indexer-policy");
    expect(indexerTopic("chain-start")).toBe("chain-indexer-discover");
    expect(indexerTopic("sync-policy")).toBe("chain-indexer-policy");
    expect(indexerTopic("sync-asset")).toBe("chain-indexer-asset");
    expect(indexerTopic("sync-retry-failures")).toBe("chain-indexer-policy");
    expect(indexerTopic("scan-listing")).toBe("market-indexer-item");
    expect(indexerTopic("scan-sale")).toBe("market-indexer-item");
    expect(indexerTopic("scan-activity-tx")).toBe("market-indexer-item");
    expect(indexerTopic("refresh-policies")).toBe("chain-indexer-policy");
    expect(indexerTopic("scan-listings")).toBe("market-indexer");
    expect(indexerTopic("scan-sales")).toBe("market-indexer");
    expect(indexerTopic("rollup")).toBe("market-indexer");
    expect(indexerTopic("market-start")).toBe("market-indexer");
    expect(indexerTopic("market-retry-failures")).toBe("market-indexer");
    expect(indexerTopic("sync-market-policy")).toBe("market-indexer");
  });
});

describe("policy shards", () => {
  it("splits policy ids into four ranges", () => {
    expect(policyShard("0abc")).toBe(0);
    expect(policyShard("3fff")).toBe(0);
    expect(policyShard("4abc")).toBe(1);
    expect(policyShard("7fff")).toBe(1);
    expect(policyShard("8abc")).toBe(2);
    expect(policyShard("bfff")).toBe(2);
    expect(policyShard("cabc")).toBe(3);
    expect(policyShard("ffff")).toBe(3);
    expect(shardContains(2, "8abc")).toBe(true);
    expect(shardContains(2, "6abc")).toBe(false);
  });

  it("picks the next incomplete policy and wraps at the shard edge", () => {
    const page = [
      { policyId: "40", assetsComplete: true, policyLocked: true },
      { policyId: "41", assetsComplete: false },
    ];
    expect(pickPolicy(1, page, 30)).toEqual({ policyId: "41" });
    expect(
      pickPolicy(1, [{ policyId: "40", assetsComplete: true, policyLocked: true }, { policyId: "00" }], 30),
    ).toEqual({ wrap: true });
    expect(
      pickPolicy(
        2,
        Array.from({ length: 30 }, (_, i) => ({
          policyId: `8${String(i).padStart(2, "0")}`,
          assetsComplete: true,
          policyLocked: true,
        })),
        30,
      ),
    ).toEqual({ seekAfter: "829" });
    expect(
      pickPolicy(
        2,
        [{ policyId: "81", assetsComplete: true, policyLocked: false, catalogCursorSlot: 1 }],
        30,
        1_000_000,
      ),
    ).toEqual({ policyId: "81" });
    expect(
      pickPolicy(
        2,
        [{ policyId: "81", assetsComplete: true, policyLocked: false, catalogCursorSlot: 900_000 }],
        30,
        1_000_000,
      ),
    ).toEqual({ wrap: true });
  });

  it("skips policies with an active manual resync", () => {
    expect(
      pickPolicy(2, [{ policyId: "81", assetsComplete: false, syncStatus: "queued" }], 30),
    ).toEqual({ wrap: true });
    expect(
      pickPolicy(
        2,
        [
          { policyId: "81", assetsComplete: false, syncStatus: "processing" },
          { policyId: "82", assetsComplete: false },
        ],
        30,
      ),
    ).toEqual({ policyId: "82" });
  });
});

describe("discover pool", () => {
  const now = 1_000_000;

  it("fills only free addresses, least cursor first", () => {
    const cursors = {
      a: { ...emptyAddr(), cursor: 50, leaseUntil: now + 10 },
      b: { ...emptyAddr(), cursor: 5 },
      c: { ...emptyAddr(), caughtUp: true },
    };
    expect(discoverCandidates(["a", "b", "c", "d"], cursors, now, 2)).toEqual(["d", "b"]);
  });

  it("chains the same address until the tip, then opens the next discover address", () => {
    const addresses = ["a", "b"];
    const seeded = claimDiscover(addresses, {}, now, 1);
    const mid = advanceDiscover(addresses, seeded.map, "a", 2_000_001, false, now);
    expect(mid.nextDiscover).toEqual({ address: "a", cursor: 2_000_001 });
    const done = advanceDiscover(addresses, mid.map, "a", 9_000_000, true, now);
    expect(done.nextDiscover).toEqual({ address: "b", cursor: 1 });
  });

  it("walks listings, sales, then activity before the next address", () => {
    const discovered = advanceDiscover(["a"], claimDiscover(["a"], {}, now, 1).map, "a", 9, true, now);
    let map = ensureMarketAddresses(["a"], discovered.map);
    const claimed = claimMarketIndependent(["a"], map, now);
    expect(claimed.claimed).toEqual({ address: "a", kind: "listings", cursor: 1 });
    map = claimed.map;
    const sales = advanceMarket(map, ["a"], "a", "listings", 0, true, now);
    expect(sales.next).toEqual({ address: "a", kind: "sales", cursor: 1 });
    const activity = advanceMarket(sales.map, ["a"], "a", "sales", 0, true, now);
    expect(activity.next).toEqual({ address: "a", kind: "activity", cursor: 1 });
    const finished = advanceMarket(activity.map, ["a"], "a", "activity", 0, true, now);
    expect(finished.next).toBeUndefined();
    expect(finished.map.a?.market).toBe("done");
  });

  it("does not treat idle listings venues as in-process", () => {
    const map = ensureMarketAddresses(["a", "b"], {
      a: { ...emptyAddr(), market: "listings" },
      b: { ...emptyAddr(), market: "done" },
    });
    expect(marketIndexerInProcess(["a", "b"], map, now)).toBe(false);
  });

  it("detects active leases and pending window workers", () => {
    let map = ensureMarketAddresses(["a"], {});
    const claimed = claimMarketIndependent(["a"], map, now);
    map = claimed.map;
    expect(marketIndexerInProcess(["a"], map, now)).toBe(true);
    map = {
      ...map,
      a: { ...map.a!, marketLeaseUntil: 0, marketWindow: { kind: "listings", createdAfter: 1, createdBefore: 2, pending: 3 } },
    };
    expect(marketIndexerInProcess(["a"], map, now)).toBe(true);
  });

  it("is idle after a venue completes with no lease or pending window", () => {
    let map = ensureMarketAddresses(["a"], {});
    map = claimMarketIndependent(["a"], map, now).map;
    map = advanceMarket(map, ["a"], "a", "listings", 0, true, now).map;
    map = advanceMarket(map, ["a"], "a", "sales", 0, true, now).map;
    map = advanceMarket(map, ["a"], "a", "activity", 0, true, now).map;
    expect(marketIndexerInProcess(["a"], map, now)).toBe(false);
  });

  it("claims from wait and promotes to listings", () => {
    const map = ensureMarketAddresses(["a"], {});
    const claimed = claimMarketIndependent(["a"], map, now);
    expect(claimed.claimed).toEqual({ address: "a", kind: "listings", cursor: 1 });
    expect(claimed.map.a?.market).toBe("listings");
    expect(claimed.map.a?.marketLeaseUntil).toBeGreaterThan(now);
  });

  it("ignores stale leases on non-watch addresses", () => {
    const map = {
      other: { ...emptyAddr(), market: "listings" as const, marketLeaseUntil: now + 60_000 },
      a: { ...emptyAddr(), market: "wait" as const },
    };
    const claimed = claimMarketIndependent(["a"], map, now);
    expect(claimed.claimed?.address).toBe("a");
  });

  it("restarts to wait when every address finished a market cycle", () => {
    let map = ensureMarketAddresses(["a", "b"], {});
    for (const address of ["a", "b"] as const) {
      map = claimMarketIndependent([address], map, now).map;
      map = advanceMarket(map, ["a", "b"], address, "listings", 0, true, now).map;
      map = advanceMarket(map, ["a", "b"], address, "sales", 0, true, now).map;
      map = advanceMarket(map, ["a", "b"], address, "activity", 0, true, now).map;
    }
    expect(map.a?.market).toBe("done");
    expect(map.b?.market).toBe("done");
    const restarted = restartMarketIfIdle(["a", "b"], map);
    expect(restarted.a?.market).toBe("wait");
    expect(restarted.b?.market).toBe("wait");
  });

  it("claims two venues in parallel when MARKET_PARALLEL allows", () => {
    let map = ensureMarketAddresses(["a", "b"], {});
    const claimed = claimMarketsParallel(["a", "b"], map, now, MARKET_PARALLEL);
    map = claimed.map;
    expect(claimed.claimed).toHaveLength(2);
    expect(map.a?.market).toBe("listings");
    expect(map.b?.market).toBe("listings");
    map = advanceMarket(map, ["a", "b"], "a", "listings", 0, true, now).map;
    map = advanceMarket(map, ["a", "b"], "a", "sales", 0, true, now).map;
    const handoff = advanceMarket(map, ["a", "b"], "a", "activity", 0, true, now);
    expect(handoff.next).toBeUndefined();
    expect(handoff.map.a?.market).toBe("done");
    expect(handoff.map.b?.market).toBe("listings");
  });
});

describe("pickMarketClaim resume-first", () => {
  const now = 1_000_000;

  it("prefers in-progress listings over wait venues regardless of cursor", () => {
    const map = {
      stalled: { ...emptyAddr(), market: "listings" as const, marketCursor: 14_000_000 },
      w1: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
      w2: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
      w3: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
      w4: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
      w5: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
    };
    expect(pickMarketClaim(Object.keys(map), map, now)).toBe("stalled");
    const claimed = claimMarketIndependent(Object.keys(map), map, now);
    expect(claimed.claimed).toEqual({ address: "stalled", kind: "listings", cursor: 14_000_000 });
  });

  it("prefers in-progress sales over wait venues", () => {
    const map = {
      salesVenue: { ...emptyAddr(), market: "sales" as const, marketCursor: 1 },
      w1: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
      w2: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
    };
    expect(pickMarketClaim(["salesVenue", "w1", "w2"], map, now)).toBe("salesVenue");
  });

  it("claims a second venue while one lease is active", () => {
    const map = {
      busy: { ...emptyAddr(), market: "listings" as const, marketLeaseUntil: now + 60_000 },
      w1: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
      w2: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
    };
    expect(pickMarketClaim(["busy", "w1", "w2"], map, now)).toBe("w1");
    expect(claimMarketIndependent(["busy", "w1", "w2"], map, now).claimed).toEqual({
      address: "w1",
      kind: "listings",
      cursor: 1,
    });
  });

  it("returns null when active leases reach MARKET_PARALLEL", () => {
    const map = {
      busyA: { ...emptyAddr(), market: "listings" as const, marketLeaseUntil: now + 60_000 },
      busyB: { ...emptyAddr(), market: "sales" as const, marketLeaseUntil: now + 60_000 },
      w1: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
    };
    expect(pickMarketClaim(["busyA", "busyB", "w1"], map, now)).toBeNull();
    expect(claimMarketIndependent(["busyA", "busyB", "w1"], map, now).claimed).toBeNull();
  });

  it("claims lowest-cursor wait venue when all are waiting", () => {
    const map = {
      c: { ...emptyAddr(), market: "wait" as const, marketCursor: 5 },
      a: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
      b: { ...emptyAddr(), market: "wait" as const, marketCursor: 3 },
    };
    expect(pickMarketClaim(["c", "a", "b"], map, now)).toBe("a");
    const claimed = claimMarketIndependent(["c", "a", "b"], map, now);
    expect(claimed.claimed).toEqual({ address: "a", kind: "listings", cursor: 1 });
  });

  it("prefers listings over sales when both are in progress", () => {
    const map = {
      salesVenue: { ...emptyAddr(), market: "sales" as const, marketCursor: 1 },
      listingsVenue: { ...emptyAddr(), market: "listings" as const, marketCursor: 24_000_000 },
    };
    expect(pickMarketClaim(["salesVenue", "listingsVenue"], map, now)).toBe("listingsVenue");
  });
});

describe("marketIndexerAtCapacity", () => {
  const now = 1_000_000;

  it("is false with one active venue when MARKET_PARALLEL is 2", () => {
    const map = {
      busy: { ...emptyAddr(), market: "listings" as const, marketLeaseUntil: now + 60_000 },
      w1: { ...emptyAddr(), market: "wait" as const },
    };
    expect(marketIndexerAtCapacity(["busy", "w1"], map, now)).toBe(false);
  });

  it("is true when two venues hold leases or pending windows", () => {
    const map = {
      leased: { ...emptyAddr(), market: "listings" as const, marketLeaseUntil: now + 60_000 },
      pending: {
        ...emptyAddr(),
        market: "sales" as const,
        marketWindow: { kind: "sales" as const, createdAfter: 1, createdBefore: 2, pending: 1 },
      },
    };
    expect(marketIndexerAtCapacity(["leased", "pending"], map, now)).toBe(true);
  });
});

describe("pickMarketClaims parallel", () => {
  const now = 1_000_000;

  it("claims up to MARKET_PARALLEL distinct venues in one pass", () => {
    const map = ensureMarketAddresses(["a", "b", "c"], {});
    const claimed = claimMarketsParallel(["a", "b", "c"], map, now, MARKET_PARALLEL);
    expect(claimed.claimed.map((step) => step.address)).toEqual(["a", "b"]);
    expect(claimed.claimed.every((step) => step.kind === "listings")).toBe(true);
  });

  it("respects resume-first ordering when filling parallel slots", () => {
    const map = {
      stalled: { ...emptyAddr(), market: "listings" as const, marketCursor: 14_000_000 },
      w1: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
      w2: { ...emptyAddr(), market: "wait" as const, marketCursor: 1 },
    };
    expect(pickMarketClaims(Object.keys(map), map, now, MARKET_PARALLEL)).toEqual(["stalled", "w1"]);
  });
});
