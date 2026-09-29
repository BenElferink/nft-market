import { describe, expect, it } from "vitest";
import { policiesFromAssetList } from "./mint-discover.ts";

describe("policiesFromAssetList", () => {
  it("extracts unique policy ids from Koios asset_list rows", () => {
    const policy = "ab".repeat(28);
    expect(
      policiesFromAssetList([
        { policy_id: policy, asset_name: "01" },
        { policy_id: policy, asset_name: "02" },
        { policy_id: "x", asset_name: "01" },
      ]),
    ).toEqual([policy]);
  });
});
