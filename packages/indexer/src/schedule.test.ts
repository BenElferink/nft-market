import { describe, expect, it } from "vitest";
import {
  advanceDiscover,
  advanceMarket,
  claimDiscover,
  discoverCandidates,
  emptyAddr,
  ensureMarketAddresses,
  FILL_DELAY_SECONDS,
  indexerTopic,
  MARKET_FILL_DELAY_SECONDS,
  marketIndexerInProcess,
  restartMarketIfIdle,
  pickPolicy,
  policyShard,
  shardContains,
} from "./schedule.ts";

describe("fill delays", () => {
  it("keeps market filler much shorter than chain catalog filler", () => {
    expect(MARKET_FILL_DELAY_SECONDS).toBe(60);
    expect(MARKET_FILL_DELAY_SECONDS).toBeLessThan(FILL_DELAY_SECONDS);
  });
});

describe("indexer topics", () => {
  it("routes one object kind to its own queue", () => {
    expect(indexerTopic("discover-mints")).toBe("chain-indexer-discover");
    expect(indexerTopic("chain-start")).toBe("chain-indexer-discover");
    expect(indexerTopic("sync-policy")).toBe("chain-indexer-policy");
    expect(indexerTopic("sync-asset")).toBe("chain-indexer-policy");
    expect(indexerTopic("scan-listing")).toBe("market-indexer");
    expect(indexerTopic("scan-sale")).toBe("market-indexer");
    expect(indexerTopic("scan-activity-tx")).toBe("market-indexer");
    expect(indexerTopic("refresh-policies")).toBe("chain-indexer-policy");
    expect(indexerTopic("scan-listings")).toBe("market-indexer");
    expect(indexerTopic("scan-sales")).toBe("market-indexer");
    expect(indexerTopic("rollup")).toBe("market-indexer");
    expect(indexerTopic("market-start")).toBe("market-indexer");
    expect(indexerTopic("sync-market-policy")).toBe("market-indexer");
  });
});

describe("policy shards", () => {
  it("splits policy ids into two ranges", () => {
    expect(policyShard("0abc")).toBe(0);
    expect(policyShard("7fff")).toBe(0);
    expect(policyShard("8abc")).toBe(1);
    expect(policyShard("ffff")).toBe(1);
    expect(shardContains(1, "8abc")).toBe(true);
    expect(shardContains(1, "6abc")).toBe(false);
  });

  it("picks the next incomplete policy and wraps at the shard edge", () => {
    const page = [
      { policyId: "80", assetsComplete: true, policyLocked: true },
      { policyId: "81", assetsComplete: false },
    ];
    expect(pickPolicy(1, page, 30)).toEqual({ policyId: "81" });
    expect(
      pickPolicy(1, [{ policyId: "80", assetsComplete: true, policyLocked: true }, { policyId: "00" }], 30),
    ).toEqual({ wrap: true });
    expect(
      pickPolicy(
        1,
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
        1,
        [{ policyId: "81", assetsComplete: true, policyLocked: false, catalogCursorSlot: 1 }],
        30,
        1_000_000,
      ),
    ).toEqual({ policyId: "81" });
    expect(
      pickPolicy(
        1,
        [{ policyId: "81", assetsComplete: true, policyLocked: false, catalogCursorSlot: 900_000 }],
        30,
        1_000_000,
      ),
    ).toEqual({ wrap: true });
  });

  it("skips policies with an active manual resync", () => {
    expect(
      pickPolicy(1, [{ policyId: "81", assetsComplete: false, syncStatus: "queued" }], 30),
    ).toEqual({ wrap: true });
    expect(
      pickPolicy(
        1,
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
    const start = ensureMarketAddresses(["a"], discovered.map);
    const sales = advanceMarket(start, "a", "listings", 0, true, now);
    expect(sales.next).toEqual({ address: "a", kind: "sales", cursor: 1 });
    const activity = advanceMarket(sales.map, "a", "sales", 0, true, now);
    expect(activity.next).toEqual({ address: "a", kind: "activity", cursor: 1 });
    const finished = advanceMarket(activity.map, "a", "activity", 0, true, now);
    expect(finished.next).toBeUndefined();
    expect(finished.map.a?.market).toBe("done");
  });

  it("detects an in-flight market walk", () => {
    const now = 1_000_000;
    let map = ensureMarketAddresses(["a"], {});
    expect(marketIndexerInProcess(["a"], map, now)).toBe(true);
    map = advanceMarket(map, "a", "listings", 0, true, now).map;
    expect(marketIndexerInProcess(["a"], map, now)).toBe(true);
    map = advanceMarket(map, "a", "sales", 0, true, now).map;
    expect(marketIndexerInProcess(["a"], map, now)).toBe(true);
    map = advanceMarket(map, "a", "activity", 0, true, now).map;
    expect(marketIndexerInProcess(["a"], map, now)).toBe(false);
    map = {
      ...map,
      a: { ...map.a!, market: "done", marketLeaseUntil: now + 10_000 },
    };
    expect(marketIndexerInProcess(["a"], map, now)).toBe(true);
  });

  it("restarts listings when every address finished a market cycle", () => {
    const now = 1_000_000;
    let map = ensureMarketAddresses(["a", "b"], {});
    map = advanceMarket(map, "a", "listings", 0, true, now).map;
    map = advanceMarket(map, "a", "sales", 0, true, now).map;
    map = advanceMarket(map, "a", "activity", 0, true, now).map;
    map = advanceMarket(map, "b", "listings", 0, true, now).map;
    map = advanceMarket(map, "b", "sales", 0, true, now).map;
    map = advanceMarket(map, "b", "activity", 0, true, now).map;
    expect(map.a?.market).toBe("done");
    expect(map.b?.market).toBe("done");
    const restarted = restartMarketIfIdle(["a", "b"], map);
    expect(restarted.a?.market).toBe("listings");
    expect(restarted.b?.market).toBe("listings");
  });
});
