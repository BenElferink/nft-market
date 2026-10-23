import { afterEach, describe, expect, it, vi } from "vitest";
import { legacyFeePolicy } from "@aggro/tx";
import * as approved from "@aggro/tx/approved-release";
import { isAggroFeeReceiptPolicy, isAggroFeeReceiptUnit } from "./fee-receipts";
import { filterAssets, filterCollections } from "./catalog-sort";
import { searchCatalog } from "./catalog-search";
import type { CollectionRecord, Listing } from "@aggro/types";

afterEach(() => { vi.restoreAllMocks(); vi.unstubAllEnvs(); });

describe("fee receipt classification", () => {
  const current = "ab".repeat(28), previous = "cd".repeat(28);

  it("recognizes exact native policies for current and previous reviewed keys", () => {
    vi.spyOn(approved, "approvedFeeAuthorizationKeys").mockReturnValue([current, previous]);
    for (const key of [current, previous]) {
      const policy = legacyFeePolicy(key);
      expect(isAggroFeeReceiptPolicy(policy)).toBe(true);
      expect(isAggroFeeReceiptUnit(policy + "01".repeat(32))).toBe(true);
      expect(isAggroFeeReceiptUnit((policy + "01").toUpperCase())).toBe(true);
    }
  });

  it("never classifies unapproved keys or receipt-looking token names", () => {
    vi.spyOn(approved, "approvedFeeAuthorizationKeys").mockReturnValue([current]);
    const unknown = legacyFeePolicy(previous);
    expect(isAggroFeeReceiptPolicy(unknown)).toBe(false);
    expect(isAggroFeeReceiptUnit(unknown + "416767726f206665652072656365697074")).toBe(false);
    expect(isAggroFeeReceiptUnit(legacyFeePolicy(current) + "f")).toBe(false);
    expect(isAggroFeeReceiptUnit(legacyFeePolicy(current) + "01".repeat(33))).toBe(false);
    expect(isAggroFeeReceiptUnit("lovelace")).toBe(false);
  });

  it("uses the app network approval and leaves empty approval sets unclassified", () => {
    vi.stubEnv("NEXT_PUBLIC_NETWORK", "preprod");
    const keys = vi.spyOn(approved, "approvedFeeAuthorizationKeys").mockReturnValue([]);
    expect(isAggroFeeReceiptPolicy(legacyFeePolicy(current))).toBe(false);
    expect(keys).toHaveBeenCalledWith("preprod");
  });

  it("keeps protocol receipts out of collectible catalog and search results", () => {
    vi.spyOn(approved, "approvedFeeAuthorizationKeys").mockReturnValue([current, previous]);
    const policyId = legacyFeePolicy(previous), assetName = "01".repeat(32);
    const listing: Listing = { id: "receipt", venue: "aggro", utxo: { txHash: "ab".repeat(32), index: 0 }, asset: { policyId, assetName, unit: policyId + assetName, quantity: "1" }, name: "Aggro fee receipt", image: "", priceLovelace: "1000000", seller: "addr_seller", collectionPolicyId: policyId };
    const collection: CollectionRecord = { policyId, title: "Aggro fee receipt", description: "", logo: "", banner: "", socials: {}, ownerAddress: "addr_owner", nftCount: 1, assetCount: 1 };
    expect(filterAssets([listing], {})).toEqual([]);
    expect(filterCollections([collection], {})).toEqual([]);
    expect(searchCatalog({ collections: [collection], listings: [listing] }, "Aggro")).toEqual([]);
    // A token's display name cannot turn an unrelated policy into a receipt.
    const ordinary = { ...listing, asset: { ...listing.asset, policyId: "ef".repeat(28), unit: "ef".repeat(28) + assetName } };
    expect(filterAssets([ordinary], {})).toEqual([ordinary]);
  });
});
