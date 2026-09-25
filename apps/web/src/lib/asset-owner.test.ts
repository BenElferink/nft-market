import { describe, expect, it } from "vitest";
import { DEFAULT_COLLECTION_OWNER, VENUE_ADDRESSES } from "@aggro/types";
import { assetOwnerAddress, walletOwnerAddress } from "./asset-owner";

describe("assetOwnerAddress", () => {
  it("returns the wallet that put the asset on contract", () => {
    expect(assetOwnerAddress({ seller: DEFAULT_COLLECTION_OWNER })).toBe(DEFAULT_COLLECTION_OWNER);
  });

  it("does not treat a marketplace script as the owner", () => {
    expect(assetOwnerAddress({ seller: VENUE_ADDRESSES["jpg-v3"] })).toBeUndefined();
    expect(walletOwnerAddress(VENUE_ADDRESSES["jpg-v2-enterprise"])).toBeUndefined();
    expect(assetOwnerAddress({ seller: "unknown" })).toBeUndefined();
    expect(assetOwnerAddress({ seller: "  " })).toBeUndefined();
  });
});
