import { describe, expect, it } from "vitest";
import { searchMarket } from "./search.ts";
import { resetCatalog } from "./store.ts";
import { HERO_POLICY, seedCatalog } from "./seed.ts";

describe("searchMarket", () => {
  it("finds a collection by policy id and an asset by unit", async () => {
    resetCatalog();
    const catalog = seedCatalog();
    const byPolicy = await searchMarket(HERO_POLICY.toUpperCase());
    expect(byPolicy[0]?.kind).toBe("collection");
    expect(byPolicy[0]?.href).toContain(`/collections/cardano/${HERO_POLICY}`);
    const unit = catalog.listings.find((listing) => listing.name === "Alpha")!.asset.unit;
    const byUnit = await searchMarket(unit);
    expect(byUnit.some((hit) => hit.kind === "asset" && hit.href.endsWith(unit))).toBe(true);
  });
});
