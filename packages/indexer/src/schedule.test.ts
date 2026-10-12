import { describe, expect, it } from "vitest";
import {
  advanceDiscover,
  advanceMarketStream,
  beginMarketStreamDecision,
  bisectSlotWindow,
  cappedMarketWindowEnd,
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
  marketStableTip,
  narrowSlotWindow,
  nextMarketSlotSpan,
  KUPO_SLOT_WINDOW,
  MARKET_PARALLEL,
  marketIndexerAtCapacity,
  marketIndexerInProcess,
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

  it("walks created slots forward, then continues spent from its own cursor", () => {
    const stableTip = 9;
    const discovered = advanceDiscover(["a"], claimDiscover(["a"], {}, now, 1).map, "a", 9, true, now);
    let map = ensureMarketAddresses(["a"], discovered.map);
    const claimed = claimMarketIndependent(["a"], map, now, stableTip);
    expect(claimed.claimed).toEqual({ address: "a", stream: "created", cursor: 1 });
    map = claimed.map;
    const mid = advanceMarketStream(map, ["a"], "a", "created", 5, stableTip, now);
    expect(mid.next).toEqual({ address: "a", stream: "created", cursor: 5 });
    expect(mid.map.a?.createdSlot).toBe(5);
    expect(mid.map.a?.spentSlot).toBe(1);
    const spent = advanceMarketStream(mid.map, ["a"], "a", "created", stableTip, stableTip, now);
    expect(spent.next).toEqual({ address: "a", stream: "spent", cursor: 1 });
    expect(spent.map.a?.createdSlot).toBe(stableTip);
    const finished = advanceMarketStream(spent.map, ["a"], "a", "spent", stableTip, stableTip, now);
    expect(finished.next).toBeUndefined();
    expect(finished.map.a?.spentSlot).toBe(stableTip);
    expect(finished.map.a?.marketLeaseUntil).toBe(0);
  });

  it("does not move a slot backward", () => {
    const map = ensureMarketAddresses(["a"], {
      a: { ...emptyAddr(), createdSlot: 40, spentSlot: 12, marketStream: "created" },
    });
    const applied = advanceMarketStream(map, ["a"], "a", "created", 10, 100, now);
    expect(applied.map.a?.createdSlot).toBe(40);
    expect(applied.map.a?.spentSlot).toBe(12);
  });

  it("does not claim an address that has reached the stable tip", () => {
    const map = ensureMarketAddresses(["a"], {
      a: { ...emptyAddr(), createdSlot: 50, spentSlot: 50 },
    });
    expect(claimMarketIndependent(["a"], map, now, 50).claimed).toBeNull();
  });

  it("does not treat an unleased address as in-process", () => {
    const map = ensureMarketAddresses(["a", "b"], {});
    expect(marketIndexerInProcess(["a", "b"], map, now)).toBe(false);
  });

  it("detects active leases and pending window workers", () => {
    let map = ensureMarketAddresses(["a"], {});
    const claimed = claimMarketIndependent(["a"], map, now, 100);
    map = claimed.map;
    expect(marketIndexerInProcess(["a"], map, now)).toBe(true);
    map = {
      ...map,
      a: { ...map.a!, marketLeaseUntil: 0, marketWindow: { kind: "listings", createdAfter: 1, createdBefore: 2, pending: 3 } },
    };
    expect(marketIndexerInProcess(["a"], map, now)).toBe(true);
  });

  it("is idle after both streams reach the stable tip", () => {
    let map = ensureMarketAddresses(["a"], {});
    map = claimMarketIndependent(["a"], map, now, 9).map;
    map = advanceMarketStream(map, ["a"], "a", "created", 9, 9, now).map;
    map = advanceMarketStream(map, ["a"], "a", "spent", 9, 9, now).map;
    expect(marketIndexerInProcess(["a"], map, now)).toBe(false);
    expect(claimMarketIndependent(["a"], map, now, 9).claimed).toBeNull();
  });

  it("claims the created stream from the stored slot", () => {
    const map = ensureMarketAddresses(["a"], {
      a: { ...emptyAddr(), createdSlot: 20, spentSlot: 4 },
    });
    const claimed = claimMarketIndependent(["a"], map, now, 100);
    expect(claimed.claimed).toEqual({ address: "a", stream: "created", cursor: 20 });
    expect(claimed.map.a?.marketStream).toBe("created");
    expect(claimed.map.a?.marketLeaseUntil).toBeGreaterThan(now);
    expect(claimed.map.a?.spentSlot).toBe(4);
  });

  it("ignores leases on addresses outside the watch list", () => {
    const map = {
      other: { ...emptyAddr(), marketLeaseUntil: now + 60_000, marketStream: "created" as const },
      a: { ...emptyAddr() },
    };
    const claimed = claimMarketIndependent(["a"], map, now, 100);
    expect(claimed.claimed?.address).toBe("a");
  });

  it("keeps both cursors when a stream catches up", () => {
    let map = ensureMarketAddresses(["a", "b"], {
      a: { ...emptyAddr(), createdSlot: 80, spentSlot: 80 },
      b: { ...emptyAddr(), createdSlot: 80, spentSlot: 80 },
    });
    map = claimMarketIndependent(["a", "b"], map, now, 90).map;
    const created = advanceMarketStream(map, ["a", "b"], "a", "created", 90, 90, now);
    expect(created.next).toEqual({ address: "a", stream: "spent", cursor: 80 });
    expect(created.map.a?.spentSlot).toBe(80);
    const finished = advanceMarketStream(created.map, ["a", "b"], "a", "spent", 90, 90, now);
    expect(finished.map.a?.createdSlot).toBe(90);
    expect(finished.map.a?.spentSlot).toBe(90);
    expect(finished.map.b?.createdSlot).toBe(80);
    expect(finished.next?.address).toBe("b");
  });

  it("claims two venues in parallel when MARKET_PARALLEL allows", () => {
    let map = ensureMarketAddresses(["a", "b"], {});
    const claimed = claimMarketsParallel(["a", "b"], map, now, 100, MARKET_PARALLEL);
    map = claimed.map;
    expect(claimed.claimed).toHaveLength(2);
    expect(map.a?.marketStream).toBe("created");
    expect(map.b?.marketStream).toBe("created");
    map = advanceMarketStream(map, ["a", "b"], "a", "created", 100, 100, now).map;
    const handoff = advanceMarketStream(map, ["a", "b"], "a", "spent", 100, 100, now);
    expect(handoff.next).toBeUndefined();
    expect(handoff.map.a?.marketLeaseUntil).toBe(0);
    expect(handoff.map.b?.marketStream).toBe("created");
  });
});

describe("market slot bounds", () => {
  it("stops 2160 slots behind the tip", () => {
    expect(marketStableTip(0)).toBe(0);
    expect(marketStableTip(2160)).toBe(0);
    expect(marketStableTip(10_000)).toBe(10_000 - 2160);
  });

  it("cuts a window at the stable tip", () => {
    expect(cappedMarketWindowEnd(1, 1_000_000, 500)).toBe(500);
    expect(cappedMarketWindowEnd(500, 1_000_000, 500)).toBeNull();
    expect(cappedMarketWindowEnd(10, 20, 100)).toBe(30);
  });

  it("acks a job behind the stored cursor and heals an expired lease to that cursor", () => {
    const now = 1_000_000;
    const row = { ...emptyAddr(), createdSlot: 40, spentSlot: 10, marketLeaseUntil: now - 1 };
    expect(beginMarketStreamDecision(row, "created", 12, 100, now)).toEqual({ status: "stale" });
    expect(beginMarketStreamDecision(row, "spent", 10, 100, now)).toEqual({
      status: "heal",
      stream: "created",
      cursor: 40,
    });
    const leased = { ...row, marketLeaseUntil: now + 60_000, marketStream: "created" as const };
    expect(beginMarketStreamDecision(leased, "created", 40, 100, now).status).toBe("owned");
  });
});

describe("pickMarketClaim resume-first", () => {
  const now = 1_000_000;
  const stableTip = 30_000_000;

  it("resumes an open window before a lower cursor", () => {
    const map = {
      stalled: {
        ...emptyAddr(),
        createdSlot: 14_000_000,
        marketWindow: { kind: "listings" as const, createdAfter: 14_000_000, createdBefore: 15_000_000, pending: 2 },
      },
      w1: { ...emptyAddr(), createdSlot: 1 },
    };
    expect(pickMarketClaim(Object.keys(map), map, now, stableTip)).toBe("stalled");
    const claimed = claimMarketIndependent(Object.keys(map), map, now, stableTip);
    expect(claimed.claimed).toEqual({ address: "stalled", stream: "created", cursor: 14_000_000 });
  });

  it("prefers created over spent when both lag", () => {
    const map = {
      spentVenue: { ...emptyAddr(), createdSlot: stableTip, spentSlot: 1 },
      createdVenue: { ...emptyAddr(), createdSlot: 24_000_000, spentSlot: 1 },
    };
    expect(pickMarketClaim(["spentVenue", "createdVenue"], map, now, stableTip)).toBe("createdVenue");
  });

  it("claims spent once created has reached the stable tip", () => {
    const map = {
      spentVenue: { ...emptyAddr(), createdSlot: stableTip, spentSlot: 8 },
      idle: { ...emptyAddr(), createdSlot: stableTip, spentSlot: stableTip },
    };
    expect(pickMarketClaim(["spentVenue", "idle"], map, now, stableTip)).toBe("spentVenue");
    expect(claimMarketIndependent(["spentVenue", "idle"], map, now, stableTip).claimed).toEqual({
      address: "spentVenue",
      stream: "spent",
      cursor: 8,
    });
  });

  it("claims a second venue while one lease is active", () => {
    const map = {
      busy: { ...emptyAddr(), marketStream: "created" as const, marketLeaseUntil: now + 60_000 },
      w1: { ...emptyAddr(), createdSlot: 1 },
      w2: { ...emptyAddr(), createdSlot: 3 },
    };
    expect(pickMarketClaim(["busy", "w1", "w2"], map, now, stableTip)).toBe("w1");
    expect(claimMarketIndependent(["busy", "w1", "w2"], map, now, stableTip).claimed).toEqual({
      address: "w1",
      stream: "created",
      cursor: 1,
    });
  });

  it("returns null when active leases reach MARKET_PARALLEL", () => {
    const map = {
      busyA: { ...emptyAddr(), marketStream: "created" as const, marketLeaseUntil: now + 60_000 },
      busyB: { ...emptyAddr(), marketStream: "spent" as const, marketLeaseUntil: now + 60_000 },
      w1: { ...emptyAddr() },
    };
    expect(pickMarketClaim(["busyA", "busyB", "w1"], map, now, stableTip)).toBeNull();
    expect(claimMarketIndependent(["busyA", "busyB", "w1"], map, now, stableTip).claimed).toBeNull();
  });

  it("claims the lowest created slot", () => {
    const map = {
      c: { ...emptyAddr(), createdSlot: 5 },
      a: { ...emptyAddr(), createdSlot: 1 },
      b: { ...emptyAddr(), createdSlot: 3 },
    };
    expect(pickMarketClaim(["c", "a", "b"], map, now, stableTip)).toBe("a");
    const claimed = claimMarketIndependent(["c", "a", "b"], map, now, stableTip);
    expect(claimed.claimed).toEqual({ address: "a", stream: "created", cursor: 1 });
  });
});

describe("marketIndexerAtCapacity", () => {
  const now = 1_000_000;

  it("is false with one active venue when MARKET_PARALLEL is 2", () => {
    const map = {
      busy: { ...emptyAddr(), marketStream: "created" as const, marketLeaseUntil: now + 60_000 },
      w1: { ...emptyAddr() },
    };
    expect(marketIndexerAtCapacity(["busy", "w1"], map, now)).toBe(false);
  });

  it("is true when two venues hold leases or pending windows", () => {
    const map = {
      leased: { ...emptyAddr(), marketStream: "created" as const, marketLeaseUntil: now + 60_000 },
      pending: {
        ...emptyAddr(),
        marketWindow: { kind: "spent" as const, createdAfter: 1, createdBefore: 2, pending: 1 },
      },
    };
    expect(marketIndexerAtCapacity(["leased", "pending"], map, now)).toBe(true);
  });
});

describe("pickMarketClaims parallel", () => {
  const now = 1_000_000;

  it("claims up to MARKET_PARALLEL distinct venues in one pass", () => {
    const map = ensureMarketAddresses(["a", "b", "c"], {});
    const claimed = claimMarketsParallel(["a", "b", "c"], map, now, 100, MARKET_PARALLEL);
    expect(claimed.claimed.map((step) => step.address)).toEqual(["a", "b"]);
    expect(claimed.claimed.every((step) => step.stream === "created")).toBe(true);
  });

  it("resumes an open window before filling the next slot", () => {
    const map = {
      stalled: {
        ...emptyAddr(),
        createdSlot: 14_000_000,
        marketWindow: { kind: "listings" as const, createdAfter: 14_000_000, createdBefore: 15_000_000, pending: 1 },
      },
      w1: { ...emptyAddr(), createdSlot: 1 },
      w2: { ...emptyAddr(), createdSlot: 2 },
    };
    expect(pickMarketClaims(Object.keys(map), map, now, 30_000_000, MARKET_PARALLEL)).toEqual(["stalled", "w1"]);
  });
});
