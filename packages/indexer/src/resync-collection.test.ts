import { beforeEach, describe, expect, it, vi } from "vitest";
import { CHAIN_QUEUE_GENERATION } from "./schedule.ts";

const {
  beginCollectionResync,
  beginMarketResync,
  claimPolicySync,
  fetchChainRun,
  fetchCollection,
  fetchMarketRun,
  persistRun,
} = vi.hoisted(() => ({
  beginCollectionResync: vi.fn(),
  beginMarketResync: vi.fn(),
  claimPolicySync: vi.fn(),
  fetchChainRun: vi.fn(),
  fetchCollection: vi.fn(),
  fetchMarketRun: vi.fn(),
  persistRun: vi.fn(),
}));

vi.mock("./firebase.ts", () => ({
  beginCollectionResync,
  beginMarketResync,
  claimPolicySync,
  fetchChainRun,
  fetchCollection,
  fetchMarketRun,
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
    expect(result.job.runId).toBe("cardano-chain-live");
    expect(persistRun).not.toHaveBeenCalled();
    expect(claimPolicySync).toHaveBeenCalledWith(
      "cardano",
      expect.any(Number),
      policyId,
      expect.any(Number),
      true,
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

  it("queues market-only resync for a complete locked policy", async () => {
    fetchCollection.mockResolvedValue({
      policyId,
      assetsComplete: true,
      policyLocked: true,
    });
    fetchMarketRun.mockResolvedValue({
      runId: "cardano-market-live",
      queueGeneration: "market-v1:cardano-market-live",
    });
    const result = await prepareCollectionResync(policyId, "cardano");
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.job).toEqual({
      type: "sync-market-policy",
      chain: "cardano",
      runId: "cardano-market-live",
      policyId,
    });
    expect(beginMarketResync).toHaveBeenCalledWith(policyId, "cardano");
    expect(beginCollectionResync).not.toHaveBeenCalled();
    expect(claimPolicySync).not.toHaveBeenCalled();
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
