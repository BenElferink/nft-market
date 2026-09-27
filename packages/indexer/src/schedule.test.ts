import { describe, expect, it } from "vitest";
import {
  advanceDiscover,
  advanceMarket,
  claimDiscover,
  discoverCandidates,
  emptyAddr,
  indexerTopic,
  pickPolicy,
  policyShard,
  shardContains,
} from "./schedule.ts";

describe("indexer topics", () => {
  it("routes one object kind to its own queue", () => {
    expect(indexerTopic("discover-address")).toBe("indexer-discover");
    expect(indexerTopic("start")).toBe("indexer-discover");
    expect(indexerTopic("sync-policy")).toBe("indexer-policy");
    expect(indexerTopic("refresh-policies")).toBe("indexer-policy");
    expect(indexerTopic("scan-listings")).toBe("indexer-market");
    expect(indexerTopic("scan-sales")).toBe("indexer-market");
    expect(indexerTopic("rollup")).toBe("indexer-market");
  });
});

describe("policy shards", () => {
  it("splits policy ids into three ranges", () => {
    expect(policyShard("0abc")).toBe(0);
    expect(policyShard("5fff")).toBe(0);
    expect(policyShard("6abc")).toBe(1);
    expect(policyShard("aaaa")).toBe(1);
    expect(policyShard("b000")).toBe(2);
    expect(policyShard("ffff")).toBe(2);
    expect(shardContains(1, "6abc")).toBe(true);
    expect(shardContains(1, "b000")).toBe(false);
  });

  it("picks the next incomplete policy and wraps at the shard edge", () => {
    const page = [
      { policyId: "60", assetsComplete: true, policyLocked: true },
      { policyId: "61", assetsComplete: false },
    ];
    expect(pickPolicy(1, page, 30)).toEqual({ policyId: "61" });
    expect(
      pickPolicy(1, [{ policyId: "60", assetsComplete: true, policyLocked: true }, { policyId: "b0" }], 30),
    ).toEqual({ wrap: true });
    expect(
      pickPolicy(
        1,
        Array.from({ length: 30 }, (_, i) => ({
          policyId: `6${String(i).padStart(2, "0")}`,
          assetsComplete: true,
          policyLocked: true,
        })),
        30,
      ),
    ).toEqual({ seekAfter: "629" });
    expect(
      pickPolicy(
        1,
        [{ policyId: "61", assetsComplete: true, policyLocked: false, catalogCursorSlot: 1 }],
        30,
        1_000_000,
      ),
    ).toEqual({ policyId: "61" });
    expect(
      pickPolicy(
        1,
        [{ policyId: "61", assetsComplete: true, policyLocked: false, catalogCursorSlot: 900_000 }],
        30,
        1_000_000,
      ),
    ).toEqual({ wrap: true });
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

  it("chains the same address until the tip, then opens one replacement and its market walk", () => {
    const addresses = ["a", "b"];
    const seeded = claimDiscover(addresses, {}, now, 1);
    const mid = advanceDiscover(addresses, seeded.map, "a", 2_000_001, false, now);
    expect(mid.nextDiscover).toEqual({ address: "a", cursor: 2_000_001 });
    expect(mid.nextMarket).toBeUndefined();
    const done = advanceDiscover(addresses, mid.map, "a", 9_000_000, true, now);
    expect(done.nextDiscover).toEqual({ address: "b", cursor: 1 });
    expect(done.nextMarket).toEqual({ address: "a", kind: "listings", cursor: 1 });
  });

  it("walks listings, sales, then activity before the next address", () => {
    const start = advanceDiscover(["a"], claimDiscover(["a"], {}, now, 1).map, "a", 9, true, now);
    const sales = advanceMarket(start.map, "a", "listings", 0, true, now);
    expect(sales.next).toEqual({ address: "a", kind: "sales", cursor: 1 });
    const activity = advanceMarket(sales.map, "a", "sales", 0, true, now);
    expect(activity.next).toEqual({ address: "a", kind: "activity", cursor: 1 });
    const finished = advanceMarket(activity.map, "a", "activity", 0, true, now);
    expect(finished.next).toBeUndefined();
    expect(finished.map.a?.market).toBe("done");
  });
});
