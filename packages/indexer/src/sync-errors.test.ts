import { describe, expect, it } from "vitest";
import {
  activityTxEntityKey,
  classifySyncError,
  failureBlocksWindowAdvance,
  listingEntityKey,
  parkedGapReady,
  mergeSyncFailureRecord,
  policyWindowEntityKey,
  saleEntityKey,
  syncErrorHint,
  syncFailureDocId,
} from "./sync-errors.ts";

describe("syncFailureDocId", () => {
  it("builds deterministic ids from chain, pipeline, entity type, and key", () => {
    const unit = "ab".repeat(28) + "01";
    expect(syncFailureDocId("cardano", "chain", "asset", unit)).toBe(
      `cardano_chain_asset_${unit}`,
    );
    expect(syncFailureDocId("cardano", "market", "listing", "tx:0")).toBe(
      "cardano_market_listing_tx:0",
    );
  });
});

describe("syncErrorHint", () => {
  it("marks transient Kupo failures retryable", () => {
    expect(syncErrorHint("kupo_request_failed").retryable).toBe(true);
    expect(syncErrorHint("kupo_no_quantity").retryable).toBe(false);
    expect(syncErrorHint("persist_failed").retryable).toBe(true);
  });
});

describe("classifySyncError", () => {
  it("maps rate limits to kupo_request_failed", () => {
    const result = classifySyncError(new Error("Kupo 429 Too Many Requests"));
    expect(result.reason).toBe("kupo_request_failed");
    expect(result.retryable).toBe(true);
  });
});

describe("mergeSyncFailureRecord", () => {
  it("increments attempts and preserves firstFailedAt", () => {
    const now = 1_700_000_000_000;
    const existing = mergeSyncFailureRecord(
      null,
      {
        chain: "cardano",
        pipeline: "chain",
        entityType: "asset",
        entityKey: "unit",
        reason: "kupo_request_failed",
        retryable: true,
        policyId: "p".repeat(56),
      },
      now,
    );
    const next = mergeSyncFailureRecord(
      existing,
      {
        chain: "cardano",
        pipeline: "chain",
        entityType: "asset",
        entityKey: "unit",
        reason: "kupo_request_failed",
        retryable: true,
        policyId: "p".repeat(56),
      },
      now + 60_000,
    );
    expect(next.attempts).toBe(2);
    expect(next.firstFailedAt).toBe(now);
    expect(next.lastFailedAt).toBe(now + 60_000);
  });

  it("preserves matchRef and spendTx when omitted on re-record", () => {
    const matchRef = { transactionId: "tx", outputIndex: 0, slot: 100 };
    const existing = mergeSyncFailureRecord(
      null,
      {
        chain: "cardano",
        pipeline: "market",
        entityType: "listing",
        entityKey: "tx:0",
        reason: "decode_failed",
        matchRef,
      },
      1,
    );
    const next = mergeSyncFailureRecord(
      existing,
      {
        chain: "cardano",
        pipeline: "market",
        entityType: "listing",
        entityKey: "tx:0",
        reason: "persist_failed",
      },
      2,
    );
    expect(next.matchRef).toEqual(matchRef);
    const withSpend = mergeSyncFailureRecord(
      { ...existing, spendTx: "spend" },
      {
        chain: "cardano",
        pipeline: "market",
        entityType: "activity_tx",
        entityKey: "spend",
        reason: "decode_failed",
      },
      3,
    );
    expect(withSpend.spendTx).toBe("spend");
  });
});

describe("entity keys", () => {
  it("formats market entity keys", () => {
    expect(listingEntityKey({ transaction_id: "aa", output_index: 1 })).toBe("aa:1");
    expect(saleEntityKey({ transaction_id: "bb", output_index: 2 })).toBe("bb:2");
    expect(activityTxEntityKey("CC")).toBe("cc");
    expect(policyWindowEntityKey("p".repeat(56), 0, 2_000_000)).toBe(
      `${"p".repeat(56)}:0:2000000`,
    );
  });
});

describe("failureBlocksWindowAdvance", () => {
  it("blocks while retryable and under max attempts", () => {
    expect(
      failureBlocksWindowAdvance({
        id: "x",
        chain: "cardano",
        pipeline: "market",
        entityType: "listing",
        entityKey: "a:0",
        reason: "decode_failed",
        retryable: true,
        attempts: 2,
        firstFailedAt: 1,
        lastFailedAt: 2,
      }),
    ).toBe(true);
    expect(
      failureBlocksWindowAdvance({
        id: "x",
        chain: "cardano",
        pipeline: "market",
        entityType: "listing",
        entityKey: "a:0",
        reason: "decode_failed",
        retryable: true,
        attempts: 5,
        firstFailedAt: 1,
        lastFailedAt: 2,
      }),
    ).toBe(false);
    expect(
      failureBlocksWindowAdvance({
        id: "gap",
        chain: "cardano",
        pipeline: "chain",
        entityType: "policy_window",
        entityKey: "p:1:2",
        reason: "policy_window_parked",
        retryable: true,
        attempts: 8,
        firstFailedAt: 1,
        lastFailedAt: 2,
      }),
    ).toBe(true);
  });

  it("waits before retrying a parked gap", () => {
    const row = {
      id: "gap",
      chain: "cardano" as const,
      pipeline: "chain" as const,
      entityType: "policy_window" as const,
      entityKey: "p:1:2",
      reason: "policy_window_parked" as const,
      retryable: true,
      attempts: 5,
      firstFailedAt: 0,
      lastFailedAt: 1_000,
    };
    expect(parkedGapReady(row, 1_000 + 10 * 60_000)).toBe(false);
    expect(parkedGapReady(row, 1_000 + 30 * 60_000)).toBe(true);
  });
});
