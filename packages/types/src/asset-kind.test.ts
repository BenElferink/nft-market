import { describe, expect, it } from "vitest";
import {
  assetKindActionReason,
  assetKindFromQuantity,
  assetKindLabel,
  parseAssetQuantity,
} from "./asset-kind.ts";

describe("asset quantity kind", () => {
  it("treats missing quantity as an NFT", () => {
    expect(assetKindFromQuantity(undefined)).toBe("nft");
    expect(assetKindFromQuantity("")).toBe("nft");
    expect(parseAssetQuantity(undefined)).toBe(1n);
  });

  it("classifies 1 / n / 0", () => {
    expect(assetKindFromQuantity("1")).toBe("nft");
    expect(assetKindFromQuantity(1n)).toBe("nft");
    expect(assetKindFromQuantity("1000")).toBe("token");
    expect(assetKindFromQuantity(50)).toBe("token");
    expect(assetKindFromQuantity("0")).toBe("burned");
    expect(assetKindFromQuantity(-3)).toBe("burned");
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
