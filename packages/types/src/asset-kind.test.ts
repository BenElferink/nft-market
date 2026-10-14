import { describe, expect, it } from "vitest";
import { CIP67_LABEL } from "./cip67.ts";
import { isCatalogNft } from "./collection-catalog.ts";
import {
  assetKindActionReason,
  assetKindFromQuantity,
  assetKindLabel,
  parseAssetQuantity,
} from "./asset-kind.ts";

describe("asset quantity kind", () => {
  it("treats missing quantity as unavailable", () => {
    expect(assetKindFromQuantity(undefined)).toBe("burned");
    expect(assetKindFromQuantity("")).toBe("burned");
    expect(parseAssetQuantity(undefined)).toBe(0n);
  });

  it("classifies 1 / n / 0", () => {
    expect(assetKindFromQuantity("1")).toBe("nft");
    expect(assetKindFromQuantity(1n)).toBe("nft");
    expect(assetKindFromQuantity("1000")).toBe("token");
    expect(assetKindFromQuantity(50)).toBe("token");
    expect(assetKindFromQuantity("0")).toBe("burned");
    expect(assetKindFromQuantity(-3)).toBe("burned");
  });

  it("isCatalogNft excludes tokens and CIP-68 reference rows", () => {
    expect(isCatalogNft({ assetName: "aa", quantity: "1" })).toBe(true);
    expect(isCatalogNft({ assetName: "aa", quantity: "2" })).toBe(false);
    expect(isCatalogNft({ assetName: `${CIP67_LABEL.referenceNft}aa`, quantity: "1" })).toBe(false);
  });

  it("labels and blocks burned / token offers", () => {
    expect(assetKindLabel("nft")).toBe("NFT");
    expect(assetKindLabel("token")).toBe("Token");
    expect(assetKindLabel("burned")).toBe("Burned");
    expect(assetKindActionReason("burned", "buy")).toBe("This asset is burned");
    expect(assetKindActionReason("token", "offer")).toMatch(/NFT-only/);
    expect(assetKindActionReason("token", "buy")).toBeNull();
    expect(assetKindActionReason("nft", "offer")).toBeNull();
  });
});
