import { describe, expect, it } from "vitest";
import { canEnqueueDiscoverFromState, type PolicyShardState } from "./firebase.ts";
import { SHARD_IDLE_MS, shardIdleMs } from "./schedule.ts";

describe("canEnqueueDiscoverFromState", () => {
  const now = 1_000_000;
  const idle = (row: Partial<PolicyShardState> = {}): PolicyShardState => ({
    leaseUntil: 0,
    idleUntil: 0,
    ...row,
  });

  it("blocks when all four shards hold a lease", () => {
    const shards = Array.from({ length: 4 }, () =>
      idle({ leaseUntil: now + 60_000, currentPolicy: "abc" }),
    );
    expect(canEnqueueDiscoverFromState(shards, now)).toBe(false);
  });

  it("blocks when no leases but every shard is in idle cooldown", () => {
    const shards = Array.from({ length: 4 }, () => idle({ idleUntil: now + 60_000 }));
    expect(canEnqueueDiscoverFromState(shards, now)).toBe(false);
  });

  it("allows when at least one shard is ready for handoff", () => {
    const shards = [
      idle({ idleUntil: now + 60_000 }),
      idle({ idleUntil: now + 60_000 }),
      idle(),
      idle({ idleUntil: now + 60_000 }),
    ];
    expect(canEnqueueDiscoverFromState(shards, now)).toBe(true);
  });

  it("allows when fewer than four leases and a ready shard exists", () => {
    const shards = [
      idle({ leaseUntil: now + 60_000, currentPolicy: "syncing" }),
      idle({ idleUntil: now + 60_000 }),
      idle(),
      idle({ idleUntil: now + 60_000 }),
    ];
    expect(canEnqueueDiscoverFromState(shards, now)).toBe(true);
  });

  it("allows when an orphan shard can resume even if not counted ready elsewhere", () => {
    const shards = [
      idle({ currentPolicy: "orphan", leaseUntil: 0, idleUntil: 0 }),
      idle({ idleUntil: now + 60_000 }),
      idle({ idleUntil: now + 60_000 }),
      idle({ idleUntil: now + 60_000 }),
    ];
    expect(canEnqueueDiscoverFromState(shards, now)).toBe(true);
  });
});

describe("shardIdleMs", () => {
  it("uses full cooldown while any shard holds a lease", () => {
    expect(shardIdleMs(1)).toBe(SHARD_IDLE_MS);
    expect(shardIdleMs(4)).toBe(SHARD_IDLE_MS);
  });

  it("uses shorter cooldown when no shard holds a lease", () => {
    expect(shardIdleMs(0)).toBe(SHARD_IDLE_MS / 3);
  });
});
