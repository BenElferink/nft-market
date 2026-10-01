import { describe, expect, it } from "vitest";
import {
  assetNeedsBackfill,
  assetNeedsStructuralBackfill,
  assetsToProcess,
  backfillableAssets,
  canStripDecimalsLocally,
  classifyPass2AssetResult,
  buildPass2Summary,
  pass2PipelineHint,
  filterGapAssets,
  loadErrorPolicies,
  loadPass1ErrorPoliciesFromSummary,
  parseErrorPoliciesFromLog,
  policyCanSkipGapsOnly,
  shouldProcessAssetInGapsPass,
} from "./backfill-assets.ts";

describe("assetNeedsBackfill", () => {
  const nft = {
    unit: "a".repeat(56) + "001",
    policyId: "a".repeat(56),
    quantity: "1",
    decimals: undefined,
  };

  it("skips complete NFTs in gaps-only mode", () => {
    expect(assetNeedsBackfill(nft, { gapsOnly: true })).toBe(false);
  });

  it("flags NFTs with decimals set", () => {
    expect(assetNeedsBackfill({ ...nft, decimals: 0 }, { gapsOnly: true })).toBe(true);
  });

  it("retries units listed in retryUnits", () => {
    const unit = nft.unit.toLowerCase();
    expect(assetNeedsBackfill(nft, { gapsOnly: true, retryUnits: new Set([unit]) })).toBe(true);
  });

  it("always processes in normal mode", () => {
    expect(assetNeedsBackfill(nft)).toBe(true);
  });
});

describe("shouldProcessAssetInGapsPass", () => {
  const policyId = "p".repeat(56);
  const nft = {
    unit: `${policyId}01`,
    policyId,
    quantity: "1",
    fetchedAt: 0,
  };

  it("re-processes all assets in error policies without unit history", () => {
    expect(
      shouldProcessAssetInGapsPass(nft, policyId, {
        gapsOnly: true,
        errorPolicies: new Set([policyId]),
        unitHistory: false,
      }),
    ).toBe(true);
  });

  it("skips updated assets in error policies when unit history exists", () => {
    expect(
      shouldProcessAssetInGapsPass(nft, policyId, {
        gapsOnly: true,
        errorPolicies: new Set([policyId]),
        unitHistory: true,
        updatedUnits: new Set([nft.unit.toLowerCase()]),
      }),
    ).toBe(false);
  });

  it("retries logged error units even when previously updated", () => {
    const unit = nft.unit.toLowerCase();
    expect(
      shouldProcessAssetInGapsPass(nft, policyId, {
        gapsOnly: true,
        errorPolicies: new Set([policyId]),
        unitHistory: true,
        updatedUnits: new Set([unit]),
        retryUnits: new Set([unit]),
      }),
    ).toBe(true);
  });
});

describe("assetsToProcess", () => {
  const policyId = "p".repeat(56);
  const assets = [
    { unit: `${policyId}01`, policyId, quantity: "1", fetchedAt: 0 },
    { unit: `${policyId}02`, policyId, quantity: "1", fetchedAt: 0 },
  ];

  it("re-processes all backfillable assets in error policies without unit history", () => {
    expect(
      assetsToProcess(assets, policyId, {
        gapsOnly: true,
        errorPolicies: new Set([policyId]),
        unitHistory: false,
      }),
    ).toHaveLength(2);
  });

  it("only retries error units in error policies once unit history exists", () => {
    expect(
      assetsToProcess(assets, policyId, {
        gapsOnly: true,
        errorPolicies: new Set([policyId]),
        unitHistory: true,
        retryUnits: new Set([assets[1]!.unit.toLowerCase()]),
        updatedUnits: new Set([assets[0]!.unit.toLowerCase()]),
      }),
    ).toHaveLength(1);
  });

  it("only processes structural gaps in clean policies", () => {
    expect(
      assetsToProcess(
        [{ ...assets[0]!, quantity: undefined }, assets[1]!],
        policyId,
        { gapsOnly: true },
      ),
    ).toHaveLength(1);
  });
});

describe("canStripDecimalsLocally", () => {
  const unit = "a".repeat(56) + "01";

  it("strips stray decimals on NFTs without Kupo", () => {
    expect(canStripDecimalsLocally({ unit, quantity: "1", decimals: 0 })).toBe(true);
  });

  it("does not strip on tokens", () => {
    expect(canStripDecimalsLocally({ unit, quantity: "1000", decimals: 0 })).toBe(false);
  });
});

describe("assetNeedsStructuralBackfill", () => {
  it("flags tokens missing decimals", () => {
    expect(assetNeedsStructuralBackfill({ quantity: "1000", decimals: undefined })).toBe(true);
  });
});

describe("loadErrorPolicies", () => {
  it("returns empty when retry is disabled", () => {
    expect(loadErrorPolicies(false).size).toBe(0);
  });
});

describe("parseErrorPoliciesFromLog", () => {
  it("collects policy ids with errors > 0", () => {
    const log = [
      JSON.stringify({ policyId: "abc", errors: 0 }),
      JSON.stringify({ policyId: "def", errors: 3 }),
      JSON.stringify({ policyId: "DEF", errors: 1 }),
      "not json",
    ].join("\n");
    expect([...parseErrorPoliciesFromLog(log)].sort()).toEqual(["def"]);
  });
});

describe("classifyPass2AssetResult", () => {
  it("marks Kupo failures as error", () => {
    expect(classifyPass2AssetResult({ unit: "u", error: true })).toBe("error");
  });

  it("marks missing quantity as error", () => {
    expect(
      classifyPass2AssetResult({
        unit: "u",
        errorReason: "kupo_no_quantity",
      }),
    ).toBe("error");
  });

  it("marks non-backfillable units as skipped", () => {
    expect(classifyPass2AssetResult({ unit: "u", skipped: true })).toBe("skipped");
  });

  it("marks successful retries as complete", () => {
    expect(classifyPass2AssetResult({ unit: "u", updated: true })).toBe("complete");
    expect(classifyPass2AssetResult({ unit: "u", skipped: true, alreadyDone: true })).toBe(
      "complete",
    );
  });
});

describe("pass2PipelineHint", () => {
  it("marks kupo failures retryable", () => {
    expect(pass2PipelineHint("kupo_request_failed").retryable).toBe(true);
  });

  it("marks spent/no-quantity as not retryable", () => {
    expect(pass2PipelineHint("kupo_no_quantity").retryable).toBe(false);
  });
});

describe("buildPass2Summary", () => {
  it("aggregates totals from progress", () => {
    const progress = {
      startedAt: 1,
      updatedAt: 2,
      policiesTotal: 1,
      policiesComplete: 1,
      stats: {
        checked: 1,
        updated: 0,
        decimalsPatched: 0,
        nftCountsUpdated: 0,
        skipped: 0,
        alreadyDone: 0,
        policiesSkipped: 0,
        errors: 1,
      },
      collections: {
        abc: {
          policyIndex: 1,
          status: "complete" as const,
          assetsTotal: 2,
          complete: ["u1"],
          error: ["u2"],
          skipped: [],
        },
      },
    };
    const summary = buildPass2Summary(progress);
    expect(summary.totals).toEqual({ complete: 1, error: 1, skipped: 0 });
    expect(summary.policies.abc?.error).toBe(1);
  });
});

describe("loadPass1ErrorPoliciesFromSummary", () => {
  it("dedupes and lowercases policy ids", () => {
    expect(
      loadPass1ErrorPoliciesFromSummary({
        errorPolicies: ["ABC", "abc", "Def"],
      }),
    ).toEqual(["abc", "def"]);
  });
});

describe("backfillableAssets", () => {
  it("filters to units with asset names", () => {
    const policyId = "a".repeat(56);
    expect(
      backfillableAssets([
        { unit: policyId, policyId, quantity: "1", fetchedAt: 0 },
        { unit: `${policyId}01`, policyId, quantity: "1", fetchedAt: 0 },
      ]),
    ).toHaveLength(1);
  });
});

describe("policyCanSkipGapsOnly", () => {
  const policyId = "p".repeat(56);
  const assets = [
    {
      unit: `${policyId}01`,
      policyId,
      assetName: "01",
      quantity: "1",
      fetchedAt: 0,
    },
  ];

  it("skips when assets and nftCount are complete", () => {
    expect(
      policyCanSkipGapsOnly(assets, policyId, { gapsOnly: true }, { nftCount: 1 }),
    ).toBe(true);
  });

  it("does not skip error policies", () => {
    expect(
      policyCanSkipGapsOnly(
        assets,
        policyId,
        {
          gapsOnly: true,
          errorPolicies: new Set([policyId]),
        },
        { nftCount: 1 },
      ),
    ).toBe(false);
  });
});
