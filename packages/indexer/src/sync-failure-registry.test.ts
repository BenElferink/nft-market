import { describe, expect, it } from "vitest";
import { mergeSyncFailureRecord, syncFailureDocId } from "./sync-errors.ts";

describe("sync failure registry dedup", () => {
  it("uses the same doc id for repeated failures on one entity", () => {
    const input = {
      chain: "cardano" as const,
      pipeline: "chain" as const,
      entityType: "asset" as const,
      entityKey: "ab".repeat(28) + "01",
      reason: "kupo_request_failed" as const,
      retryable: true,
      policyId: "ab".repeat(28),
    };
    const first = mergeSyncFailureRecord(null, input, 100);
    const second = mergeSyncFailureRecord(first, input, 200);
    expect(first.id).toBe(second.id);
    expect(first.id).toBe(
      syncFailureDocId(input.chain, input.pipeline, input.entityType, input.entityKey),
    );
    expect(second.attempts).toBe(2);
  });

  it("clears retryable flag semantics via merge without duplicating rows", () => {
    const permanent = mergeSyncFailureRecord(
      null,
      {
        chain: "cardano",
        pipeline: "chain",
        entityType: "asset",
        entityKey: "unit",
        reason: "kupo_no_quantity",
        retryable: false,
        policyId: "p".repeat(56),
      },
      1,
    );
    expect(permanent.retryable).toBe(false);
    const retried = mergeSyncFailureRecord(
      permanent,
      {
        chain: "cardano",
        pipeline: "chain",
        entityType: "asset",
        entityKey: "unit",
        reason: "kupo_no_quantity",
        retryable: false,
        policyId: "p".repeat(56),
      },
      2,
    );
    expect(retried.attempts).toBe(2);
    expect(retried.reason).toBe("kupo_no_quantity");
  });

  it("denormalizes policyShard for shard-scoped gap-fill queries", () => {
    const policyId = "ab".repeat(28);
    const row = mergeSyncFailureRecord(
      null,
      {
        chain: "cardano",
        pipeline: "chain",
        entityType: "asset",
        entityKey: `${policyId}01`,
        reason: "kupo_request_failed",
        policyId,
      },
      1,
    );
    expect(row.policyShard).toBeDefined();
    expect(typeof row.policyShard).toBe("number");
  });
});
