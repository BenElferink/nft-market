import { describe, expect, it } from "vitest";
import { CIP67_LABEL } from "./cip67.ts";
import {
  catalogNftCount,
  collectionHasAssets,
  collectionHasIndexedAssets,
  collectionHasNfts,
  countCatalogNfts,
  defaultCollectionTitle,
  isCatalogNft,
} from "./collection-catalog.ts";

describe("defaultCollectionTitle", () => {
  it("uses the first eight policy hex chars", () => {
    expect(defaultCollectionTitle("01ef3d1c" + "a".repeat(48))).toBe("Policy 01ef3d1c");
  });
});

describe("collectionHasIndexedAssets", () => {
  it("accepts policies with on-chain asset rows and rejects empty stubs", () => {
    expect(collectionHasIndexedAssets({ onChainAssetCount: 2 })).toBe(true);
    expect(collectionHasIndexedAssets({ assetCount: 1 })).toBe(true);
    expect(collectionHasIndexedAssets({ assetCount: 0, onChainAssetCount: 0 })).toBe(false);
    expect(collectionHasIndexedAssets({})).toBe(false);
  });
});

describe("collectionHasAssets", () => {
  it("lists a collection that already has assets while the catalog is still open", () => {
    expect(collectionHasAssets({ assetCount: 3 })).toBe(true);
  });

  it("hides a collection with no indexed assets", () => {
    expect(collectionHasAssets({ assetCount: 0 })).toBe(false);
    expect(collectionHasAssets({})).toBe(false);
  });
});

describe("isCatalogNft", () => {
  it("accepts quantity-1 NFTs and rejects tokens and CIP-68 reference rows", () => {
    expect(isCatalogNft({ assetName: "deadbeef", quantity: "1" })).toBe(true);
    expect(isCatalogNft({ assetName: "deadbeef" })).toBe(false);
    expect(isCatalogNft({ assetName: "deadbeef", quantity: "1000" })).toBe(false);
    expect(isCatalogNft({ assetName: `${CIP67_LABEL.referenceNft}beef`, quantity: "1" })).toBe(false);
  });
});

describe("catalogNftCount", () => {
  it("returns nftCount and ignores assetCount when tokens are indexed", () => {
    expect(catalogNftCount({ nftCount: 1 })).toBe(1);
    expect(catalogNftCount({ nftCount: 0 })).toBe(0);
    expect(catalogNftCount({})).toBe(0);
  });
});

describe("collectionHasNfts", () => {
  it("lists a collection with catalog NFT rows", () => {
    expect(collectionHasNfts({ nftCount: 2 })).toBe(true);
  });

  it("hides token-only collections", () => {
    expect(collectionHasNfts({ nftCount: 0 })).toBe(false);
    expect(collectionHasNfts({})).toBe(false);
  });
});

describe("countCatalogNfts", () => {
  it("counts only catalog NFT rows", () => {
    expect(
      countCatalogNfts([
        { assetName: "01", quantity: "1" },
        { assetName: "02", quantity: "5000" },
        { assetName: `${CIP67_LABEL.referenceNft}03`, quantity: "1" },
      ]),
    ).toBe(1);
  });
});
