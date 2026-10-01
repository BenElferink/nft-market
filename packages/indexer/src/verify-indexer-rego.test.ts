import { describe, expect, it } from "vitest";
import type { RegoCheck } from "./verify-indexer-rego.ts";

describe("rego check shape", () => {
  it("marks strict failures when shard backfill or catalog gate fails", () => {
    const checks: RegoCheck[] = [
      { name: "syncFailures.missingPolicyShard", ok: false, detail: { missingPolicyShard: 2 } },
      { name: "catalogIncompleteWithFailures", ok: true, detail: 0 },
    ];
    expect(checks.filter((check) => !check.ok).map((check) => check.name)).toEqual([
      "syncFailures.missingPolicyShard",
    ]);
  });
});
