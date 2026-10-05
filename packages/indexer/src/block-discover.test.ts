import { describe, expect, it, vi } from "vitest";
import {
  applyBlockPoint,
  BLOCK_CURSOR_ORIGIN,
  BLOCK_STABILITY_SLOTS,
  blockDiscoverBackpressured,
  blockDiscoverJobIsStale,
  bumpCatalogEpoch,
  coalesceMintDeltas,
  finishPolicyEpochAllowed,
  groupHandoffByPolicy,
  heightContinues,
  mintsInBlock,
  parentInsideStabilityWindow,
  resumeBlockPoint,
  rollBackwardAction,
  shouldSelfChainBlockDiscovery,
  unitsNeedingSync,
  walkBlockDiscovery,
  type BlockPoint,
  type ChainBlock,
  type PullEvent,
} from "./block-discover.ts";

const HASH_A = "ab".repeat(32);
const HASH_B = "cd".repeat(32);
const HASH_C = "ef".repeat(32);
const POLICY = "12".repeat(28);

function point(height: number, slot: number, blockHash: string): BlockPoint {
  return { height, slot, blockHash };
}

function block(height: number, slot: number, hash: string, quantity = 1n): ChainBlock {
  return {
    height,
    slot,
    hash,
    transactions: [
      {
        id: `tx-${height}`,
        mints: [{ policyId: POLICY, assetName: "01", quantity }],
      },
    ],
  };
}

function forward(height: number, slot: number, hash: string, tipSlot: number): PullEvent {
  return {
    type: "forward",
    block: block(height, slot, hash),
    tip: { slot: tipSlot, hash: HASH_C },
  };
}

describe("applyBlockPoint", () => {
  const stored = point(4, 400, HASH_A);

  it("advances exactly one height", () => {
    expect(applyBlockPoint(stored, point(5, 420, HASH_B))).toEqual(point(5, 420, HASH_B));
  });

  it("rejects a rewind, a skip, and a wrap to zero", () => {
    expect(applyBlockPoint(stored, point(3, 300, HASH_B))).toBeNull();
    expect(applyBlockPoint(stored, point(6, 500, HASH_B))).toBeNull();
    expect(applyBlockPoint(stored, point(0, 0, HASH_B))).toBeNull();
    expect(applyBlockPoint(BLOCK_CURSOR_ORIGIN, point(-1, 0, HASH_B))).toBeNull();
  });

  it("rejects a missing hash and a slot that moves backward", () => {
    expect(applyBlockPoint(stored, point(5, 420, ""))).toBeNull();
    expect(applyBlockPoint(stored, point(5, 100, HASH_B))).toBeNull();
  });
});

describe("resumeBlockPoint", () => {
  it("starts at genesis only when both copies are empty", () => {
    expect(resumeBlockPoint(null, null)).toEqual(BLOCK_CURSOR_ORIGIN);
  });

  it("keeps the higher point and refuses a higher height that has no hash", () => {
    const cursor = point(4, 400, HASH_A);
    const mirror = point(9, 900, HASH_B);
    expect(resumeBlockPoint(cursor, mirror)).toEqual(mirror);
    expect(resumeBlockPoint(point(9, 900, ""), cursor)).toBe("unreadable");
  });
});

describe("block discovery gates", () => {
  it("treats a job behind the stored height as stale", () => {
    expect(blockDiscoverJobIsStale(10, 9)).toBe(true);
    expect(blockDiscoverJobIsStale(10, 10)).toBe(false);
  });

  it("stops inside the stability window without treating a far tip as caught up", () => {
    const stored = point(10, 1_000, HASH_A);
    expect(parentInsideStabilityWindow(stored, 1_000 + BLOCK_STABILITY_SLOTS)).toBe(true);
    expect(parentInsideStabilityWindow(stored, 1_000 + BLOCK_STABILITY_SLOTS + 1)).toBe(false);
    expect(parentInsideStabilityWindow(BLOCK_CURSOR_ORIGIN, 50_000_000)).toBe(false);
  });

  it("pauses when failures or leased shards exceed the shard cap", () => {
    expect(blockDiscoverBackpressured({ retryableFailures: 5, leasedShards: 0, shardCap: 4 })).toBe(true);
    expect(blockDiscoverBackpressured({ retryableFailures: 0, leasedShards: 4, shardCap: 4 })).toBe(true);
    expect(blockDiscoverBackpressured({ retryableFailures: 4, leasedShards: 1, shardCap: 4 })).toBe(false);
  });

  it("confirms a backward step only when it repeats the stored point", () => {
    const stored = point(3, 30, HASH_A);
    expect(rollBackwardAction(stored, { slot: 30, hash: HASH_A })).toBe("confirm");
    expect(rollBackwardAction(stored, { slot: 10, hash: HASH_B })).toBe("fork");
    expect(rollBackwardAction(stored, { origin: true })).toBe("fork");
    expect(rollBackwardAction(BLOCK_CURSOR_ORIGIN, { origin: true })).toBe("confirm");
  });

  it("refuses a height gap", () => {
    expect(heightContinues(4, 5)).toBe(true);
    expect(heightContinues(4, 6)).toBe(false);
  });
});

describe("mint handoff", () => {
  it("coalesces one unit per block and sums supply changes", () => {
    const units = coalesceMintDeltas([
      { policyId: POLICY, assetName: "0A", quantity: 2n },
      { policyId: POLICY.toUpperCase(), assetName: "0a", quantity: -1n },
      { policyId: POLICY, assetName: "0b", quantity: 1n },
    ]);
    expect(units).toEqual([
      { policyId: POLICY, assetName: "0a", unit: `${POLICY}0a`, quantity: "1" },
      { policyId: POLICY, assetName: "0b", unit: `${POLICY}0b`, quantity: "1" },
    ]);
  });

  it("reads mints from every transaction in the block", () => {
    const parsed = mintsInBlock({
      height: 1,
      slot: 20,
      hash: HASH_A,
      transactions: [
        { id: "a", mints: [{ policyId: POLICY, assetName: "01", quantity: 1n }] },
        { id: "b", mints: [{ policyId: POLICY, assetName: "01", quantity: 4n }] },
      ],
    });
    expect(parsed).toEqual([
      { policyId: POLICY, assetName: "01", unit: `${POLICY}01`, quantity: "5" },
    ]);
  });

  it("skips complete assets unless this block is a later supply change", () => {
    const unit = `${POLICY}01`;
    const units = [{ policyId: POLICY, assetName: "01", unit, quantity: "1" }];
    const existing = new Map([[unit, { complete: true, createdAtSlot: 100 }]]);
    expect(unitsNeedingSync(units, existing, 100)).toEqual([]);
    expect(unitsNeedingSync(units, existing, 140)).toEqual(units);
    expect(unitsNeedingSync(units, new Map(), 140)).toEqual(units);
    expect(unitsNeedingSync(units, new Map([[unit, { complete: false }]]), 50)).toEqual(units);
  });

  it("batches units by policy", () => {
    const units = ["01", "02", "03"].map((assetName) => ({
      policyId: POLICY,
      assetName,
      unit: `${POLICY}${assetName}`,
      quantity: "1",
    }));
    expect(groupHandoffByPolicy(units, 2)).toEqual([
      { policyId: POLICY, batches: [units.slice(0, 2), units.slice(2)] },
    ]);
  });
});

describe("catalog epoch", () => {
  it("bumps from a missing epoch and rejects a stale finisher", () => {
    expect(bumpCatalogEpoch(undefined)).toBe(1);
    expect(bumpCatalogEpoch(4)).toBe(5);
    expect(finishPolicyEpochAllowed(5, 5, 0)).toBe(true);
    expect(finishPolicyEpochAllowed(6, 5, 0)).toBe(false);
    expect(finishPolicyEpochAllowed(5, 5, 2)).toBe(false);
  });
});

describe("walkBlockDiscovery", () => {
  const tipSlot = 50_000_000;

  it("acks a stale job without pulling a block", async () => {
    const pull = vi.fn();
    const result = await walkBlockDiscovery({
      stored: point(8, 800, HASH_A),
      fromHeight: 3,
      tipSlot,
      now: () => 0,
      deadline: 10,
      backpressured: false,
      pull,
      handoff: async () => 0,
      commit: async () => true,
    });
    expect(result.stop).toBe("stale");
    expect(result.pulled).toBe(0);
    expect(pull).not.toHaveBeenCalled();
  });

  it("stops at the stable tip without a chain read", async () => {
    const pull = vi.fn();
    const stored = point(8, tipSlot - 10, HASH_A);
    const result = await walkBlockDiscovery({
      stored,
      fromHeight: 8,
      tipSlot,
      now: () => 0,
      deadline: 10,
      backpressured: false,
      pull,
      handoff: async () => 0,
      commit: async () => true,
    });
    expect(result.stop).toBe("tip");
    expect(result.committed).toEqual([]);
    expect(pull).not.toHaveBeenCalled();
  });

  it("does not commit when the block read fails", async () => {
    const commit = vi.fn(async () => true);
    const result = await walkBlockDiscovery({
      stored: BLOCK_CURSOR_ORIGIN,
      fromHeight: -1,
      tipSlot,
      now: () => 0,
      deadline: 10,
      backpressured: false,
      pull: async () => ({ type: "error", message: "short tx list" }),
      handoff: async () => 0,
      commit,
    });
    expect(result.stop).toBe("parse");
    expect(result.committed).toEqual([]);
    expect(commit).not.toHaveBeenCalled();
  });

  it("leaves the height unchanged when handoff fails", async () => {
    const commit = vi.fn(async () => true);
    const result = await walkBlockDiscovery({
      stored: BLOCK_CURSOR_ORIGIN,
      fromHeight: -1,
      tipSlot,
      now: () => 0,
      deadline: 10,
      backpressured: false,
      pull: async () => forward(0, 0, HASH_A, tipSlot),
      handoff: async () => {
        throw new Error("enqueue failed");
      },
      commit,
    });
    expect(result.stop).toBe("enqueue");
    expect(commit).not.toHaveBeenCalled();
  });

  it("stops on a fork, a height gap, and an intersection miss without committing", async () => {
    const base = {
      stored: point(4, 400, HASH_A),
      fromHeight: 4,
      tipSlot,
      now: () => 0,
      deadline: 10,
      backpressured: false,
      handoff: async () => 0,
      commit: async () => true,
    };
    expect(
      (await walkBlockDiscovery({ ...base, pull: async () => ({ type: "backward", point: { slot: 10, hash: HASH_B }, tip: { slot: tipSlot, hash: HASH_C } }) })).stop,
    ).toBe("backward");
    expect(
      (await walkBlockDiscovery({ ...base, pull: async () => forward(6, 600, HASH_B, tipSlot) })).stop,
    ).toBe("gap");
    expect(
      (await walkBlockDiscovery({ ...base, pull: async () => ({ type: "intersection-miss" }) })).stop,
    ).toBe("intersection");
  });

  it("commits a fully handed-off block and confirms a backward step to the stored point", async () => {
    const commits: BlockPoint[] = [];
    const events: PullEvent[] = [
      { type: "backward", point: { origin: true }, tip: { slot: tipSlot, hash: HASH_C } },
      forward(0, 0, HASH_A, tipSlot),
    ];
    let ticks = 0;
    const result = await walkBlockDiscovery({
      stored: BLOCK_CURSOR_ORIGIN,
      fromHeight: -1,
      tipSlot,
      now: () => ticks++,
      deadline: 2,
      backpressured: false,
      pull: async () => events.shift() ?? { type: "error", message: "empty" },
      handoff: async () => 1,
      commit: async (next) => {
        commits.push(next);
        return true;
      },
    });
    expect(commits).toEqual([point(0, 0, HASH_A)]);
    expect(result.stop).toBe("budget");
    expect(shouldSelfChainBlockDiscovery(result.stop, result.committed.length)).toBe(true);
    expect(shouldSelfChainBlockDiscovery("tip", 0)).toBe(false);
    expect(shouldSelfChainBlockDiscovery("backward", 0)).toBe(false);
  });

  it("does not commit a block that is still inside k", async () => {
    const commit = vi.fn(async () => true);
    const result = await walkBlockDiscovery({
      stored: point(4, tipSlot - BLOCK_STABILITY_SLOTS - 100, HASH_A),
      fromHeight: 4,
      tipSlot,
      now: () => 0,
      deadline: 10,
      backpressured: false,
      pull: async () => forward(5, tipSlot - 10, HASH_B, tipSlot),
      handoff: async () => 1,
      commit,
    });
    expect(result.stop).toBe("tip");
    expect(commit).not.toHaveBeenCalled();
  });
});
