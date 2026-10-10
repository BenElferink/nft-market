import { beforeEach, describe, expect, it, vi } from "vitest";
import { CHAIN_QUEUE_GENERATION } from "./schedule.ts";

const {
  beginCollectionResync,
  claimPolicySync,
  fetchChainRun,
  fetchCollection,
  persistRun,
} = vi.hoisted(() => ({
  beginCollectionResync: vi.fn(),
  claimPolicySync: vi.fn(),
  fetchChainRun: vi.fn(),
  fetchCollection: vi.fn(),
  persistRun: vi.fn(),
}));

vi.mock("./db/index.ts", () => ({
  beginCollectionResync,
  claimPolicySync,
  fetchChainRun,
  fetchCollection,
  persistRun,
}));

import { prepareCollectionResync } from "./resync-collection.ts";

const policyId = "a".repeat(56);

describe("prepareCollectionResync", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    fetchCollection.mockResolvedValue({ policyId, assetsComplete: true });
    claimPolicySync.mockResolvedValue(true);
    beginCollectionResync.mockResolvedValue(undefined);
  });

  it("uses an existing chain run id", async () => {
    fetchChainRun.mockResolvedValue({
      runId: "cardano-chain-live",
      queueGeneration: `${CHAIN_QUEUE_GENERATION}:cardano-chain-live`,
    });
    const result = await prepareCollectionResync(policyId, "cardano");
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.job).toEqual({
      type: "sync-policy",
      chain: "cardano",
      runId: "cardano-chain-live",
      policyId,
      shard: expect.any(Number),
      createdAfter: 0,
      forceRefresh: true,
      resyncMarket: true,
    });
    expect(result.job).not.toHaveProperty("fromHeight");
    expect(result.job).not.toHaveProperty("blockHeight");
    expect(beginCollectionResync).toHaveBeenCalledWith(policyId, "cardano");
    expect(persistRun).not.toHaveBeenCalled();
    expect(claimPolicySync).toHaveBeenCalledWith(
      "cardano",
      expect.any(Number),
      policyId,
      expect.any(Number),
      false,
    );
  });

  it("creates a chain run when the pipeline is idle", async () => {
    fetchChainRun.mockResolvedValue(null);
    const result = await prepareCollectionResync(policyId, "cardano");
    expect(result.ok).toBe(true);
    expect(persistRun).toHaveBeenCalledWith(
      expect.objectContaining({
        chain: "cardano",
        queueGeneration: expect.stringMatching(/^chain-v1:cardano-resync-/),
      }),
      "chain",
    );
  });

  it("queues chain policy resync for a complete locked policy", async () => {
    fetchCollection.mockResolvedValue({
      policyId,
      assetsComplete: true,
      policyLocked: true,
    });
    fetchChainRun.mockResolvedValue({
      runId: "cardano-chain-live",
      queueGeneration: `${CHAIN_QUEUE_GENERATION}:cardano-chain-live`,
    });
    const result = await prepareCollectionResync(policyId, "cardano");
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.job.type).toBe("sync-policy");
    expect(result.job).toMatchObject({ resyncMarket: true });
    expect(beginCollectionResync).toHaveBeenCalledWith(policyId, "cardano");
    expect(claimPolicySync).toHaveBeenCalled();
  });

  it("rejects when this collection is already resyncing", async () => {
    fetchCollection.mockResolvedValue({
      policyId,
      assetsComplete: true,
      syncStatus: "processing",
    });
    const result = await prepareCollectionResync(policyId, "cardano");
    expect(result).toEqual({
      ok: false,
      error: "collection sync already in progress",
      status: 409,
    });
  });
});
