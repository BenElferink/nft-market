import { describe, expect, it, vi } from "vitest";

vi.unmock("./approved-release.ts");

vi.mock("../../../backend/registry/fee-authorization-history.json", () => ({
  default: {
    version: 1,
    networks: { mainnet: ["ab".repeat(28)], preprod: ["cd".repeat(28)], preview: [] },
  },
}));

import { approvedFeeAuthorizationKeys, readApprovedRelease } from "./approved-release.ts";
import legacy from "../test-fixtures/releases.json";
import holder from "../test-fixtures/holder-releases.json";

describe("compiled release JSON", () => {
  it("preserves null, legacy and holder manifests without rewriting parameters", () => {
    expect(readApprovedRelease(null, "mainnet")).toBeNull();
    expect(readApprovedRelease(legacy.mainnet, "mainnet")).toBe(legacy.mainnet);
    expect(readApprovedRelease(holder.mainnet, "mainnet")).toBe(holder.mainnet);
    expect(readApprovedRelease(legacy.preview, "preview")).toBe(legacy.preview);
  });

  it("rejects a valid manifest belonging to a different canonical network", () => {
    expect(() => readApprovedRelease(holder.mainnet, "preview")).toThrow("Invalid compiled contract release");
  });

  const malformed: Array<[string, (release: Record<string, unknown>) => void]> = [
    ["network", release => { release.network = "other"; }],
    ["missing ID", release => { delete release.id; }],
    ["empty ID", release => { release.id = ""; }],
    ["seed format", release => { release.seed = "not-an-outref"; }],
    ["seed index", release => { release.seed = "ab".repeat(32) + "#65536"; }],
    ["overlong seed index", release => { release.seed = "ab".repeat(32) + "#000000"; }],
    ["blueprint hash", release => { release.blueprintSha256 = "ab"; }],
    ["service address", release => { release.serviceAddress = ""; }],
    ["unsupported fee version", release => { release.serviceFeeVersion = "future"; }],
    ["missing fee key", release => { delete release.feeAuthorizationKeyHash; }],
    ["fee key length", release => { release.feeAuthorizationKeyHash = "ab"; }],
    ["missing holder version", release => { delete release.serviceFeeVersion; }],
    ["extra field", release => { release.unknown = true; }],
    ["scripts array", release => { release.scripts = []; }],
    ["missing script", release => { release.scripts = { ask: holder.mainnet.scripts.ask, registry: holder.mainnet.scripts.registry }; }],
    ["script language", release => { release.scripts = { ...holder.mainnet.scripts, ask: { ...holder.mainnet.scripts.ask, language: "PlutusV2" } }; }],
    ["odd CBOR", release => { release.scripts = { ...holder.mainnet.scripts, ask: { ...holder.mainnet.scripts.ask, cbor: "abc" } }; }],
    ["script hash", release => { release.scripts = { ...holder.mainnet.scripts, ask: { ...holder.mainnet.scripts.ask, hash: "ab" } }; }],
    ["script address", release => { release.scripts = { ...holder.mainnet.scripts, ask: { ...holder.mainnet.scripts.ask, address: "" } }; }],
  ];
  for (const [name, mutate] of malformed) it(`rejects ${name} before approving JSON`, () => {
    const release: Record<string, unknown> = structuredClone(holder.mainnet);
    mutate(release);
    expect(() => readApprovedRelease(release, "mainnet")).toThrow("Invalid compiled contract release");
  });

  it("rejects primitive and array manifests", () => {
    for (const value of [undefined, false, 1, "manifest", []]) expect(() => readApprovedRelease(value, "mainnet")).toThrow();
  });
});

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
