import { describe, expect, it } from "vitest";
import { loadCollectionActivity, loadGlobalActivity } from "./collection-activity.ts";
import { seedCatalog } from "./seed.ts";

describe("loadGlobalActivity", () => {
  it("includes every collection tape, with a logo on collection bids", async () => {
    const catalog = seedCatalog();
    const policies = [
      ...new Set(catalog.offers.filter((offer) => offer.kind === "collection").map((offer) => offer.policyId)),
    ];
    const global = await loadGlobalActivity();
    expect(policies.length).toBeGreaterThan(1);

    for (const policyId of policies) {
      const local = await loadCollectionActivity(policyId);
      expect(local.length).toBeGreaterThan(0);
      for (const event of local) {
        expect(global.some((row) => row.id === event.id)).toBe(true);
      }
    }

    const bids = global.filter((event) => event.kind === "bid" && event.label.startsWith("Collection bid"));
    expect(new Set(bids.map((event) => event.policyId)).size).toBeGreaterThan(1);
    for (const bid of bids) expect(bid.image).toBeTruthy();
  });
});
