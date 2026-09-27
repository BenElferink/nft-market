import { describe, expect, it } from "vitest";
import { collectionHasAssets } from "./collection-catalog.ts";

describe("collectionHasAssets", () => {
  it("lists a collection that already has assets while the catalog is still open", () => {
    expect(collectionHasAssets({ assetCount: 3 })).toBe(true);
  });

  it("hides a collection with no indexed assets", () => {
    expect(collectionHasAssets({ assetCount: 0 })).toBe(false);
    expect(collectionHasAssets({})).toBe(false);
  });
});
