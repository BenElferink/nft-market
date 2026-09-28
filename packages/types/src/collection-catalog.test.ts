import { describe, expect, it } from "vitest";
import { collectionHasAssets, defaultCollectionTitle } from "./collection-catalog.ts";

describe("defaultCollectionTitle", () => {
  it("uses the first eight policy hex chars", () => {
    expect(defaultCollectionTitle("01ef3d1c" + "a".repeat(48))).toBe("Policy 01ef3d1c");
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
