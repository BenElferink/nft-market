import { describe, expect, it, vi, beforeEach } from "vitest";
import { CHAIN_QUEUE_GENERATION } from "./schedule.ts";
import {
  countOrphanedPolicyShards,
  isChainIndexerBlockedFromState,
  isOrphanedPolicyShard,
} from "./db/index.ts";

const { readPolicyShard, fetchCollection, fetchChainRun, detectPolicyStalls } = vi.hoisted(() => ({
  readPolicyShard: vi.fn(),
  fetchCollection: vi.fn(),
  fetchChainRun: vi.fn(),
  detectPolicyStalls: vi.fn(),
}));

vi.mock("./db/index.ts", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./db/index.ts")>();
  return {
    ...actual,
    databaseConfigured: () => true,
    readPolicyShard,
    fetchCollection,
    fetchChainRun,
    detectPolicyStalls,
  };
});

vi.mock("./config.ts", () => ({
  kupoConfig: () => ({ url: "http://kupo.test" }),
  indexerConfig: () => ({ projectId: "test", baseUrl: "http://bf.test", extraAddresses: [] }),
  marketWatchAddresses: () => [],
}));

vi.mock("./kupo.ts", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./kupo.ts")>();
  return {
    ...actual,
    kupoTipSlot: vi.fn().mockResolvedValue(1_000_000),
  };
});

import { processIndexerJob } from "./jobs.ts";

describe("isOrphanedPolicyShard", () => {
  const now = 1_000_000;

  it("detects orphan when currentPolicy is set and lease expired", () => {
    expect(
      isOrphanedPolicyShard({ leaseUntil: 0, idleUntil: 0, currentPolicy: "abc" }, now),
    ).toBe(true);
  });

  it("ignores shard in idle cooldown", () => {
    expect(
      isOrphanedPolicyShard(
        { leaseUntil: 0, idleUntil: now + 1000, currentPolicy: "abc" },
        now,
      ),
    ).toBe(false);
  });

  it("ignores shard with active lease", () => {
    expect(
      isOrphanedPolicyShard(
        { leaseUntil: now + 1000, idleUntil: 0, currentPolicy: "abc" },
        now,
      ),
    ).toBe(false);
  });

  it("ignores shard without currentPolicy", () => {
    expect(isOrphanedPolicyShard({ leaseUntil: 0, idleUntil: 0 }, now)).toBe(false);
  });
});

describe("countOrphanedPolicyShards", () => {
  const now = 1_000_000;

  it("counts only expired-lease shards holding a policy", () => {
    const shards = [
      { leaseUntil: 0, idleUntil: 0, currentPolicy: "a" },
      { leaseUntil: now + 1000, idleUntil: 0, currentPolicy: "b" },
      { leaseUntil: 0, idleUntil: 0 },
    ];
    expect(countOrphanedPolicyShards(shards, now)).toBe(1);
  });
});

describe("isChainIndexerBlockedFromState", () => {
  const now = 1_000_000;
  const emptyShard = { leaseUntil: 0, idleUntil: 0 };

  it("is not blocked when only stale currentPolicy remains on a shard", () => {
    expect(
      isChainIndexerBlockedFromState([{ ...emptyShard, currentPolicy: "abc" }], [], now),
    ).toBe(false);
  });

  it("is blocked on active shard lease", () => {
    expect(
      isChainIndexerBlockedFromState([{ ...emptyShard, leaseUntil: now + 1000 }], [], now),
    ).toBe(true);
  });

  it("is blocked on shard idleUntil", () => {
    expect(
      isChainIndexerBlockedFromState([{ ...emptyShard, idleUntil: now + 1000 }], [], now),
    ).toBe(true);
  });

  it("is blocked on catalog discover lease", () => {
    expect(
      isChainIndexerBlockedFromState([emptyShard], [{ leaseUntil: now + 1000 }], now),
    ).toBe(true);
  });
});

describe("refreshPolicies orphan resume", () => {
  const runId = "cardano-chain-test";
  const now = 1_000_000;
  const policyId = "a".repeat(56);

  beforeEach(() => {
    vi.clearAllMocks();
    detectPolicyStalls.mockResolvedValue({ released: 0, orphaned: 1 });
    fetchChainRun.mockResolvedValue({
      runId,
      chain: "cardano",
      queueGeneration: `${CHAIN_QUEUE_GENERATION}:${runId}`,
    });
  });

  it("enqueues sync-policy for orphan shard with expired lease", async () => {
    readPolicyShard.mockResolvedValue({
      after: undefined,
      leaseUntil: now - 1000,
      idleUntil: 0,
      currentPolicy: policyId,
    });
    fetchCollection.mockResolvedValue({ policyId, catalogCursorSlot: 8000 });

    const enqueued: unknown[] = [];
    const result = await processIndexerJob(
      {
        type: "refresh-policies",
        chain: "cardano",
        runId,
        shard: 0,
        cronFlow: true,
      },
      async (job) => {
        enqueued.push(job);
      },
    );

    expect(result).toEqual({ type: "refresh-policies", runId, queued: 1 });
    expect(enqueued).toHaveLength(1);
    expect(enqueued[0]).toMatchObject({
      type: "sync-policy",
      chain: "cardano",
      runId,
      policyId,
      shard: 0,
      createdAfter: 8000,
      cronFlow: true,
    });
    expect(detectPolicyStalls).toHaveBeenCalled();
  });

  it("still enqueues sync-policy for shard with active lease", async () => {
    readPolicyShard.mockResolvedValue({
      leaseUntil: now + 60_000,
      idleUntil: 0,
      currentPolicy: policyId,
    });
    fetchCollection.mockResolvedValue({ policyId, catalogCursorSlot: 5000 });

    const enqueued: unknown[] = [];
    await processIndexerJob(
      { type: "refresh-policies", chain: "cardano", runId, shard: 2, cronFlow: true },
      async (job) => {
        enqueued.push(job);
      },
    );

    expect(enqueued).toHaveLength(1);
    expect(enqueued[0]).toMatchObject({
      type: "sync-policy",
      policyId,
      shard: 2,
      createdAfter: 5000,
    });
  });

  it("does not seek a new policy when orphan holds currentPolicy", async () => {
    readPolicyShard.mockResolvedValue({
      leaseUntil: 0,
      idleUntil: 0,
      currentPolicy: policyId,
    });
    fetchCollection.mockResolvedValue({ policyId, catalogCursorSlot: 0 });

    const enqueued: unknown[] = [];
    await processIndexerJob(
      { type: "refresh-policies", chain: "cardano", runId, shard: 1, cronFlow: true },
      async (job) => {
        enqueued.push(job);
      },
    );

    expect(enqueued).toHaveLength(1);
    expect(enqueued[0]).toMatchObject({ type: "sync-policy", policyId });
  });
});
