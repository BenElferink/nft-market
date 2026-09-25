import { describe, expect, it } from "vitest";
import { catalogAsset } from "./catalog-asset.ts";
import { seedCatalog } from "./seed.ts";

describe("catalogAsset", () => {
  it("uses the live ask while listed", () => {
    const catalog = seedCatalog();
    const listing = catalog.listings.find((item) => item.name === "Alpha");
    expect(listing).toBeTruthy();
    const resolved = catalogAsset(catalog, listing!.asset.unit, "cardano");
    expect(resolved?.listed).toBe(true);
    expect(resolved?.listing.seller).toBe(listing!.seller);
  });

  it("keeps the asset reachable after a buy so remaining offers can fill", () => {
    const catalog = seedCatalog();
    const listing = catalog.listings.find((item) => item.name === "Alpha")!;
    const sold = {
      ...catalog,
      listings: catalog.listings.filter((item) => item.asset.unit !== listing.asset.unit),
    };
    const resolved = catalogAsset(sold, listing.asset.unit, "cardano");
    expect(resolved?.listed).toBe(false);
    expect(resolved?.listing.seller).toBe("");
    expect(resolved?.listing.asset.unit).toBe(listing.asset.unit);
    expect(
      sold.offers.some(
        (offer) =>
          offer.kind === "asset" &&
          offer.policyId === listing.asset.policyId &&
          offer.assetName === listing.asset.assetName,
      ),
    ).toBe(true);
  });
});
