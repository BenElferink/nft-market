import { describe, expect, it, vi } from "vitest";

vi.unmock("./approved-release.ts");

vi.mock("../../../backend/registry/fee-authorization-history.json", () => ({
  default: {
    version: 1,
    networks: { mainnet: ["ab".repeat(28)], preprod: ["cd".repeat(28)], preview: [] },
  },
}));

import { approvedFeeAuthorizationKeys } from "./approved-release.ts";

describe("approved fee authorization history", () => {
  it("retains archived keys alongside the current matching approved release", () => {
    const current = { network: "mainnet" as const, feeAuthorizationKeyHash: "ef".repeat(28) };
    expect(approvedFeeAuthorizationKeys("mainnet", current)).toEqual(["ab".repeat(28), current.feeAuthorizationKeyHash]);
    expect(approvedFeeAuthorizationKeys("mainnet", { ...current, feeAuthorizationKeyHash: "ab".repeat(28) })).toEqual(["ab".repeat(28)]);
    expect(approvedFeeAuthorizationKeys("mainnet", null)).toEqual(["ab".repeat(28)]);
  });

  it("does not import another network's current or archived authority", () => {
    const mainnet = { network: "mainnet" as const, feeAuthorizationKeyHash: "ef".repeat(28) };
    expect(approvedFeeAuthorizationKeys("preprod", mainnet)).toEqual(["cd".repeat(28)]);
    expect(approvedFeeAuthorizationKeys("preview", null)).toEqual([]);
    expect(approvedFeeAuthorizationKeys("other", mainnet)).toEqual([]);
  });

  it("rejects malformed approved keys and returns independent snapshots", () => {
    expect(() => approvedFeeAuthorizationKeys("mainnet", { network: "mainnet", feeAuthorizationKeyHash: "untrusted" })).toThrow("Invalid approved");
    const keys = approvedFeeAuthorizationKeys("mainnet", null);
    expect(keys).not.toBe(approvedFeeAuthorizationKeys("mainnet", null));
  });
});
